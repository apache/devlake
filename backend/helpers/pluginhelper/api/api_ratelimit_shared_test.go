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
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/helpers/unithelper"
	mockplugin "github.com/apache/devlake/mocks/core/plugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSharedPacerSpacesCallsAcrossCallers(t *testing.T) {
	const interval = 20 * time.Millisecond
	p := &sharedPacer{interval: interval}
	var mu sync.Mutex
	var granted []time.Time
	var wg sync.WaitGroup
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				require.NoError(t, p.Wait(context.Background()))
				mu.Lock()
				granted = append(granted, time.Now())
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	require.Len(t, granted, 15)
	sort.Slice(granted, func(i, j int) bool { return granted[i].Before(granted[j]) })
	// 15 calls spaced 20ms apart take at least 14 intervals in total
	assert.GreaterOrEqual(t, granted[14].Sub(granted[0]), 14*interval-5*time.Millisecond)
}

func TestSharedPacerStopsOnCancel(t *testing.T) {
	p := &sharedPacer{interval: time.Hour}
	require.NoError(t, p.Wait(context.Background()))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	assert.ErrorIs(t, p.Wait(ctx), context.DeadlineExceeded)
}

// Two schedulers that each may send every 20ms send every 20ms together once
// they share a pacer, instead of every 10ms.
func TestWorkerSchedulersShareRateLimit(t *testing.T) {
	const interval = 20 * time.Millisecond
	const tasksPerScheduler = 10
	run := func(shared *sharedPacer) time.Duration {
		var schedulers []*WorkerScheduler
		for i := 0; i < 2; i++ {
			s, err := NewWorkerScheduler(context.Background(), 5, interval, unithelper.DummyLogger())
			require.NoError(t, err)
			s.sharedPacer = shared
			schedulers = append(schedulers, s)
		}
		start := time.Now()
		var wg sync.WaitGroup
		for _, s := range schedulers {
			wg.Add(1)
			go func(s *WorkerScheduler) {
				defer wg.Done()
				for i := 0; i < tasksPerScheduler; i++ {
					s.SubmitBlocking(func() errors.Error { return nil })
				}
				require.NoError(t, s.WaitAsync())
				s.Release()
			}(s)
		}
		wg.Wait()
		return time.Since(start)
	}

	alone := run(nil)
	together := run(&sharedPacer{interval: interval})
	// 20 requests at one per 20ms need at least 19 intervals
	assert.GreaterOrEqual(t, together, 19*interval-5*time.Millisecond)
	// without sharing, both schedulers run side by side in about 10 intervals
	assert.Less(t, alone, together)
}

type testRateLimitConnection struct {
	BaseConnection
	RestConnection
}

func TestConnectionRateLimitKey(t *testing.T) {
	c := &testRateLimitConnection{}
	assert.Equal(t, "", ConnectionRateLimitKey(c), "unsaved connections do not share a limit")
	c.ID = 3
	assert.Equal(t, "github.com/apache/devlake/helpers/pluginhelper/api.testRateLimitConnection#3", ConnectionRateLimitKey(c))
	assert.Equal(t, ConnectionRateLimitKey(c), ConnectionRateLimitKey(*c))
	assert.Equal(t, "", ConnectionRateLimitKey(&RestConnection{}))
}

// Two tasks of one connection, each collecting at the connection's full rate,
// stay within that rate together as seen by the API server.
func TestAsyncClientsOfOneConnectionStayWithinItsRateLimit(t *testing.T) {
	var mu sync.Mutex
	var hits []time.Time
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits = append(hits, time.Now())
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	const requestsPerClient = 10
	// API_REQUESTS_PER_HOUR=36000 is 10 requests per second for the connection
	newClient := func() *ApiAsyncClient {
		taskCtx := mockplugin.NewTaskContext(t)
		taskCtx.On("GetConfig", "API_RETRY").Return("").Maybe()
		taskCtx.On("GetConfig", "API_TIMEOUT").Return("").Maybe()
		taskCtx.On("GetConfig", "API_REQUESTS_PER_HOUR").Return("36000").Maybe()
		taskCtx.On("GetConfig", "API_RATE_LIMIT_SHARED").Return("").Maybe()
		taskCtx.On("GetLogger").Return(unithelper.DummyLogger()).Maybe()
		taskCtx.On("GetContext").Return(context.Background()).Maybe()
		apiClient := &ApiClient{}
		apiClient.Setup(server.URL+"/", nil, 0)
		apiClient.SetLogger(unithelper.DummyLogger())
		apiClient.SetRateLimitKey("test-e2e#1")
		c, err := CreateAsyncApiClient(taskCtx, apiClient, nil)
		require.NoError(t, err)
		return c
	}
	clients := []*ApiAsyncClient{newClient(), newClient()}
	var wg sync.WaitGroup
	for _, c := range clients {
		wg.Add(1)
		go func(c *ApiAsyncClient) {
			defer wg.Done()
			for i := 0; i < requestsPerClient; i++ {
				c.DoGetAsync("items", nil, nil, func(res *http.Response) errors.Error { return nil })
			}
			require.NoError(t, c.WaitAsync())
			c.Release()
		}(c)
	}
	wg.Wait()

	require.Len(t, hits, 2*requestsPerClient)
	sort.Slice(hits, func(i, j int) bool { return hits[i].Before(hits[j]) })
	// no one-second window may hold more than 10 requests, allowing one for timer jitter
	for i := range hits {
		inWindow := 0
		for j := i; j < len(hits) && hits[j].Sub(hits[i]) < time.Second; j++ {
			inWindow++
		}
		assert.LessOrEqual(t, inWindow, 11, "requests in the second after request %d", i)
	}
}

func newRateLimitTestTaskContext(t *testing.T, shared string) *mockplugin.TaskContext {
	taskCtx := mockplugin.NewTaskContext(t)
	taskCtx.On("GetConfig", "API_RETRY").Return("").Maybe()
	taskCtx.On("GetConfig", "API_TIMEOUT").Return("").Maybe()
	taskCtx.On("GetConfig", "API_REQUESTS_PER_HOUR").Return("3600").Maybe()
	taskCtx.On("GetConfig", "API_RATE_LIMIT_SHARED").Return(shared).Maybe()
	taskCtx.On("GetLogger").Return(unithelper.DummyLogger()).Maybe()
	taskCtx.On("GetContext").Return(context.Background()).Maybe()
	return taskCtx
}

func TestCreateAsyncApiClientSharesPacerPerConnection(t *testing.T) {
	newClient := func(key, shared string) *ApiAsyncClient {
		apiClient := &ApiClient{}
		apiClient.Setup("https://example.invalid/", nil, 0)
		apiClient.SetRateLimitKey(key)
		c, err := CreateAsyncApiClient(newRateLimitTestTaskContext(t, shared), apiClient, nil)
		require.NoError(t, err)
		t.Cleanup(c.Release)
		return c
	}

	a := newClient("test#1", "")
	b := newClient("test#1", "")
	other := newClient("test#2", "")
	require.NotNil(t, a.sharedPacer)
	assert.Same(t, a.sharedPacer, b.sharedPacer, "clients of one connection share a pacer")
	assert.NotSame(t, a.sharedPacer, other.sharedPacer, "other connections keep their own pacer")
	// API_REQUESTS_PER_HOUR=3600 means one request per second
	assert.Equal(t, time.Second, a.sharedPacer.interval)

	assert.Nil(t, newClient("", "").sharedPacer, "clients without a connection are not shared")
	assert.Nil(t, newClient("test#1", "false").sharedPacer, "API_RATE_LIMIT_SHARED=false turns sharing off")
}

// A caller that gives up while waiting must not book a slot, otherwise
// cancelled requests push back the requests that are still running.
func TestSharedPacerCancelledWaiterBooksNoSlot(t *testing.T) {
	const interval = 50 * time.Millisecond
	p := &sharedPacer{interval: interval}
	require.NoError(t, p.Wait(context.Background()))
	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		assert.ErrorIs(t, p.Wait(ctx), context.DeadlineExceeded)
		cancel()
	}
	start := time.Now()
	require.NoError(t, p.Wait(context.Background()))
	// one interval after the first call at most, not six
	assert.Less(t, time.Since(start), 2*interval)
}

// A rate limit recalculated by one client (for example from the API's rate
// limit headers) applies to all clients sharing the connection's pacer.
func TestWorkerSchedulerResetUpdatesSharedPacer(t *testing.T) {
	s, err := NewWorkerScheduler(context.Background(), 1, time.Second, unithelper.DummyLogger())
	require.NoError(t, err)
	defer s.Release()
	s.sharedPacer = &sharedPacer{interval: time.Second}
	s.Reset(250 * time.Millisecond)
	s.sharedPacer.mu.Lock()
	defer s.sharedPacer.mu.Unlock()
	assert.Equal(t, 250*time.Millisecond, s.sharedPacer.interval)
}

func TestCreateAsyncApiClientParsesRateLimitShared(t *testing.T) {
	create := func(shared string) (*ApiAsyncClient, errors.Error) {
		apiClient := &ApiClient{}
		apiClient.Setup("https://example.invalid/", nil, 0)
		apiClient.SetRateLimitKey("test#parse")
		c, err := CreateAsyncApiClient(newRateLimitTestTaskContext(t, shared), apiClient, nil)
		if c != nil {
			t.Cleanup(c.Release)
		}
		return c, err
	}
	for _, v := range []string{"false", "False", "0"} {
		c, err := create(v)
		require.NoError(t, err)
		assert.Nil(t, c.sharedPacer, "API_RATE_LIMIT_SHARED=%s turns sharing off", v)
	}
	for _, v := range []string{"", "true", "1"} {
		c, err := create(v)
		require.NoError(t, err)
		assert.NotNil(t, c.sharedPacer, "API_RATE_LIMIT_SHARED=%q keeps sharing on", v)
	}
	_, err := create("maybe")
	assert.Error(t, err, "an invalid value is reported instead of silently sharing")
}

// A pause also holds a caller that was already waiting for its slot, and a shorter pause does not cut it short.
func TestSharedPacerPauseHoldsWaitingCaller(t *testing.T) {
	p := &sharedPacer{interval: 100 * time.Millisecond}
	require.NoError(t, p.Wait(context.Background()))
	started := time.Now()
	time.AfterFunc(20*time.Millisecond, func() {
		p.pauseUntil(started.Add(500 * time.Millisecond))
		p.pauseUntil(started.Add(200 * time.Millisecond))
	})
	require.NoError(t, p.Wait(context.Background()))
	require.GreaterOrEqual(t, time.Since(started), 500*time.Millisecond)
}
