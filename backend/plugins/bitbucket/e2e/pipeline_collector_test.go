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
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/bitbucket/impl"
	"github.com/apache/devlake/plugins/bitbucket/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePipelines serves pipelines created 6 hours apart. Like Bitbucket it ignores `q`, honours `sort` and returns the
// total number of pipelines as `size`.
type fakePipelines struct {
	newest   time.Time
	total    int
	requests atomic.Int32
}

func (f *fakePipelines) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pagelen, _ := strconv.Atoi(q.Get("pagelen"))
	values := []map[string]any{}
	for i := (page - 1) * pagelen; i < page*pagelen && i < f.total; i++ {
		age := f.total - 1 - i // oldest first by default
		if q.Get("sort") == "-created_on" {
			age = i
		}
		values = append(values, map[string]any{
			"uuid":       fmt.Sprintf("{%d}", age),
			"created_on": f.newest.Add(-time.Duration(age) * 6 * time.Hour).Format(time.RFC3339),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"values": values, "page": page, "pagelen": pagelen, "size": f.total})
}

func TestCollectPipelinesIncrementally(t *testing.T) {
	const rawTable = "_raw_bitbucket_api_pipelines"
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	dataflowTester.Cfg.Set("API_REQUESTS_PER_HOUR", 360000)
	dataflowTester.FlushRawTable(rawTable)
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})

	bitbucket := &fakePipelines{newest: time.Now().Add(-time.Hour), total: 400}
	server := httptest.NewServer(bitbucket)
	defer server.Close()
	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)

	collect := func() (requests int, added int) {
		before, err := dataflowTester.Dal.Count(dal.From(rawTable))
		require.Nil(t, err)
		bitbucket.requests.Store(0)
		taskData := &tasks.BitbucketTaskData{Options: &tasks.BitbucketOptions{ConnectionId: 1, FullName: "likyh/likyhphp"}}
		ctx := contextimpl.NewStandaloneSubTaskContext(context.Background(), basicRes, "bitbucket", taskData, "bitbucket", &coremodels.SyncPolicy{})
		apiClient, err := api.NewApiClient(context.Background(), server.URL+"/", nil, 0, "", basicRes)
		require.Nil(t, err)
		taskData.ApiClient, err = api.CreateAsyncApiClient(ctx.TaskContext(), apiClient, nil)
		require.Nil(t, err)
		defer taskData.ApiClient.Release()
		require.Nil(t, tasks.CollectApiPipelinesMeta.EntryPoint(ctx))
		after, err := dataflowTester.Dal.Count(dal.From(rawTable))
		require.Nil(t, err)
		return int(bitbucket.requests.Load()), int(after - before)
	}

	requests, added := collect()
	assert.Equal(t, 400, added, "the first run collects every pipeline")
	assert.Equal(t, 8, requests)

	requests, added = collect()
	assert.Equal(t, 120, added, "the next run collects only the last 30 days")
	assert.Equal(t, 3, requests, "and stops at the first page that reaches older pipelines")
}
