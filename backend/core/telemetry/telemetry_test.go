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
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	lakeerrors "github.com/apache/devlake/core/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

var (
	reader *sdkmetric.ManualReader
	spans  *tracetest.SpanRecorder
)

func TestMain(m *testing.M) {
	// Create the instruments before installing the SDK, the way the server
	// does it, to prove the global delegation picks them up.
	Get()
	reader = sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	spans = tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	os.Exit(m.Run())
}

func collect(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()
	rm := metricdata.ResourceMetrics{}
	require.NoError(t, reader.Collect(context.Background(), &rm))
	result := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			result[m.Name] = m
		}
	}
	return result
}

func histogramPoint(t *testing.T, m metricdata.Metrics, attrs ...attribute.KeyValue) metricdata.HistogramDataPoint[float64] {
	t.Helper()
	h, ok := m.Data.(metricdata.Histogram[float64])
	require.True(t, ok, "%s is not a float64 histogram", m.Name)
	want := attribute.NewSet(attrs...)
	for _, dp := range h.DataPoints {
		if dp.Attributes.Equals(&want) {
			return dp
		}
	}
	t.Fatalf("%s has no data point with attributes %v, has %v", m.Name, attrs, h.DataPoints)
	return metricdata.HistogramDataPoint[float64]{}
}

func sumValue(t *testing.T, m metricdata.Metrics, attrs ...attribute.KeyValue) int64 {
	t.Helper()
	s, ok := m.Data.(metricdata.Sum[int64])
	require.True(t, ok, "%s is not an int64 sum", m.Name)
	want := attribute.NewSet(attrs...)
	for _, dp := range s.DataPoints {
		if dp.Attributes.Equals(&want) {
			return dp.Value
		}
	}
	t.Fatalf("%s has no data point with attributes %v", m.Name, attrs)
	return 0
}

func TestPipelineTaskSubtask(t *testing.T) {
	spans.Reset()
	ctx, endPipeline := StartPipeline(context.Background(), 7, 3)
	taskCtx, endTask := StartTask(ctx, "gitlab", 11, 7)
	assert.Equal(t, "gitlab", PluginFromContext(taskCtx))

	mid := collect(t)
	assert.EqualValues(t, 1, sumValue(t, mid["devlake.pipeline.active"]))
	assert.EqualValues(t, 1, sumValue(t, mid["devlake.task.active"], AttrPlugin.String("gitlab")))

	StartSubtask(taskCtx, "gitlab", "collectMrs")(42, nil)
	StartSubtask(taskCtx, "gitlab", "extractMrs")(0, errors.New("boom"))
	endTask("TASK_FAILED", errors.New("boom"))
	endPipeline("TASK_FAILED", errors.New("boom"))

	got := collect(t)
	assert.EqualValues(t, 0, sumValue(t, got["devlake.pipeline.active"]))
	assert.EqualValues(t, 0, sumValue(t, got["devlake.task.active"], AttrPlugin.String("gitlab")))
	pipelineDP := histogramPoint(t, got["devlake.pipeline.duration"], AttrStatus.String("TASK_FAILED"))
	assert.EqualValues(t, 1, pipelineDP.Count)
	assert.Equal(t, longRunningBuckets, pipelineDP.Bounds, "seconds-based buckets must be applied")
	assert.EqualValues(t, 1, histogramPoint(t, got["devlake.task.duration"], AttrPlugin.String("gitlab"), AttrStatus.String("TASK_FAILED")).Count)
	assert.EqualValues(t, 1, histogramPoint(t, got["devlake.subtask.duration"],
		AttrPlugin.String("gitlab"), AttrSubtask.String("collectMrs"), AttrStatus.String("completed")).Count)
	assert.EqualValues(t, 1, histogramPoint(t, got["devlake.subtask.duration"],
		AttrPlugin.String("gitlab"), AttrSubtask.String("extractMrs"), AttrStatus.String("failed")).Count)
	assert.EqualValues(t, 42, sumValue(t, got["devlake.subtask.progress"], AttrPlugin.String("gitlab"), AttrSubtask.String("collectMrs")))

	// pipeline > task > subtasks
	ended := spans.Ended()
	require.Len(t, ended, 4)
	byName := map[string]sdktrace.ReadOnlySpan{}
	for _, s := range ended {
		byName[s.Name()] = s
	}
	pipeline, task := byName["pipeline"], byName["task gitlab"]
	require.NotNil(t, pipeline)
	require.NotNil(t, task)
	assert.Equal(t, pipeline.SpanContext().SpanID(), task.Parent().SpanID())
	assert.Equal(t, task.SpanContext().SpanID(), byName["subtask collectMrs"].Parent().SpanID())
	assert.Equal(t, task.SpanContext().SpanID(), byName["subtask extractMrs"].Parent().SpanID())
}

func TestDoHTTP(t *testing.T) {
	spans.Reset()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/limited" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		assert.Empty(t, r.Header.Get("traceparent"), "trace context must not leak to data sources")
	}))
	defer srv.Close()
	ctx := WithPlugin(context.Background(), "jira")
	for _, path := range []string{"/ok?token=secret", "/limited"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		res, err := DoHTTP(req, http.DefaultClient.Do)
		require.NoError(t, err)
		res.Body.Close()
	}
	// a request that fails without a response
	// (*url.Error).Error() contains the whole URL, as Gitee's access_token does
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/?access_token=secret", nil)
	require.NoError(t, err)
	_, err = DoHTTP(req, http.DefaultClient.Do)
	require.Error(t, err)

	got := collect(t)
	m := got["http.client.request.duration"]
	base := []attribute.KeyValue{AttrHTTPMethod.String("GET"), AttrServerAddress.String("127.0.0.1"), AttrPlugin.String("jira")}
	assert.EqualValues(t, 1, histogramPoint(t, m, append(base, AttrHTTPStatusCode.Int(200))...).Count)
	assert.EqualValues(t, 1, histogramPoint(t, m, append(base, AttrHTTPStatusCode.Int(429), AttrErrorType.String("429"))...).Count)
	assert.EqualValues(t, 1, histogramPoint(t, m, append(base, AttrErrorType.String("error"))...).Count)

	failed := 0
	for _, s := range spans.Ended() {
		for _, a := range s.Attributes() {
			assert.NotContains(t, a.Value.Emit(), "secret", "query strings must not be recorded")
		}
		assert.NotContains(t, s.Status().Description, "secret", "query strings must not be recorded")
		for _, e := range s.Events() {
			for _, a := range e.Attributes {
				assert.NotContains(t, a.Value.Emit(), "secret", "query strings must not be recorded")
			}
		}
		if s.Status().Code == codes.Error && len(s.Events()) > 0 {
			failed++
			assert.Contains(t, s.Status().Description, "127.0.0.1:1", "the redacted message keeps the host")
		}
	}
	assert.Equal(t, 1, failed)
}

func TestRedactURLs(t *testing.T) {
	for in, want := range map[string]string{
		`Get "https://gitee.com/api/v5/repos?access_token=abc&page=2": dial tcp: i/o timeout`: `Get "https://gitee.com/api/v5/repos?redacted": dial tcp: i/o timeout`,
		"clone https://user:pw@gitlab.example.com/g/p.git failed":                             "clone https://gitlab.example.com/g/p.git failed",
		"https://jira.example.com/rest/api/2/search#frag":                                     "https://jira.example.com/rest/api/2/search",
		"no url here, http://plain.example.com/path stays":                                    "no url here, http://plain.example.com/path stays",
		"broken http://example.com/%zz?token=x":                                               "broken [redacted url]",
	} {
		assert.Equal(t, want, RedactURLs(in), in)
	}
}

func TestRetriesAndSchedulerWait(t *testing.T) {
	ctx := WithPlugin(context.Background(), "github")
	RecordAPIRetry(ctx, 502, nil)
	RecordAPIRetry(ctx, 0, context.DeadlineExceeded)
	RecordSchedulerWait(ctx, 1500e6)
	RecordSchedulerWait(context.Background(), 0)

	got := collect(t)
	assert.EqualValues(t, 1, sumValue(t, got["devlake.api.retries"], AttrPlugin.String("github"), AttrHTTPStatusCode.Int(502)))
	assert.EqualValues(t, 1, sumValue(t, got["devlake.api.retries"], AttrPlugin.String("github"), AttrErrorType.String("timeout")))
	dp := histogramPoint(t, got["devlake.api.scheduler.wait"], AttrPlugin.String("github"))
	assert.InDelta(t, 1.5, dp.Sum, 1e-9)
	histogramPoint(t, got["devlake.api.scheduler.wait"], AttrPlugin.String("none"))
}

func TestErrorType(t *testing.T) {
	assert.Equal(t, "", ErrorType(nil))
	assert.Equal(t, "canceled", ErrorType(context.Canceled))
	assert.Equal(t, "timeout", ErrorType(context.DeadlineExceeded))
	assert.Equal(t, "error", ErrorType(errors.New("x")))
	assert.Equal(t, "canceled", ErrorType(lakeerrors.Default.Wrap(context.Canceled, "wrapped")))
	assert.Equal(t, "", PluginFromContext(context.Background()))
}

// BenchmarkDBStatementRecording measures what the GORM callbacks add to each
// SQL statement when telemetry is enabled.
func BenchmarkDBStatementRecording(b *testing.B) {
	inst := Get()
	ctx := context.Background()
	sysAttr, opAttr := AttrDBSystem.String("postgresql"), AttrDBOperation.String("insert")
	for b.Loop() {
		inst.DBOperationDuration.Record(ctx, 0.002, metric.WithAttributes(sysAttr, opAttr))
		tableAttrs := metric.WithAttributes(sysAttr, opAttr, AttrDBCollection.String("_tool_jira_issues"))
		inst.DBTableTime.Add(ctx, 0.002, tableAttrs)
		inst.DBTableOperations.Add(ctx, 1, tableAttrs)
	}
}
