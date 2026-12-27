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
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	coreModels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/github/impl"
	"github.com/apache/devlake/plugins/github/models"
	"github.com/apache/devlake/plugins/github/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var prAssigneeRawTables = []string{"_raw_github_api_pull_requests", "_raw_github_graphql_prs"}

// TestGithubPrAssigneeConvertorIncremental checks that pull_request_assignees follows the tool
// layer on incremental runs: new assignees are added and the ones a pull request lost are removed,
// no matter whether the github or the github_graphql plugin collected it.
func TestGithubPrAssigneeConvertorIncremental(t *testing.T) {
	for _, rawTable := range prAssigneeRawTables {
		t.Run(rawTable, func(t *testing.T) {
			tester := newPrAssigneeTester(t, rawTable)
			convert := func() []string {
				t.Helper()
				tester.runIncrementally(tasks.ConvertPullRequestsMeta)
				tester.runIncrementally(tasks.ConvertPullRequestAssigneesMeta)
				return tester.domainAssignees()
			}

			tester.extractSampleData()
			assert.Equal(t, prAssigneesBefore, convert())

			tester.reassign()
			assert.Equal(t, prAssigneesAfter, convert())
			assert.Equal(t, prAssigneesAfter, convert(), "a run without new data must not change anything")
		})
	}
}

// TestGithubPrAssigneeConvertorAlone checks that Convert PR Assignees cleans up after itself
// when Convert Pull Requests does not run.
func TestGithubPrAssigneeConvertorAlone(t *testing.T) {
	for _, rawTable := range prAssigneeRawTables {
		t.Run(rawTable, func(t *testing.T) {
			tester := newPrAssigneeTester(t, rawTable)
			convert := func() []string {
				t.Helper()
				tester.runIncrementally(tasks.ConvertPullRequestAssigneesMeta)
				return tester.domainAssignees()
			}

			tester.extractSampleData()
			assert.Equal(t, prAssigneesBefore, convert())

			tester.reassign()
			assert.Equal(t, prAssigneesAfter, convert())
		})
	}
}

// TestGithubPrAssigneeConvertorFullSync checks that a full sync removes the assignees a pull
// request lost, whichever raw table the rows came from.
func TestGithubPrAssigneeConvertorFullSync(t *testing.T) {
	for _, rawTable := range prAssigneeRawTables {
		t.Run(rawTable, func(t *testing.T) {
			tester := newPrAssigneeTester(t, rawTable)
			convert := func() []string {
				t.Helper()
				tester.dataflowTester.Subtask(tasks.ConvertPullRequestAssigneesMeta, tester.taskData)
				return tester.domainAssignees()
			}

			tester.extractSampleData()
			assert.Equal(t, prAssigneesBefore, convert())

			tester.reassign()
			assert.Equal(t, prAssigneesAfter, convert())

			// the last assignees of the repo go
			tester.extract(1, 134018330, 1001, nil)
			tester.extract(1, 134018330, 1003, nil)
			assert.Empty(t, convert())
		})
	}
}

var prAssigneesBefore = []string{
	"github:GithubPullRequest:1:1001 github:GithubAccount:1:31 alice",
	"github:GithubPullRequest:1:1001 github:GithubAccount:1:32 bob",
	"github:GithubPullRequest:1:1002 github:GithubAccount:1:31 alice",
	"github:GithubPullRequest:1:1003 github:GithubAccount:1:31 alice",
}

var prAssigneesAfter = []string{
	"github:GithubPullRequest:1:1001 github:GithubAccount:1:33 carol",
	"github:GithubPullRequest:1:1003 github:GithubAccount:1:31 alice",
}

type prAssigneeTester struct {
	t              *testing.T
	dataflowTester *e2ehelper.DataFlowTester
	taskData       *tasks.GithubTaskData
	rawTable       string
}

func newPrAssigneeTester(t *testing.T, rawTable string) *prAssigneeTester {
	var githubPlugin impl.Github
	dataflowTester := e2ehelper.NewDataFlowTester(t, "github", githubPlugin)
	dataflowTester.FlushTabler(&models.GithubPullRequest{})
	dataflowTester.FlushTabler(&models.GithubPrAssignee{})
	dataflowTester.FlushTabler(&code.PullRequest{})
	dataflowTester.FlushTabler(&code.PullRequestAssignee{})
	dataflowTester.FlushTabler(&coreModels.SubtaskState{})
	return &prAssigneeTester{
		t:              t,
		dataflowTester: dataflowTester,
		taskData: &tasks.GithubTaskData{
			Options: &tasks.GithubOptions{
				ConnectionId: 1,
				Name:         "panjf2000/ants",
				GithubId:     134018330,
			},
		},
		rawTable: rawTable,
	}
}

// extract writes a pull request and its assignees the way the extractors do
func (tester *prAssigneeTester) extract(connectionId uint64, repoId int, pullRequestId int, assignees map[int]string) {
	t := tester.t
	t.Helper()
	origin := common.NoPKModel{RawDataOrigin: common.RawDataOrigin{
		RawDataTable:  tester.rawTable,
		RawDataParams: `{"ConnectionId":1,"Name":"panjf2000/ants"}`,
	}}
	created := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	require.NoError(t, tester.dataflowTester.Dal.CreateOrUpdate(&models.GithubPullRequest{
		ConnectionId:    connectionId,
		GithubId:        pullRequestId,
		RepoId:          repoId,
		Number:          pullRequestId,
		GithubCreatedAt: created,
		GithubUpdatedAt: created,
		NoPKModel:       origin,
	}))
	require.NoError(t, tester.dataflowTester.Dal.Delete(&models.GithubPrAssignee{},
		dal.Where("connection_id = ? AND pull_request_id = ?", connectionId, pullRequestId)))
	for accountId, username := range assignees {
		require.NoError(t, tester.dataflowTester.Dal.CreateOrUpdate(&models.GithubPrAssignee{
			ConnectionId:  connectionId,
			PullRequestId: pullRequestId,
			AccountId:     accountId,
			RepoId:        repoId,
			Username:      username,
			NoPKModel:     origin,
		}))
	}
}

// extractSampleData writes the pull requests that prAssigneesBefore expects
func (tester *prAssigneeTester) extractSampleData() {
	tester.extract(1, 134018330, 1001, map[int]string{31: "alice", 32: "bob"})
	tester.extract(1, 134018330, 1002, map[int]string{31: "alice"})
	tester.extract(1, 134018330, 1003, map[int]string{31: "alice"})
	tester.extract(1, 999, 1004, map[int]string{31: "alice"})       // another repo
	tester.extract(2, 134018330, 1005, map[int]string{31: "alice"}) // another connection
}

// reassign gives 1001 a new assignee and takes the only one of 1002 away, 1003 stays as it is
func (tester *prAssigneeTester) reassign() {
	tester.extract(1, 134018330, 1001, map[int]string{33: "carol"})
	tester.extract(1, 134018330, 1002, nil)
}

func (tester *prAssigneeTester) runIncrementally(subtaskMeta plugin.SubTaskMeta) {
	runSubtaskIncrementally(tester.t, tester.dataflowTester, subtaskMeta, tester.taskData)
	// keep the next extraction clear of the start time of this run
	time.Sleep(20 * time.Millisecond)
}

func (tester *prAssigneeTester) domainAssignees() []string {
	tester.t.Helper()
	var rows []code.PullRequestAssignee
	require.NoError(tester.t, tester.dataflowTester.Dal.All(&rows, dal.Orderby("pull_request_id, assignee_id")))
	result := make([]string, len(rows))
	for i, row := range rows {
		result[i] = row.PullRequestId + " " + row.AssigneeId + " " + row.UserName
	}
	return result
}
