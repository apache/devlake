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
	"fmt"
	"reflect"
	"sync"
	"time"
)

// Every task builds its own ApiAsyncClient, and each client paces its requests
// to the full rate limit of the connection. Without coordination, N tasks
// running at the same time against one connection send N times the allowed
// rate. Clients created for the same connection in this process therefore also
// wait on one shared pacer, so together they stay within the connection's limit.

// sharedPacer spaces calls to Wait at least interval apart across all callers.
type sharedPacer struct {
	mu       sync.Mutex
	interval time.Duration
	next     time.Time
}

// Wait blocks until the caller's turn comes up or ctx is done. A slot is only
// taken when it is used: a caller whose ctx is cancelled while waiting books
// nothing, so cancelling many waiting requests does not delay the next ones.
func (p *sharedPacer) Wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		p.mu.Lock()
		now := time.Now()
		if !now.Before(p.next) {
			p.next = now.Add(p.interval)
			p.mu.Unlock()
			return nil
		}
		delay := p.next.Sub(now)
		p.mu.Unlock()

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// pauseUntil gives out no slot before end, keeping the later end when pauses overlap.
func (p *sharedPacer) pauseUntil(end time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if end.After(p.next) {
		p.next = end
	}
}

func (p *sharedPacer) setInterval(interval time.Duration) {
	p.mu.Lock()
	p.interval = interval
	p.mu.Unlock()
}

var sharedPacers = struct {
	mu     sync.Mutex
	pacers map[string]*sharedPacer
}{pacers: map[string]*sharedPacer{}}

// sharedPacerFor returns the pacer for key, creating it if needed. The most
// recently calculated interval wins, so a changed connection limit or a new
// value read from the API's rate limit headers applies to all clients.
func sharedPacerFor(key string, interval time.Duration) *sharedPacer {
	sharedPacers.mu.Lock()
	defer sharedPacers.mu.Unlock()
	p, ok := sharedPacers.pacers[key]
	if !ok {
		p = &sharedPacer{}
		sharedPacers.pacers[key] = p
	}
	p.setInterval(interval)
	return p
}

// ConnectionRateLimitKey identifies a stored connection for rate limiting,
// for example "github.com/apache/devlake/plugins/gitlab/models.GitlabConnection#3".
// It returns "" for values that are not stored connections, such as a
// connection being tested before it is saved.
func ConnectionRateLimitKey(connection interface{}) string {
	c, ok := connection.(interface{ ConnectionId() uint64 })
	if !ok || c.ConnectionId() == 0 {
		return ""
	}
	t := reflect.TypeOf(connection)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return fmt.Sprintf("%s.%s#%d", t.PkgPath(), t.Name(), c.ConnectionId())
}
