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
	"net/http/httptest"
	"testing"

	"github.com/apache/devlake/core/telemetry"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestTelemetryMiddleware(t *testing.T) {
	prev := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(prev) })
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))

	gin.SetMode(gin.TestMode)
	router := gin.New()
	// Recovery outside the middleware, as in the server
	router.Use(gin.Recovery(), TelemetryMiddleware())
	router.GET("/plugins/:plugin/connections/:connectionId", func(c *gin.Context) { c.Status(http.StatusOK) })
	router.GET("/panic", func(c *gin.Context) { panic("handler bug") })

	for _, path := range []string{"/plugins/gitlab/connections/1", "/plugins/jira/connections/2", "/random/1234", "/panic"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	rm := metricdata.ResourceMetrics{}
	require.NoError(t, reader.Collect(context.Background(), &rm))
	var points []metricdata.HistogramDataPoint[float64]
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == "http.server.request.duration" {
				points = m.Data.(metricdata.Histogram[float64]).DataPoints
			}
		}
	}
	require.Len(t, points, 3, "requests must be grouped by route template")
	counts := map[attribute.Distinct]uint64{}
	for _, p := range points {
		counts[p.Attributes.Equivalent()] = p.Count
	}
	matched := attribute.NewSet(
		telemetry.AttrHTTPMethod.String("GET"),
		telemetry.AttrHTTPStatusCode.Int(200),
		telemetry.AttrHTTPRoute.String("/plugins/:plugin/connections/:connectionId"),
	)
	unmatched := attribute.NewSet(
		telemetry.AttrHTTPMethod.String("GET"),
		telemetry.AttrHTTPStatusCode.Int(404),
	)
	assert.EqualValues(t, 2, counts[matched.Equivalent()])
	assert.EqualValues(t, 1, counts[unmatched.Equivalent()])
	panicked := attribute.NewSet(
		telemetry.AttrHTTPMethod.String("GET"),
		telemetry.AttrHTTPStatusCode.Int(500),
		telemetry.AttrHTTPRoute.String("/panic"),
	)
	assert.EqualValues(t, 1, counts[panicked.Equivalent()], "a panicking handler must still be recorded")
}
