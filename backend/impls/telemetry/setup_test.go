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

package telemetry

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	devlaketelemetry "github.com/apache/devlake/core/telemetry"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

func TestParseExporters(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{"", nil, false},
		{"none", nil, false},
		{"prometheus", []string{"prometheus"}, false},
		{" Prometheus , otlp ", []string{"prometheus", "otlp"}, false},
		{"none,otlp", []string{"otlp"}, false},
		{"zipkin", nil, true},
	} {
		got, err := parseExporters(tc.in, exporterPrometheus, exporterOTLP)
		if tc.wantErr {
			assert.Error(t, err, tc.in)
			continue
		}
		assert.NoError(t, err, tc.in)
		assert.Equal(t, tc.want, got, tc.in)
	}
	_, err := parseExporters("prometheus", exporterOTLP)
	assert.Error(t, err, "prometheus is not a trace exporter")
}

func TestLoadSettings(t *testing.T) {
	v := viper.New()
	s, err := LoadSettings(v)
	require.NoError(t, err)
	assert.False(t, s.Enabled(), "telemetry must be opt-in")
	assert.Equal(t, ":9464", s.PrometheusAddr)

	v.Set("OTEL_METRICS_EXPORTER", "prometheus")
	v.Set("OTEL_EXPORTER_PROMETHEUS_HOST", "127.0.0.1")
	v.Set("OTEL_EXPORTER_PROMETHEUS_PORT", "9999")
	s, err = LoadSettings(v)
	require.NoError(t, err)
	assert.True(t, s.Enabled())
	assert.Equal(t, "127.0.0.1:9999", s.PrometheusAddr)

	v.Set("OTEL_TRACES_EXPORTER", "prometheus")
	_, err = LoadSettings(v)
	assert.Error(t, err)
}

func TestSetupDisabledInstallsNothing(t *testing.T) {
	before := otel.GetMeterProvider()
	shutdown, err := Setup(context.Background(), viper.New(), logruslog.Global)
	require.NoError(t, err)
	assert.NoError(t, shutdown(context.Background()))
	assert.Equal(t, before, otel.GetMeterProvider())
}

func TestPrometheusEndpoint(t *testing.T) {
	reader, addr, stop, err := startPrometheus("127.0.0.1:0", logruslog.Global)
	require.NoError(t, err)
	defer func() { _ = stop(context.Background()) }()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()
	h, err := mp.Meter("test").Float64Histogram("devlake.pipeline.duration")
	require.NoError(t, err)
	h.Record(context.Background(), 2)

	res, err := http.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Contains(t, string(body), "devlake_pipeline_duration_bucket")
	assert.Contains(t, string(body), "process_cpu_seconds_total")
}

// TestSetupOTLP runs the whole setup against a fake OTLP/HTTP collector, with
// the endpoint given only through the DevLake configuration (as from .env).
func TestSetupOTLP(t *testing.T) {
	var mu sync.Mutex
	received := map[string]int{}
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received[r.URL.Path]++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	for _, k := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_SERVICE_NAME", "OTEL_TRACES_SAMPLER", "OTEL_TRACES_SAMPLER_ARG"} {
		_, set := os.LookupEnv(k)
		require.False(t, set, "%s must not be set in the test environment", k)
		key := k
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}
	t.Cleanup(func() { devlaketelemetry.SetEnabled(false) })
	prevMP, prevTP := otel.GetMeterProvider(), otel.GetTracerProvider()
	t.Cleanup(func() {
		otel.SetMeterProvider(prevMP)
		otel.SetTracerProvider(prevTP)
	})

	v := viper.New()
	v.Set("OTEL_METRICS_EXPORTER", "otlp")
	v.Set("OTEL_TRACES_EXPORTER", "otlp")
	v.Set("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	v.Set("OTEL_SERVICE_NAME", "devlake-test")
	// DevLake samples 10% of the traces by default; this test needs its one trace
	v.Set("OTEL_TRACES_SAMPLER", "always_on")
	shutdown, err := Setup(context.Background(), v, logruslog.Global)
	require.NoError(t, err)
	assert.Equal(t, collector.URL, os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"), ".env settings must reach the SDK")

	_, end := devlaketelemetry.StartTask(context.Background(), "jira", 1, 1)
	end("TASK_COMPLETED", nil)
	require.NoError(t, shutdown(context.Background()))

	mu.Lock()
	defer mu.Unlock()
	assert.Positive(t, received["/v1/metrics"], "metrics were not exported: %v", received)
	assert.Positive(t, received["/v1/traces"], "traces were not exported: %v", received)
	for path := range received {
		assert.True(t, strings.HasPrefix(path, "/v1/"), path)
	}
}

// A busy Prometheus port must not leave half of the telemetry installed: the
// server logs the error and runs without telemetry.
func TestSetupFailureInstallsNothing(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer busy.Close()
	_, port, err := net.SplitHostPort(busy.Addr().String())
	require.NoError(t, err)

	beforeMP, beforeTP := otel.GetMeterProvider(), otel.GetTracerProvider()
	v := viper.New()
	v.Set("OTEL_METRICS_EXPORTER", "prometheus")
	v.Set("OTEL_EXPORTER_PROMETHEUS_HOST", "127.0.0.1")
	v.Set("OTEL_EXPORTER_PROMETHEUS_PORT", port)
	shutdown, err := Setup(context.Background(), v, logruslog.Global)
	assert.Error(t, err)
	assert.NoError(t, shutdown(context.Background()))
	assert.Equal(t, beforeMP, otel.GetMeterProvider())
	assert.Equal(t, beforeTP, otel.GetTracerProvider())
	assert.False(t, devlaketelemetry.Enabled())
}

func TestDefaultTraceSampler(t *testing.T) {
	t.Run("ratio by default", func(t *testing.T) {
		t.Setenv("OTEL_TRACES_SAMPLER", "")
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", "")
		defaultTraceSampler(logruslog.Global)
		assert.Equal(t, "parentbased_traceidratio", os.Getenv("OTEL_TRACES_SAMPLER"))
		assert.Equal(t, "0.1", os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
	})
	t.Run("explicit sampler wins", func(t *testing.T) {
		t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", "")
		defaultTraceSampler(logruslog.Global)
		assert.Equal(t, "always_on", os.Getenv("OTEL_TRACES_SAMPLER"))
		assert.Equal(t, "", os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
	})
	t.Run("ratio sampler without argument gets the default ratio", func(t *testing.T) {
		t.Setenv("OTEL_TRACES_SAMPLER", "parentbased_traceidratio")
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", "")
		defaultTraceSampler(logruslog.Global)
		assert.Equal(t, "0.1", os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
	})
	t.Run("explicit ratio wins", func(t *testing.T) {
		t.Setenv("OTEL_TRACES_SAMPLER", "")
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0.5")
		defaultTraceSampler(logruslog.Global)
		assert.Equal(t, "parentbased_traceidratio", os.Getenv("OTEL_TRACES_SAMPLER"))
		assert.Equal(t, "0.5", os.Getenv("OTEL_TRACES_SAMPLER_ARG"))
	})
}
