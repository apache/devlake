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

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/gitlab/impl"
	"github.com/apache/devlake/plugins/gitlab/models"
	"github.com/apache/devlake/plugins/gitlab/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fakeConnectionId = 1
	fakeProjectId    = 4242
)

// fakeGitlab serves GET /projects/:id/merge_requests/:iid/commits the way GitLab
// does (offset pagination with X-Total-Pages) and counts the requests it gets.
type fakeGitlab struct {
	mu       sync.Mutex
	commits  map[int][]string // MR iid -> commit SHAs
	requests int64
	latency  time.Duration
}

var mrCommitsPath = regexp.MustCompile(`^/api/v4/projects/\d+/merge_requests/(\d+)/commits$`)

func (f *fakeGitlab) setCommits(iid int, shas ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits[iid] = shas
}

func (f *fakeGitlab) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	atomic.AddInt64(&f.requests, 1)
	if f.latency > 0 {
		time.Sleep(f.latency)
	}
	m := mrCommitsPath.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	iid, _ := strconv.Atoi(m[1])
	f.mu.Lock()
	shas, ok := f.commits[iid]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	totalPages := (len(shas) + perPage - 1) / perPage
	start := (page - 1) * perPage
	end := start + perPage
	if start > len(shas) {
		start = len(shas)
	}
	if end > len(shas) {
		end = len(shas)
	}
	body := make([]map[string]interface{}, 0, end-start)
	for _, sha := range shas[start:end] {
		body = append(body, map[string]interface{}{
			"id":              sha,
			"short_id":        sha[:8],
			"title":           "commit " + sha,
			"message":         "commit " + sha,
			"author_name":     "dev",
			"author_email":    "dev@example.com",
			"authored_date":   "2026-01-01T00:00:00.000+00:00",
			"committer_name":  "dev",
			"committer_email": "dev@example.com",
			"committed_date":  "2026-01-01T00:00:00.000+00:00",
			"web_url":         "https://gitlab.example.com/c/" + sha,
			"stats":           map[string]int{"additions": 1, "deletions": 1, "total": 2},
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Total-Pages", strconv.Itoa(totalPages))
	w.Header().Set("X-Total", strconv.Itoa(len(shas)))
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeGitlab) takeRequests() int64 {
	return atomic.SwapInt64(&f.requests, 0)
}

// mrCommitRunner runs the MR commit subtasks the way the pipeline does: each run
// is a new task, and FullSync is off unless asked for.
type mrCommitRunner struct {
	t        *testing.T
	df       *e2ehelper.DataFlowTester
	server   *httptest.Server
	rateHour int
}

func (r *mrCommitRunner) subtaskCtx(meta plugin.SubTaskMeta, fullSync bool) plugin.SubTaskContext {
	basicRes := runner.CreateBasicRes(r.df.Cfg, r.df.Log, r.df.Db)
	apiClient, err := api.NewApiClient(context.Background(), r.server.URL+"/api/v4/", nil, 10*time.Second, "", basicRes)
	require.NoError(r.t, err)
	taskData := &tasks.GitlabTaskData{
		Options: &tasks.GitlabOptions{
			ConnectionId: fakeConnectionId,
			ProjectId:    fakeProjectId,
			ScopeConfig:  new(models.GitlabScopeConfig),
		},
	}
	syncPolicy := &coremodels.SyncPolicy{TriggerSyncPolicy: coremodels.TriggerSyncPolicy{FullSync: fullSync}}
	ctx := contextimpl.NewStandaloneSubTaskContext(context.Background(), basicRes, meta.Name, taskData, "gitlab", syncPolicy)
	connection := &models.GitlabConnection{}
	connection.RateLimitPerHour = r.rateHour
	asyncClient, err := tasks.CreateGitlabAsyncApiClient(ctx.TaskContext(), apiClient, connection)
	require.NoError(r.t, err)
	taskData.ApiClient = asyncClient
	return ctx
}

func (r *mrCommitRunner) run(fullSync bool, metas ...plugin.SubTaskMeta) {
	for _, meta := range metas {
		err := meta.EntryPoint(r.subtaskCtx(meta, fullSync))
		require.NoError(r.t, err, meta.Name)
	}
}

func (r *mrCommitRunner) collect(fullSync bool) {
	r.run(fullSync, tasks.CollectApiMrCommitsMeta)
}

func (r *mrCommitRunner) collectExtractConvert(fullSync bool) {
	r.run(fullSync, tasks.CollectApiMrCommitsMeta, tasks.ExtractApiMrCommitsMeta, tasks.ConvertApiMrCommitsMeta)
}

func newMrCommitRunner(t *testing.T, fake *fakeGitlab, rateHour int) *mrCommitRunner {
	var gitlab impl.Gitlab
	df := e2ehelper.NewDataFlowTester(t, "gitlab", gitlab)
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	df.FlushTabler(&models.GitlabMergeRequest{})
	df.FlushTabler(&models.GitlabCommit{})
	df.FlushTabler(&models.GitlabProjectCommit{})
	df.FlushTabler(&models.GitlabMrCommit{})
	df.FlushTabler(&code.PullRequestCommit{})
	df.FlushTabler(&coremodels.SubtaskState{})
	df.FlushTabler(&coremodels.CollectorLatestState{})
	df.FlushRawTable("_raw_" + tasks.RAW_MERGE_REQUEST_COMMITS_TABLE)
	return &mrCommitRunner{t: t, df: df, server: server, rateHour: rateHour}
}

func seedMr(t *testing.T, db dal.Dal, gitlabId, iid int, state string, updatedAt time.Time) {
	require.NoError(t, db.CreateOrUpdate(&models.GitlabMergeRequest{
		ConnectionId:    fakeConnectionId,
		GitlabId:        gitlabId,
		Iid:             iid,
		ProjectId:       fakeProjectId,
		State:           state,
		GitlabCreatedAt: updatedAt,
		GitlabUpdatedAt: &updatedAt,
	}))
}

func toolMrCommits(t *testing.T, db dal.Dal, mrId int) []string {
	var shas []string
	require.NoError(t, db.Pluck("commit_sha", &shas,
		dal.From(&models.GitlabMrCommit{}),
		dal.Where("connection_id = ? AND merge_request_id = ?", fakeConnectionId, mrId)))
	sort.Strings(shas)
	return shas
}

func domainPrCommits(t *testing.T, db dal.Dal, mrId int) []string {
	var shas []string
	require.NoError(t, db.Pluck("commit_sha", &shas,
		dal.From(&code.PullRequestCommit{}),
		dal.Where("pull_request_id = ?", fmt.Sprintf("gitlab:GitlabMergeRequest:%d:%d", fakeConnectionId, mrId))))
	sort.Strings(shas)
	return shas
}

func rawMrCommitRows(t *testing.T, db dal.Dal) int64 {
	n, err := db.Count(dal.From("_raw_"+tasks.RAW_MERGE_REQUEST_COMMITS_TABLE),
		dal.Where("params = ?", fmt.Sprintf(`{"ConnectionId":%d,"ProjectId":%d}`, fakeConnectionId, fakeProjectId)))
	require.NoError(t, err)
	return n
}

func sha(s string) string {
	return fmt.Sprintf("%-40s", s)[:40]
}

func TestGitlabMrCommitIncrementalCollection(t *testing.T) {
	fake := &fakeGitlab{commits: map[int][]string{}}
	r := newMrCommitRunner(t, fake, 360000)
	db := r.df.Dal

	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	seedMr(t, db, 101, 1, "merged", old)
	seedMr(t, db, 102, 2, "opened", old)
	seedMr(t, db, 103, 3, "closed", old)
	fake.setCommits(1, sha("aaaa0001"), sha("aaaa0002"))
	fake.setCommits(2, sha("bbbb0001"), sha("bbbb0002"))
	fake.setCommits(3, sha("cccc0001"))

	// first run has no state yet: every MR is collected
	r.collectExtractConvert(false)
	assert.EqualValues(t, 3, fake.takeRequests(), "first run requests")
	assert.Equal(t, []string{sha("aaaa0001"), sha("aaaa0002")}, toolMrCommits(t, db, 101))
	assert.Equal(t, []string{sha("bbbb0001"), sha("bbbb0002")}, toolMrCommits(t, db, 102))
	assert.Equal(t, []string{sha("cccc0001")}, domainPrCommits(t, db, 103))
	assert.EqualValues(t, 5, rawMrCommitRows(t, db))

	// nothing changed: only MRs that can still get commits (open ones) are asked for
	r.collectExtractConvert(false)
	assert.EqualValues(t, 1, fake.takeRequests(), "unchanged run requests")
	assert.EqualValues(t, 5, rawMrCommitRows(t, db), "raw rows must not pile up")

	// force-push on the open MR, which GitLab does not always reflect in updated_at
	fake.setCommits(2, sha("bbbb0001"), sha("bbbb0003"))
	r.collectExtractConvert(false)
	assert.EqualValues(t, 1, fake.takeRequests(), "force-push run requests")
	assert.Equal(t, []string{sha("bbbb0001"), sha("bbbb0003")}, toolMrCommits(t, db, 102), "tool layer after force-push")
	assert.Equal(t, []string{sha("bbbb0001"), sha("bbbb0003")}, domainPrCommits(t, db, 102), "domain layer after force-push")
	assert.Equal(t, []string{sha("aaaa0001"), sha("aaaa0002")}, domainPrCommits(t, db, 101), "untouched MR keeps its commits")
	assert.EqualValues(t, 5, rawMrCommitRows(t, db))

	// a closed MR that was updated since the last run (e.g. reopened and closed again) is collected again
	fake.setCommits(3, sha("cccc0001"), sha("cccc0002"))
	seedMr(t, db, 103, 3, "closed", time.Now().Add(time.Second))
	r.collectExtractConvert(false)
	assert.EqualValues(t, 2, fake.takeRequests(), "updated MR + open MR")
	assert.Equal(t, []string{sha("cccc0001"), sha("cccc0002")}, domainPrCommits(t, db, 103))
	assert.EqualValues(t, 6, rawMrCommitRows(t, db))

	// full sync still collects everything
	r.collectExtractConvert(true)
	assert.EqualValues(t, 3, fake.takeRequests(), "full sync requests")
	assert.EqualValues(t, 6, rawMrCommitRows(t, db))
	assert.Equal(t, []string{sha("bbbb0001"), sha("bbbb0003")}, domainPrCommits(t, db, 102))
}

// TestGitlabMrCommitCollectionThroughput measures the collector against the fake
// GitLab API. It is skipped unless GITLAB_BENCH_MRS is set, e.g.
//
//	GITLAB_BENCH_MRS=2000 GITLAB_BENCH_RATE=720000 GITLAB_BENCH_LATENCY=20ms go test -run Throughput -v ./plugins/gitlab/e2e/
func TestGitlabMrCommitCollectionThroughput(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GITLAB_BENCH_MRS"))
	if n == 0 {
		t.Skip("set GITLAB_BENCH_MRS to run")
	}
	rate, _ := strconv.Atoi(os.Getenv("GITLAB_BENCH_RATE"))
	if rate == 0 {
		rate = 12000
	}
	latency, _ := time.ParseDuration(os.Getenv("GITLAB_BENCH_LATENCY"))
	openEvery := 20 // 5% of the MRs are open

	fake := &fakeGitlab{commits: map[int][]string{}, latency: latency}
	r := newMrCommitRunner(t, fake, rate)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 1; i <= n; i++ {
		state := "merged"
		if i%openEvery == 0 {
			state = "opened"
		}
		seedMr(t, r.df.Dal, 100000+i, i, state, old)
		fake.setCommits(i, sha(fmt.Sprintf("%08d01", i)), sha(fmt.Sprintf("%08d02", i)), sha(fmt.Sprintf("%08d03", i)))
	}
	for run := 1; run <= 3; run++ {
		start := time.Now()
		r.collect(false)
		elapsed := time.Since(start)
		reqs := fake.takeRequests()
		t.Logf("run %d: %d MRs, %d requests, %s, %.1f req/s, raw rows %d",
			run, n, reqs, elapsed.Round(time.Millisecond), float64(reqs)/elapsed.Seconds(), rawMrCommitRows(t, r.df.Dal))
	}
}
