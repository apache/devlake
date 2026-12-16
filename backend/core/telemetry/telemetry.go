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

// Package telemetry holds DevLake's OpenTelemetry instrumentation: the
// instruments every part of the framework records into, plus a few helpers to
// carry plugin identity through a context.
//
// This package depends on the OpenTelemetry API only. Until an SDK is
// installed (see impls/telemetry), the global providers are no-ops and every
// call here costs a few nanoseconds, so instrumentation can stay in hot paths
// unconditionally.
package telemetry

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/apache/devlake/core/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// ScopeName is the instrumentation scope used for all DevLake instruments.
const ScopeName = "github.com/apache/devlake"

// Attribute keys shared by DevLake instruments. Values must stay
// low-cardinality: never put connection, scope, pipeline or task ids on a
// metric. Ids belong on spans only.
const (
	AttrPlugin         = attribute.Key("devlake.plugin")
	AttrSubtask        = attribute.Key("devlake.subtask")
	AttrStatus         = attribute.Key("devlake.status")
	AttrPipelineID     = attribute.Key("devlake.pipeline.id")
	AttrTaskID         = attribute.Key("devlake.task.id")
	AttrBlueprintID    = attribute.Key("devlake.blueprint.id")
	AttrErrorType      = attribute.Key("error.type")
	AttrHTTPMethod     = attribute.Key("http.request.method")
	AttrHTTPStatusCode = attribute.Key("http.response.status_code")
	AttrHTTPRoute      = attribute.Key("http.route")
	AttrServerAddress  = attribute.Key("server.address")
	AttrDBSystem       = attribute.Key("db.system.name")
	AttrDBOperation    = attribute.Key("db.operation.name")
	AttrDBCollection   = attribute.Key("db.collection.name")
)

// Histogram bucket boundaries, in seconds. The SDK default buckets are tuned
// for milliseconds and would put every pipeline into the +Inf bucket.
var (
	// Pipelines, tasks and subtasks: one second up to one day.
	longRunningBuckets = []float64{1, 5, 15, 30, 60, 120, 300, 600, 1800, 3600, 7200, 14400, 28800, 86400}
	// HTTP requests, as recommended by the OpenTelemetry HTTP semantic conventions.
	httpBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}
	// Waiting for the API rate limiter: from "not throttled" to "throttled for minutes".
	waitBuckets = []float64{0.001, 0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300}
	// Database statements.
	dbBuckets = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
)

var enabled atomic.Bool

// SetEnabled is called by the SDK setup once exporters are installed.
func SetEnabled(on bool) { enabled.Store(on) }

// Enabled reports whether an SDK with at least one exporter is installed.
// Instrumentation in very hot paths (such as every SQL statement) checks it
// to skip even the small cost of recording into no-op instruments.
func Enabled() bool { return enabled.Load() }

// Tracer returns DevLake's tracer from the global provider.
func Tracer() trace.Tracer { return otel.Tracer(ScopeName) }

// Meter returns DevLake's meter from the global provider.
func Meter() metric.Meter { return otel.Meter(ScopeName) }

// Instruments groups every instrument DevLake records. Obtain it with Get.
type Instruments struct {
	PipelineDuration metric.Float64Histogram
	PipelinesActive  metric.Int64UpDownCounter

	TaskDuration metric.Float64Histogram
	TasksActive  metric.Int64UpDownCounter

	SubtaskDuration metric.Float64Histogram
	SubtaskProgress metric.Int64Counter

	HTTPClientDuration metric.Float64Histogram
	APIRetries         metric.Int64Counter
	APISchedulerWait   metric.Float64Histogram

	HTTPServerDuration metric.Float64Histogram

	DBOperationDuration metric.Float64Histogram
	DBTableTime         metric.Float64Counter
	DBTableOperations   metric.Int64Counter
}

var (
	instruments     *Instruments
	instrumentsOnce sync.Once
)

// Get returns the process-wide instruments. They are created against the
// global MeterProvider, which forwards to the SDK once one is installed, so it
// is safe to call Get before telemetry has been set up.
func Get() *Instruments {
	instrumentsOnce.Do(func() {
		instruments = newInstruments(Meter())
	})
	return instruments
}

func newInstruments(m metric.Meter) *Instruments {
	// Instrument creation only fails on invalid names or units, which are
	// constants here and covered by tests. otel returns a usable no-op
	// instrument alongside the error, so ignoring it is safe.
	i := &Instruments{}
	i.PipelineDuration, _ = m.Float64Histogram("devlake.pipeline.duration",
		metric.WithDescription("Duration of finished pipeline runs. A resumed pipeline is measured from the resume."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(longRunningBuckets...))
	i.PipelinesActive, _ = m.Int64UpDownCounter("devlake.pipeline.active",
		metric.WithDescription("Number of pipelines currently running."),
		metric.WithUnit("{pipeline}"))
	i.TaskDuration, _ = m.Float64Histogram("devlake.task.duration",
		metric.WithDescription("Duration of finished tasks, by plugin and final status."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(longRunningBuckets...))
	i.TasksActive, _ = m.Int64UpDownCounter("devlake.task.active",
		metric.WithDescription("Number of tasks currently running, by plugin."),
		metric.WithUnit("{task}"))
	i.SubtaskDuration, _ = m.Float64Histogram("devlake.subtask.duration",
		metric.WithDescription("Duration of finished subtasks, by plugin, subtask and status."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(longRunningBuckets...))
	i.SubtaskProgress, _ = m.Int64Counter("devlake.subtask.progress",
		metric.WithDescription("Progress units reported by finished subtasks, the same number the UI shows as finished records. What a unit is depends on the subtask, for example a page for some collectors and a row for extractors."),
		metric.WithUnit("{unit}"))
	i.HTTPClientDuration, _ = m.Float64Histogram("http.client.request.duration",
		metric.WithDescription("Duration of outgoing HTTP requests made by plugins to data source APIs."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(httpBuckets...))
	i.APIRetries, _ = m.Int64Counter("devlake.api.retries",
		metric.WithDescription("Data source API requests that were retried by the async API client."),
		metric.WithUnit("{retry}"))
	i.APISchedulerWait, _ = m.Float64Histogram("devlake.api.scheduler.wait",
		metric.WithDescription("Time an API request waited for the rate limiter before it was sent."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(waitBuckets...))
	i.HTTPServerDuration, _ = m.Float64Histogram("http.server.request.duration",
		metric.WithDescription("Duration of requests served by the DevLake REST API."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(httpBuckets...))
	i.DBOperationDuration, _ = m.Float64Histogram("db.client.operation.duration",
		metric.WithDescription("Duration of database statements issued through GORM, by operation."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(dbBuckets...))
	// The per-table view uses two counters instead of a histogram: DevLake has
	// hundreds of tables and a histogram per table would cost ~10x the series.
	i.DBTableTime, _ = m.Float64Counter("devlake.db.table.time",
		metric.WithDescription("Total time spent in database statements, by table and operation."),
		metric.WithUnit("s"))
	i.DBTableOperations, _ = m.Int64Counter("devlake.db.table.operations",
		metric.WithDescription("Number of database statements, by table and operation."),
		metric.WithUnit("{statement}"))
	return i
}

type pluginCtxKey struct{}

// WithPlugin returns a copy of ctx that carries the name of the plugin doing
// the work, so that code far away from the task runner (API clients, worker
// schedulers) can label what it records.
func WithPlugin(ctx context.Context, plugin string) context.Context {
	return context.WithValue(ctx, pluginCtxKey{}, plugin)
}

// PluginFromContext returns the plugin name stored by WithPlugin, or "" if
// there is none, for example for requests made by REST API handlers.
func PluginFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	p, _ := ctx.Value(pluginCtxKey{}).(string)
	return p
}

// PluginAttr returns the plugin attribute for ctx, with "none" standing in when
// the work does not belong to a plugin task.
func PluginAttr(ctx context.Context) attribute.KeyValue {
	p := PluginFromContext(ctx)
	if p == "" {
		p = "none"
	}
	return AttrPlugin.String(p)
}

// ErrorType returns a bounded error.type value for err, or "" for nil.
func ErrorType(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "error"
	}
}
