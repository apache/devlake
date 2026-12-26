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
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/github/impl"
	"github.com/apache/devlake/plugins/github/models"
	"github.com/apache/devlake/plugins/github/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGithubPrAssigneeConvertorIncremental checks that pull_request_assignees follows the tool
// layer on incremental runs: new assignees are added and the ones a pull request lost are removed,
// no matter whether the github or the github_graphql plugin collected it.
func TestGithubPrAssigneeConvertorIncremental(t *testing.T) {
	for _, rawTable := range []string{"_raw_github_api_pull_requests", "_raw_github_graphql_prs"} {
		t.Run(rawTable, func(t *testing.T) {
			var githubPlugin impl.Github
			dataflowTester := e2ehelper.NewDataFlowTester(t, "github", githubPlugin)
			taskData := &tasks.GithubTaskData{
				Options: &tasks.GithubOptions{
					ConnectionId: 1,
					Name:         "panjf2000/ants",
					GithubId:     134018330,
				},
			}
			dataflowTester.FlushTabler(&models.GithubPullRequest{})
			dataflowTester.FlushTabler(&models.GithubPrAssignee{})
			dataflowTester.FlushTabler(&code.PullRequest{})
			dataflowTester.FlushTabler(&code.PullRequestAssignee{})
			dataflowTester.FlushTabler(&coreModels.SubtaskState{})

			// extract writes a pull request and its assignees the way the extractors do
			extract := func(connectionId uint64, repoId int, pullRequestId int, assignees map[int]string) {
				t.Helper()
				origin := common.NoPKModel{RawDataOrigin: common.RawDataOrigin{
					RawDataTable:  rawTable,
					RawDataParams: `{"ConnectionId":1,"Name":"panjf2000/ants"}`,
				}}
				created := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
				require.NoError(t, dataflowTester.Dal.CreateOrUpdate(&models.GithubPullRequest{
					ConnectionId:    connectionId,
					GithubId:        pullRequestId,
					RepoId:          repoId,
					Number:          pullRequestId,
					GithubCreatedAt: created,
					GithubUpdatedAt: created,
					NoPKModel:       origin,
				}))
				require.NoError(t, dataflowTester.Dal.Delete(&models.GithubPrAssignee{},
					dal.Where("connection_id = ? AND pull_request_id = ?", connectionId, pullRequestId)))
				for accountId, username := range assignees {
					require.NoError(t, dataflowTester.Dal.CreateOrUpdate(&models.GithubPrAssignee{
						ConnectionId:  connectionId,
						PullRequestId: pullRequestId,
						AccountId:     accountId,
						RepoId:        repoId,
						Username:      username,
						NoPKModel:     origin,
					}))
				}
			}
			convert := func() []string {
				t.Helper()
				runSubtaskIncrementally(t, dataflowTester, tasks.ConvertPullRequestsMeta, taskData)
				runSubtaskIncrementally(t, dataflowTester, tasks.ConvertPullRequestAssigneesMeta, taskData)
				// keep the next extraction clear of the start time of these runs
				time.Sleep(20 * time.Millisecond)
				var rows []code.PullRequestAssignee
				require.NoError(t, dataflowTester.Dal.All(&rows, dal.Orderby("pull_request_id, assignee_id")))
				result := make([]string, len(rows))
				for i, row := range rows {
					result[i] = row.PullRequestId + " " + row.AssigneeId + " " + row.UserName
				}
				return result
			}

			extract(1, 134018330, 1001, map[int]string{31: "alice", 32: "bob"})
			extract(1, 134018330, 1002, map[int]string{31: "alice"})
			extract(1, 134018330, 1003, map[int]string{31: "alice"})
			extract(1, 999, 1004, map[int]string{31: "alice"})       // another repo
			extract(2, 134018330, 1005, map[int]string{31: "alice"}) // another connection
			assert.Equal(t, []string{
				"github:GithubPullRequest:1:1001 github:GithubAccount:1:31 alice",
				"github:GithubPullRequest:1:1001 github:GithubAccount:1:32 bob",
				"github:GithubPullRequest:1:1002 github:GithubAccount:1:31 alice",
				"github:GithubPullRequest:1:1003 github:GithubAccount:1:31 alice",
			}, convert())

			// 1001 is reassigned, 1002 loses its only assignee and 1003 stays as it is
			extract(1, 134018330, 1001, map[int]string{33: "carol"})
			extract(1, 134018330, 1002, nil)
			expected := []string{
				"github:GithubPullRequest:1:1001 github:GithubAccount:1:33 carol",
				"github:GithubPullRequest:1:1003 github:GithubAccount:1:31 alice",
			}
			assert.Equal(t, expected, convert())
			assert.Equal(t, expected, convert(), "a run without new data must not change anything")
		})
	}
}
