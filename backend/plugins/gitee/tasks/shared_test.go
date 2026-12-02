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

package tasks

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGetTotalPagesFromResponse(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		// Gitee API v5 sends total_count and total_page on paged list endpoints.
		{"gitee total_page header", map[string]string{"total_count": "250", "total_page": "3"}, 3},
		{"X-Total-Pages header", map[string]string{"X-Total-Pages": "4"}, 4},
		// pulls/{number}/commits has no paging headers and ignores page, so only
		// the first page is fetched.
		{"no paging headers", nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Write the raw header lines so they reach the client exactly as
			// Gitee sends them and are parsed by net/http.
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range c.headers {
					w.Header()[k] = []string{v}
				}
				_, _ = w.Write([]byte("[]"))
			}))
			defer server.Close()
			res, err := http.Get(server.URL)
			assert.NoError(t, err)
			defer res.Body.Close()

			got, e := GetTotalPagesFromResponse(res, nil)
			assert.Nil(t, e)
			assert.Equal(t, c.want, got)
		})
	}
}

func TestGetTotalPagesFromResponseInvalid(t *testing.T) {
	res := &http.Response{Header: http.Header{"Total_page": []string{"abc"}}}
	_, err := GetTotalPagesFromResponse(res, nil)
	assert.NotNil(t, err)
}
