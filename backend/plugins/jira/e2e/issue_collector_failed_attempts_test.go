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
	"strings"
	"sync"
	"testing"

	"github.com/apache/devlake/core/dal"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/jira/impl"
	"github.com/apache/devlake/plugins/jira/models"
	"github.com/apache/devlake/plugins/jira/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeJiraSearch serves api/3/search/jql. Each page is a list of issue ids, or nil for a page that comes back
// as an HTML error page instead of JSON, which makes collectIssues fail.
type fakeJiraSearch struct {
	mu    sync.Mutex
	pages [][]int
}

func (f *fakeJiraSearch) setPages(pages ...[]int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pages = pages
}

func (f *fakeJiraSearch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/api/3/search/jql") {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	pages := f.pages
	f.mu.Unlock()
	page := 0
	if token := r.URL.Query().Get("nextPageToken"); token != "" {
		_, _ = fmt.Sscanf(token, "page-%d", &page)
	}
	if pages[page] == nil {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
		return
	}
	issues := make([]map[string]any, 0, len(pages[page]))
	for _, id := range pages[page] {
		issues = append(issues, map[string]any{"id": fmt.Sprint(id), "key": fmt.Sprintf("DL-%d", id)})
	}
	body := map[string]any{"issues": issues}
	if page+1 < len(pages) {
		body["nextPageToken"] = fmt.Sprintf("page-%d", page+1)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// When collectIssues fails in incremental mode, its state is not saved and the next attempt collects the same
// time range again. The records the failed attempt appended to the raw table must not stay there: otherwise
// every failure leaves a copy of them behind, the raw table keeps growing and extractIssues has to process all
// the copies once a collection succeeds.
func TestCollectIssuesDiscardsRawDataOfFailedAttempts(t *testing.T) {
	var plugin impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", plugin)
	dataflowTester.Cfg.Set("API_REQUESTS_PER_HOUR", 360000)
	dataflowTester.Cfg.Set("API_RETRY", 0)
	const connectionId, boardId = 1, 8
	const rawTable = "_raw_jira_api_issues"
	dataflowTester.FlushRawTable(rawTable)
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})

	server := &fakeJiraSearch{}
	httpServer := httptest.NewServer(server)
	defer httpServer.Close()

	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)
	collect := func() error {
		taskData := &tasks.JiraTaskData{
			Options: &tasks.JiraOptions{ConnectionId: connectionId, BoardId: boardId, PageSize: 2, ScopeConfig: &models.JiraScopeConfig{}},
		}
		// an incremental sync policy, as for a regular, scheduled pipeline run
		ctx := contextimpl.NewStandaloneSubTaskContext(context.Background(), basicRes, "jira", taskData, "jira", &coremodels.SyncPolicy{})
		apiClient, err := api.NewApiClient(context.Background(), httpServer.URL, nil, 0, "", basicRes)
		require.Nil(t, err)
		taskData.ApiClient, err = api.CreateAsyncApiClient(ctx.TaskContext(), apiClient, nil)
		require.Nil(t, err)
		defer taskData.ApiClient.Release()
		return tasks.CollectIssuesMeta.EntryPoint(ctx)
	}
	collectedIssueIds := func() []int {
		var rows []api.RawData
		require.Nil(t, dataflowTester.Dal.All(&rows, dal.From(rawTable), dal.Orderby("id")))
		ids := make([]int, 0, len(rows))
		for _, row := range rows {
			var issue struct {
				Id string `json:"id"`
			}
			require.Nil(t, json.Unmarshal(row.Data, &issue))
			var id int
			_, _ = fmt.Sscan(issue.Id, &id)
			ids = append(ids, id)
		}
		return ids
	}

	// the first collection is a full sync and succeeds
	server.setPages([]int{1, 2}, []int{3, 4})
	require.Nil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4}, collectedIssueIds())

	// incremental collections then fail on their second page, after the first one was saved
	server.setPages([]int{3, 5}, nil)
	assert.NotNil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4, 3, 5}, collectedIssueIds(), "the records of a failed attempt are kept until the next attempt")
	assert.NotNil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4, 3, 5}, collectedIssueIds(), "the next attempt replaces the records of the failed one")
	assert.NotNil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4, 3, 5}, collectedIssueIds())

	// the collection eventually succeeds: it leaves only its own records next to those of the previous success
	server.setPages([]int{3, 5}, []int{6})
	require.Nil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4, 3, 5, 6}, collectedIssueIds())

	// and the records of a successful collection are never discarded by the next one
	server.setPages([]int{6, 7})
	require.Nil(t, collect())
	assert.Equal(t, []int{1, 2, 3, 4, 3, 5, 6, 6, 7}, collectedIssueIds())
}
