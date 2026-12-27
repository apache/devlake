/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package telemetry installs the OpenTelemetry SDK for the DevLake server,
// based on the standard OTEL_* configuration variables.
//
// Telemetry is opt-in: nothing is exported, no port is opened and the global
// providers stay no-ops unless OTEL_METRICS_EXPORTER or OTEL_TRACES_EXPORTER is
// set. See devops/observability/README.md for the settings and metrics.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/apache/devlake/core/config"
	"github.com/apache/devlake/core/log"
	devlaketelemetry "github.com/apache/devlake/core/telemetry"
	"github.com/apache/devlake/core/version"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const (
	exporterPrometheus = "prometheus"
	exporterOTLP       = "otlp"
	exporterNone       = "none"

	defaultServiceName    = "devlake"
	defaultPrometheusPort = "9464"
)

// Settings is the parsed telemetry configuration.
type Settings struct {
	MetricsExporters []string
	TracesExporters  []string
	PrometheusAddr   string
}

// Enabled reports whether any exporter is configured.
func (s Settings) Enabled() bool {
	return len(s.MetricsExporters) > 0 || len(s.TracesExporters) > 0
}

// ShutdownFunc flushes and stops the exporters.
type ShutdownFunc func(context.Context) error

// LoadSettings reads the telemetry settings from cfg, which covers both the
// process environment and the .env file.
func LoadSettings(cfg config.ConfigReader) (Settings, error) {
	s := Settings{}
	var err error
	if s.MetricsExporters, err = parseExporters(cfg.GetString("OTEL_METRICS_EXPORTER"), exporterPrometheus, exporterOTLP); err != nil {
		return s, fmt.Errorf("OTEL_METRICS_EXPORTER: %w", err)
	}
	if s.TracesExporters, err = parseExporters(cfg.GetString("OTEL_TRACES_EXPORTER"), exporterOTLP); err != nil {
		return s, fmt.Errorf("OTEL_TRACES_EXPORTER: %w", err)
	}
	port := cfg.GetString("OTEL_EXPORTER_PROMETHEUS_PORT")
	if port == "" {
		port = defaultPrometheusPort
	}
	// Unlike the OpenTelemetry default (localhost) we listen on all interfaces
	// when no host is given: DevLake runs in containers, where a localhost-only
	// endpoint cannot be scraped. The endpoint is on its own port, so it is not
	// published unless the deployment maps that port.
	s.PrometheusAddr = net.JoinHostPort(cfg.GetString("OTEL_EXPORTER_PROMETHEUS_HOST"), port)
	return s, nil
}

// parseExporters parses a comma separated exporter list. Unset, empty and
// "none" all mean no exporter: telemetry in DevLake is opt-in, whereas the
// OpenTelemetry specification defaults to "otlp".
func parseExporters(value string, allowed ...string) ([]string, error) {
	var result []string
	for _, e := range strings.Split(value, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" || e == exporterNone {
			continue
		}
		ok := false
		for _, a := range allowed {
			ok = ok || a == e
		}
		if !ok {
			return nil, fmt.Errorf("unsupported exporter %q, supported: %s, none", e, strings.Join(allowed, ", "))
		}
		result = append(result, e)
	}
	return result, nil
}

// Setup installs the OpenTelemetry SDK as configured in cfg. When telemetry is
// not enabled it does nothing and returns a no-op ShutdownFunc.
//
// On error nothing is installed: exporters that were already started are
// stopped, and the global providers are left as they were, because install
// only sets them after the last step that can fail. (They can't be reset
// afterwards: the otel globals delegate to the first provider set, once.) The
// caller can log the error and carry on without telemetry.
func Setup(ctx context.Context, cfg config.ConfigReader, logger log.Logger) (ShutdownFunc, error) {
	shutdown, err := install(ctx, cfg, logger)
	if err != nil {
		devlaketelemetry.SetEnabled(false)
		return func(context.Context) error { return nil }, err
	}
	return shutdown, nil
}

func install(ctx context.Context, cfg config.ConfigReader, logger log.Logger) (ShutdownFunc, error) {
	noop := func(context.Context) error { return nil }
	settings, err := LoadSettings(cfg)
	if err != nil {
		return noop, err
	}
	if !settings.Enabled() {
		logger.Info("telemetry is disabled, set OTEL_METRICS_EXPORTER and/or OTEL_TRACES_EXPORTER to enable it")
		return noop, nil
	}

	// The OTLP exporters and the SDK read their remaining settings (endpoint,
	// headers, sampler, export interval, ...) from the process environment.
	// Copy OTEL_* keys that only exist in the .env file so they apply too.
	exportOtelSettingsToEnv(cfg)
	if len(settings.TracesExporters) > 0 {
		defaultTraceSampler(logger)
	}
	if p := strings.ToLower(os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL")); p != "" && p != "http/protobuf" {
		logger.Warn(nil, "OTEL_EXPORTER_OTLP_PROTOCOL=%s is not supported, DevLake exports OTLP over http/protobuf", p)
	}

	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn(err, "opentelemetry")
	}))

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(defaultServiceName),
			semconv.ServiceVersion(version.Version),
		),
		resource.WithTelemetrySDK(),
		resource.WithProcessRuntimeVersion(),
		// last, so OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES win
		resource.WithFromEnv(),
	)
	if err != nil {
		return noop, err
	}

	var shutdowns []ShutdownFunc
	shutdown := func(ctx context.Context) error {
		var errs []error
		for i := len(shutdowns) - 1; i >= 0; i-- {
			errs = append(errs, shutdowns[i](ctx))
		}
		return errors.Join(errs...)
	}

	var mp *sdkmetric.MeterProvider
	if len(settings.MetricsExporters) > 0 {
		opts := []sdkmetric.Option{sdkmetric.WithResource(res)}
		for _, e := range settings.MetricsExporters {
			switch e {
			case exporterPrometheus:
				reader, _, stop, err := startPrometheus(settings.PrometheusAddr, logger)
				if err != nil {
					_ = shutdown(ctx)
					return noop, err
				}
				shutdowns = append(shutdowns, stop)

				opts = append(opts, sdkmetric.WithReader(reader))
			case exporterOTLP:
				exp, err := otlpmetrichttp.New(ctx)
				if err != nil {
					_ = shutdown(ctx)
					return noop, err
				}
				opts = append(opts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)))
			}
		}
		mp = sdkmetric.NewMeterProvider(opts...)
		shutdowns = append(shutdowns, mp.Shutdown)
		if err := runtime.Start(runtime.WithMeterProvider(mp)); err != nil {
			_ = shutdown(ctx)
			return noop, err
		}
	}

	var tp *sdktrace.TracerProvider
	if len(settings.TracesExporters) > 0 {
		exp, err := otlptracehttp.New(ctx)
		if err != nil {
			_ = shutdown(ctx)
			return noop, err
		}
		// the sampler is taken from OTEL_TRACES_SAMPLER, see defaultTraceSampler
		tp = sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(exp))
		shutdowns = append(shutdowns, tp.Shutdown)
	}

	// Nothing below can fail. The globals are set only here, see Setup.
	if mp != nil {
		otel.SetMeterProvider(mp)
	}
	if tp != nil {
		otel.SetTracerProvider(tp)
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	}

	devlaketelemetry.SetEnabled(true)
	logger.Info("telemetry enabled: metrics exporters %v, traces exporters %v", settings.MetricsExporters, settings.TracesExporters)
	// make sure all instruments exist from the start, so dashboards see zeros
	// rather than missing series
	devlaketelemetry.Get()
	return shutdown, nil
}

// startPrometheus creates a Prometheus reader backed by its own registry and
// serves it on addr at /metrics. It returns the address actually listened on.
func startPrometheus(addr string, logger log.Logger) (sdkmetric.Reader, string, ShutdownFunc, error) {
	registry := prometheus.NewRegistry()
	// process_* metrics (CPU, RSS, open fds) are not covered by the
	// OpenTelemetry runtime instrumentation, and are what Prometheus users expect.
	registry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	reader, err := otelprom.New(otelprom.WithRegisterer(registry))
	if err != nil {
		return nil, "", nil, err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", nil, fmt.Errorf("prometheus endpoint: %w", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error(err, "prometheus endpoint stopped")
		}
	}()
	logger.Info("serving prometheus metrics on http://%s/metrics", listener.Addr())
	return reader, listener.Addr().String(), srv.Shutdown, nil
}

// Unlike the OpenTelemetry default (parentbased_always_on), DevLake samples a
// share of the traces unless OTEL_TRACES_SAMPLER says otherwise: one pipeline
// can issue hundreds of thousands of API requests, each a span, and sending all
// of them to a collector by default is expensive. The ratio applies to root
// spans, so a pipeline is traced completely or not at all.
const (
	defaultTracesSampler    = "parentbased_traceidratio"
	defaultTracesSamplerArg = "0.1"
)

func defaultTraceSampler(logger log.Logger) {
	sampler := os.Getenv("OTEL_TRACES_SAMPLER")
	if sampler == "" {
		sampler = defaultTracesSampler
		_ = os.Setenv("OTEL_TRACES_SAMPLER", sampler)
	}
	// the SDK's own default ratio is 1.0, so a ratio sampler without an
	// argument gets DevLake's default too
	if strings.HasSuffix(sampler, "traceidratio") && os.Getenv("OTEL_TRACES_SAMPLER_ARG") == "" {
		_ = os.Setenv("OTEL_TRACES_SAMPLER_ARG", defaultTracesSamplerArg)
	}
	logger.Info("traces are sampled with OTEL_TRACES_SAMPLER=%s OTEL_TRACES_SAMPLER_ARG=%s", os.Getenv("OTEL_TRACES_SAMPLER"), os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
}

func exportOtelSettingsToEnv(cfg config.ConfigReader) {
	for key, value := range cfg.AllSettings() {
		name := strings.ToUpper(key)
		if !strings.HasPrefix(name, "OTEL_") {
			continue
		}
		if _, set := os.LookupEnv(name); set {
			continue
		}
		_ = os.Setenv(name, fmt.Sprint(value))
	}
}
