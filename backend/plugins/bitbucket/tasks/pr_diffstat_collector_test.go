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
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/apache/devlake/core/log"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/stretchr/testify/assert"
)

type silentLogger struct{ log.Logger }

func (silentLogger) Warn(error, string, ...interface{}) {}

func diffstatResponse(status int, page string) *http.Response {
	u := &url.URL{Path: "/2.0/repositories/a/b/diffstat/a/b:1%0D2", RawQuery: "pagelen=500"}
	if page != "" {
		u.RawQuery += "&page=" + page
	}
	return &http.Response{StatusCode: status, Request: &http.Request{URL: u}}
}

func TestSkipUnreadableDiffstat(t *testing.T) {
	after := skipUnreadableDiffstat(silentLogger{})
	assert.Nil(t, after(diffstatResponse(http.StatusOK, "")))
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusGone, 555} {
		assert.Equal(t, api.ErrIgnoreAndContinue, after(diffstatResponse(status, "")), "HTTP %d on a first page skips the PR", status)
		err := after(diffstatResponse(status, "2"))
		assert.NotNil(t, err, "HTTP %d on a later page fails: the file list would be incomplete", status)
		assert.NotEqual(t, api.ErrIgnoreAndContinue, err)
	}
	err := after(diffstatResponse(http.StatusUnauthorized, ""))
	assert.NotNil(t, err, "a bad token stops the collection")
	assert.NotEqual(t, api.ErrIgnoreAndContinue, err)
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		assert.Nil(t, after(diffstatResponse(status, "")), "HTTP %d is left to the client to retry", status)
	}
	for i := 0; i < maxRefusalsWithoutDiffstat+5; i++ {
		assert.Equal(t, api.ErrIgnoreAndContinue, after(diffstatResponse(http.StatusForbidden, "")), "403s after a diffstat was served are single PRs")
	}
}

func TestSkipUnreadableDiffstatFailsWhenEveryRequestIsRefused(t *testing.T) {
	after := skipUnreadableDiffstat(silentLogger{})
	for i := 1; i < maxRefusalsWithoutDiffstat; i++ {
		assert.Equal(t, api.ErrIgnoreAndContinue, after(diffstatResponse(http.StatusForbidden, "")))
	}
	err := after(diffstatResponse(http.StatusForbidden, ""))
	assert.ErrorContains(t, err, "check the connection can read the repository")
}

func TestGetNextPageCustomDataNeedsPage(t *testing.T) {
	page := func(next string) (interface{}, error) {
		res := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"next":"` + next + `"}`)),
			Request:    &http.Request{URL: &url.URL{Path: "/2.0/repositories/a/b/pullrequests/1/commits"}},
		}
		data, err := GetNextPageCustomData(nil, res)
		if err != nil {
			return data, err
		}
		return data, nil // a nil errors.Error must not become a non-nil error
	}
	data, err := page("https://api.bitbucket.org/2.0/repositories/a/b/pullrequests/1/commits?pagelen=100&page=2")
	assert.Nil(t, err)
	assert.Equal(t, "2", data)

	_, err = page("https://api.bitbucket.org/2.0/repositories/a/b/pullrequests/1/commits?pagelen=100")
	assert.ErrorContains(t, err, "no page parameter", "a next link without a page is an error, not a panic")

	_, err = page("")
	assert.Equal(t, api.ErrFinishCollect, err, "no next link ends the collection")
}
