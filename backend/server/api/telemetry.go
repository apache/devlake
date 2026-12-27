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

package api

import (
	"context"
	"net/http"
	"time"

	"github.com/apache/devlake/core/telemetry"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// TelemetryMiddleware records http.server.request.duration and a server span
// for every REST API request. The route template (for example
// /plugins/:plugin/connections/:connectionId) is used instead of the raw path
// to keep the metric's cardinality bounded.
func TelemetryMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		begin := time.Now()
		route := c.FullPath()
		ctx := otel.GetTextMapPropagator().Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header))
		spanName := c.Request.Method
		if route != "" {
			spanName += " " + route
		}
		ctx, span := telemetry.Tracer().Start(ctx, spanName,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(telemetry.AttrHTTPMethod.String(c.Request.Method)))
		c.Request = c.Request.WithContext(ctx)
		// deferred, so a panicking handler is still recorded. gin's Recovery
		// middleware sits outside this one and only writes its 500 once the
		// panic got past here, so a handler that did not return counts as 500.
		returned := false
		defer func() {
			status := c.Writer.Status()
			if !returned {
				status = http.StatusInternalServerError
			}
			endServerSpan(ctx, span, route, c.Request.Method, status, begin)
		}()

		c.Next()
		returned = true
	}
}

func endServerSpan(ctx context.Context, span trace.Span, route, method string, status int, begin time.Time) {
	attrs := []attribute.KeyValue{
		telemetry.AttrHTTPMethod.String(method),
		telemetry.AttrHTTPStatusCode.Int(status),
	}
	// unmatched paths (404) get no route, so random URLs can't explode the series count
	if route != "" {
		attrs = append(attrs, telemetry.AttrHTTPRoute.String(route))
	}
	span.SetAttributes(attrs...)
	if status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, http.StatusText(status))
	}
	span.End()
	telemetry.Get().HTTPServerDuration.Record(ctx, time.Since(begin).Seconds(), metric.WithAttributes(attrs...))
}
