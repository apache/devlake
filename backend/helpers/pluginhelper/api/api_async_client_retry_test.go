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
	"sync"
	"testing"
	"time"

	"github.com/apache/devlake/core/config"
	"github.com/apache/devlake/core/errors"
	implcontext "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 23, 6, 0, 0, 0, time.UTC)
	res := func(status int, retryAfter string) *http.Response {
		h := http.Header{}
		if retryAfter != "" {
			h.Set("Retry-After", retryAfter)
		}
		return &http.Response{StatusCode: status, Header: h}
	}
	cases := []struct {
		name    string
		res     *http.Response
		attempt int
		want    time.Duration
	}{
		{"429 with seconds", res(429, "30"), 0, 30 * time.Second},
		{"429 with an HTTP date", res(429, now.Add(90*time.Second).Format(http.TimeFormat)), 0, 90 * time.Second},
		{"503 with seconds", res(503, "5"), 2, 5 * time.Second},
		{"Retry-After 0 retries at once", res(429, "0"), 1, 0},
		{"429 without Retry-After backs off", res(429, ""), 0, time.Minute},
		{"429 backoff doubles per attempt", res(429, ""), 2, 4 * time.Minute},
		{"429 with an unreadable Retry-After backs off", res(429, "soon"), 1, 2 * time.Minute},
		{"a past date retries at once", res(429, now.Add(-time.Minute).Format(http.TimeFormat)), 0, 0},
		{"429 with a decimal backs off", res(429, "1.5"), 0, time.Minute},
		{"a negative value backs off", res(429, "-5"), 0, time.Minute},
		{"a huge value does not overflow", res(429, "99999999999999999"), 0, maxRetryDelay},
		{"403 with Retry-After (GitHub's secondary limit)", res(403, "20"), 0, 20 * time.Second},
		{"403 without Retry-After retries on the next tick", res(403, ""), 0, 0},
		{"a far-off Retry-After is capped", res(429, "86400"), 0, maxRetryDelay},
		{"backoff is capped", res(429, ""), 9, maxRetryDelay},
		{"backoff never overflows", res(429, ""), 70, maxRetryDelay},
		{"503 without Retry-After retries on the next tick", res(503, ""), 0, 0},
		{"other errors retry on the next tick", res(500, "30"), 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, retryDelay(c.res, c.attempt, now))
		})
	}
}

// The async client waits for the server's Retry-After before it retries a 429, then gets the data.
func TestDoAsyncWaitsForRetryAfter(t *testing.T) {
	var mu sync.Mutex
	var hits []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		first := len(hits) == 1
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	br := implcontext.NewDefaultBasicRes(config.GetConfig(), logruslog.Global, nil)
	apiClient, err := NewApiClient(context.Background(), server.URL+"/", nil, 0, "", br)
	require.Nil(t, err)
	scheduler, err := NewWorkerScheduler(context.Background(), 2, 10*time.Millisecond, logruslog.Global)
	require.Nil(t, err)
	client := &ApiAsyncClient{ApiClient: apiClient, WorkerScheduler: scheduler, maxRetry: 3, numOfWorkers: 2, logger: logruslog.Global}
	defer client.Release()

	var status int
	client.DoGetAsync("data", nil, nil, func(res *http.Response) errors.Error {
		status = res.StatusCode
		return nil
	})
	require.Nil(t, client.WaitAsync())

	assert.Equal(t, http.StatusOK, status)
	require.Len(t, hits, 2)
	assert.GreaterOrEqual(t, hits[1].Sub(hits[0]), 2*time.Second, "the retry waits for Retry-After")
}

// Cancelling the pipeline ends a Retry-After wait at once instead of holding the task for the whole wait.
func TestDoAsyncRetryWaitStopsOnCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	br := implcontext.NewDefaultBasicRes(config.GetConfig(), logruslog.Global, nil)
	apiClient, err := NewApiClient(ctx, server.URL+"/", nil, 0, "", br)
	require.Nil(t, err)
	scheduler, err := NewWorkerScheduler(ctx, 2, 10*time.Millisecond, logruslog.Global)
	require.Nil(t, err)
	client := &ApiAsyncClient{ApiClient: apiClient, WorkerScheduler: scheduler, maxRetry: 3, numOfWorkers: 2, logger: logruslog.Global}
	defer client.Release()

	client.DoGetAsync("data", nil, nil, func(res *http.Response) errors.Error { return nil })
	time.AfterFunc(200*time.Millisecond, cancel)
	started := time.Now()
	err = client.WaitAsync()
	assert.ErrorContains(t, err, "task canceled")
	assert.Less(t, time.Since(started), 5*time.Second)
}

func newTestAsyncClient(t *testing.T, ctx context.Context, url string) *ApiAsyncClient {
	br := implcontext.NewDefaultBasicRes(config.GetConfig(), logruslog.Global, nil)
	apiClient, err := NewApiClient(ctx, url+"/", nil, 0, "", br)
	require.Nil(t, err)
	scheduler, err := NewWorkerScheduler(ctx, 4, 10*time.Millisecond, logruslog.Global)
	require.Nil(t, err)
	return &ApiAsyncClient{ApiClient: apiClient, WorkerScheduler: scheduler, maxRetry: 3, numOfWorkers: 4, logger: logruslog.Global}
}

// A rate limit holds back every request of the task, not only the one that was refused.
func TestDoAsyncRateLimitPausesOtherRequests(t *testing.T) {
	var mu sync.Mutex
	hits := map[string][]time.Time{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path] = append(hits[r.URL.Path], time.Now())
		first := r.URL.Path == "/a" && len(hits["/a"]) == 1
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := newTestAsyncClient(t, context.Background(), server.URL)
	defer client.Release()

	client.DoGetAsync("a", nil, nil, func(*http.Response) errors.Error { return nil })
	time.Sleep(300 * time.Millisecond)
	client.DoGetAsync("b", nil, nil, func(*http.Response) errors.Error { return nil })
	require.Nil(t, client.WaitAsync())

	require.Len(t, hits["/a"], 2)
	require.Len(t, hits["/b"], 1)
	assert.GreaterOrEqual(t, hits["/b"][0].Sub(hits["/a"][0]), 2*time.Second, "b waits for a's Retry-After")
}

// When another request fails for good, a task waiting out a rate limit stops waiting and the error comes back at once.
func TestDoAsyncRetryWaitStopsOnOtherFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		time.Sleep(300 * time.Millisecond) // still in flight when the pause starts
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	client := newTestAsyncClient(t, context.Background(), server.URL)
	defer client.Release()

	client.DoGetAsync("bad", nil, nil, func(*http.Response) errors.Error { return errors.Default.New("handler failed") })
	client.DoGetAsync("slow", nil, nil, func(*http.Response) errors.Error { return nil })
	started := time.Now()
	err := client.WaitAsync()
	assert.ErrorContains(t, err, "handler failed")
	assert.Less(t, time.Since(started), 5*time.Second)
}

// limitedServer refuses the first request to /limited with the given Retry-After and records when each path is hit.
func limitedServer(t *testing.T, retryAfter string) (string, func(path string) []time.Time) {
	var mu sync.Mutex
	hits := map[string][]time.Time{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path] = append(hits[r.URL.Path], time.Now())
		refuse := r.URL.Path == "/limited" && len(hits["/limited"]) == 1
		mu.Unlock()
		if refuse {
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return server.URL, func(path string) []time.Time {
		mu.Lock()
		defer mu.Unlock()
		return append([]time.Time(nil), hits[path]...)
	}
}

// A rate limit counts for the whole connection, so it holds back the connection's other tasks too.
func TestDoAsyncRateLimitPausesOtherTasksOfConnection(t *testing.T) {
	for _, c := range []struct {
		name   string
		shared bool
	}{{"shared rate limit", true}, {"API_RATE_LIMIT_SHARED off", false}} {
		t.Run(c.name, func(t *testing.T) {
			url, hits := limitedServer(t, "2")
			limited := newTestAsyncClient(t, context.Background(), url)
			other := newTestAsyncClient(t, context.Background(), url)
			defer limited.Release()
			defer other.Release()
			if c.shared {
				pacer := &sharedPacer{interval: 100 * time.Millisecond}
				limited.sharedPacer, other.sharedPacer = pacer, pacer
			}
			ignore := func(*http.Response) errors.Error { return nil }

			limited.DoGetAsync("limited", nil, nil, ignore)
			require.Eventually(t, func() bool { return len(hits("/limited")) == 1 }, time.Second, time.Millisecond)
			for i := 0; i < 4; i++ {
				other.DoGetAsync("other", nil, nil, ignore)
			}
			require.Nil(t, other.WaitAsync())
			require.Nil(t, limited.WaitAsync())

			require.Len(t, hits("/limited"), 2)
			require.Len(t, hits("/other"), 4)
			waited := hits("/other")[0].Sub(hits("/limited")[0])
			if c.shared {
				assert.GreaterOrEqual(t, waited, 2*time.Second, "the other task waits for the Retry-After")
			} else {
				assert.Less(t, waited, time.Second, "tasks that share no limit do not wait for each other")
			}
		})
	}
}

// A task held back by another task's rate limit still ends at once when it fails or is cancelled.
func TestSharedRateLimitPauseStopsWithTheTask(t *testing.T) {
	for _, c := range []struct {
		name string
		stop func(client *ApiAsyncClient, cancel context.CancelFunc)
		want string
	}{
		{"failure", func(client *ApiAsyncClient, _ context.CancelFunc) {
			client.checkError(errors.Default.New("handler failed"))
		}, "handler failed"},
		{"cancel", func(_ *ApiAsyncClient, cancel context.CancelFunc) { cancel() }, "task canceled"},
	} {
		t.Run(c.name, func(t *testing.T) {
			url, hits := limitedServer(t, "0")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			paused := newTestAsyncClient(t, context.Background(), url)
			waiting := newTestAsyncClient(t, ctx, url)
			defer paused.Release()
			defer waiting.Release()
			pacer := &sharedPacer{interval: time.Millisecond}
			paused.sharedPacer, waiting.sharedPacer = pacer, pacer

			paused.PauseFor(30 * time.Second)
			waiting.DoGetAsync("other", nil, nil, func(*http.Response) errors.Error { return nil })
			time.AfterFunc(200*time.Millisecond, func() { c.stop(waiting, cancel) })
			started := time.Now()
			err := waiting.WaitAsync()

			assert.ErrorContains(t, err, c.want)
			assert.Less(t, time.Since(started), 5*time.Second)
			assert.Empty(t, hits("/other"))
		})
	}
}
