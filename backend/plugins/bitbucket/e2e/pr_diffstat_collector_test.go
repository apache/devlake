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
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/bitbucket/impl"
	"github.com/apache/devlake/plugins/bitbucket/models"
	"github.com/apache/devlake/plugins/bitbucket/models/migrationscripts"
	"github.com/apache/devlake/plugins/bitbucket/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An open PR of 201 files (three pages), a merged PR of one file, a merged PR whose diff Bitbucket cannot compute (555) and
// a declined PR: the first two are collected and extracted, the third is skipped, the last is never requested.
func TestPrDiffstatCollector(t *testing.T) {
	const repo, open, merged, tooLarge, declined = "likyh/likyhphp", 1, 2, 3, 4
	files := map[int]int{open: 201, merged: 1, declined: 1}

	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	dataflowTester.Cfg.Set("API_REQUESTS_PER_HOUR", 360000)
	dataflowTester.Cfg.Set("API_RETRY", 0)
	dataflowTester.FlushRawTable("_raw_bitbucket_api_pull_request_diffstats")
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&models.BitbucketPullRequest{})
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})
	for id, state := range map[int]string{open: "OPEN", merged: "MERGED", tooLarge: "MERGED", declined: "DECLINED"} {
		require.Nil(t, dataflowTester.Dal.Create(&models.BitbucketPullRequest{
			ConnectionId: 1, RepoId: repo, BitbucketId: id, Number: id, State: state,
			BitbucketCreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), BitbucketUpdatedAt: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		}))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/repositories/"+repo+"/pullrequests/{id}/diffstat", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		assert.NotEqual(t, declined, id, "a declined PR is not requested")
		if id == tooLarge {
			w.WriteHeader(555)
			return
		}
		pagelen, _ := strconv.Atoi(r.URL.Query().Get("pagelen"))
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		values := []map[string]any{}
		for i := (page - 1) * pagelen; i < page*pagelen && i < files[id]; i++ {
			values = append(values, map[string]any{
				"lines_added": 2, "lines_removed": 1, "status": "modified", "new": map[string]any{"path": fmt.Sprintf("src/%d.go", i)},
			})
		}
		body := map[string]any{"values": values}
		// like Bitbucket, return next only when the fields filter asks for it
		if page*pagelen < files[id] && slices.Contains(strings.Split(r.URL.Query().Get("fields"), ","), "next") {
			body["next"] = fmt.Sprintf("http://%s%s?page=%d", r.Host, r.URL.Path, page+1)
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)
	taskData := &tasks.BitbucketTaskData{Options: &tasks.BitbucketOptions{ConnectionId: 1, FullName: repo}}
	ctx := contextimpl.NewStandaloneSubTaskContext(context.Background(), basicRes, "bitbucket", taskData, "bitbucket", &coremodels.SyncPolicy{})
	apiClient, err := api.NewApiClient(context.Background(), server.URL+"/", nil, 0, "", basicRes)
	require.Nil(t, err)
	taskData.ApiClient, err = api.CreateAsyncApiClient(ctx.TaskContext(), apiClient, nil)
	require.Nil(t, err)
	defer taskData.ApiClient.Release()

	require.Nil(t, tasks.CollectApiPrDiffstatsMeta.EntryPoint(ctx))
	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, taskData)

	for id, want := range map[int]int{open: 201, merged: 1, tooLarge: 0, declined: 0} {
		got, err := dataflowTester.Dal.Count(dal.From(&models.BitbucketPrFile{}), dal.Where("pull_request_id = ?", id))
		require.Nil(t, err)
		assert.Equal(t, int64(want), got, "files of PR %d", id)
	}
}

// Two files of a PR whose paths differ only in case are two rows, on MySQL too.
func TestPrFileTableKeepsPathCase(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	db := dataflowTester.Dal
	require.Nil(t, db.DropTables(&models.BitbucketPrFile{}))
	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)
	for _, script := range migrationscripts.All() {
		if script.Version() == 20261222090000 {
			require.Nil(t, script.Up(basicRes))
		}
	}

	for _, path := range []string{"README.md", "readme.md"} {
		require.Nil(t, db.CreateOrUpdate(&models.BitbucketPrFile{ConnectionId: 1, RepoId: "likyh/likyhphp", PullRequestId: 1, FilePath: path}))
	}
	count, err := db.Count(dal.From(&models.BitbucketPrFile{}))
	require.Nil(t, err)
	assert.Equal(t, int64(2), count)
}
