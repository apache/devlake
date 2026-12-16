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
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// DoHTTP sends req with do and records the request on a client span and in
// http.client.request.duration, labelled with the plugin found in the
// request's context.
//
// Only the method, host and path go on the span: query strings are left out
// because some data sources accept credentials there. No trace context is
// injected into the outgoing request, data source APIs are third parties.
func DoHTTP(req *http.Request, do func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	ctx := req.Context()
	host := req.URL.Hostname()
	_, span := Tracer().Start(ctx, "HTTP "+req.Method,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			AttrHTTPMethod.String(req.Method),
			AttrServerAddress.String(host),
			attribute.String("url.path", req.URL.Path),
			PluginAttr(ctx),
		))
	begin := time.Now()
	res, err := do(req)
	elapsed := time.Since(begin).Seconds()

	attrs := []attribute.KeyValue{
		AttrHTTPMethod.String(req.Method),
		AttrServerAddress.String(host),
		PluginAttr(ctx),
	}
	if err != nil {
		attrs = append(attrs, AttrErrorType.String(ErrorType(err)))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		attrs = append(attrs, AttrHTTPStatusCode.Int(res.StatusCode))
		span.SetAttributes(AttrHTTPStatusCode.Int(res.StatusCode))
		if res.StatusCode >= 400 {
			attrs = append(attrs, AttrErrorType.String(strconv.Itoa(res.StatusCode)))
			span.SetStatus(codes.Error, res.Status)
		}
	}
	Get().HTTPClientDuration.Record(ctx, elapsed, metric.WithAttributes(attrs...))
	span.End()
	return res, err
}

// RecordAPIRetry counts a request that the async API client is going to retry.
// statusCode is 0 when the request failed without a response.
func RecordAPIRetry(ctx context.Context, statusCode int, err error) {
	attrs := []attribute.KeyValue{PluginAttr(ctx)}
	if statusCode > 0 {
		attrs = append(attrs, AttrHTTPStatusCode.Int(statusCode))
	} else {
		attrs = append(attrs, AttrErrorType.String(ErrorType(err)))
	}
	Get().APIRetries.Add(ctx, 1, metric.WithAttributes(attrs...))
}

// RecordSchedulerWait records how long a queued API request waited for its
// rate-limiter tick.
func RecordSchedulerWait(ctx context.Context, wait time.Duration) {
	Get().APISchedulerWait.Record(ctx, wait.Seconds(), metric.WithAttributes(PluginAttr(ctx)))
}
