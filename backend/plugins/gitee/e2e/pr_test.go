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

	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/gitee/impl"
	"github.com/apache/devlake/plugins/gitee/models"
	"github.com/apache/devlake/plugins/gitee/tasks"
)

// The tool tables also hold rows of connection 2, which has the same
// repository. Its comments, commits, issue links and labels point at pull
// request 3001, an id that connection 1 also has, and must not be converted
// for connection 1.
func TestGiteePullRequestChildrenDataFlow(t *testing.T) {
	var gitee impl.Gitee
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitee", gitee)
	taskData := newTaskData()

	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_requests.csv", &models.GiteePullRequest{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_request_comments.csv", &models.GiteePullRequestComment{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_request_commits.csv", &models.GiteePullRequestCommit{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_request_issues.csv", &models.GiteePullRequestIssue{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_request_labels.csv", &models.GiteePullRequestLabel{})

	dataflowTester.FlushTabler(&code.PullRequestComment{})
	dataflowTester.Subtask(tasks.ConvertPullRequestCommentsMeta, taskData)
	dataflowTester.VerifyTable(
		code.PullRequestComment{},
		"./snapshot_tables/pull_request_comments.csv",
		e2ehelper.ColumnWithRawData(
			"id",
			"pull_request_id",
			"body",
			"account_id",
			"created_date",
			"commit_sha",
		),
	)

	dataflowTester.FlushTabler(&code.PullRequestCommit{})
	dataflowTester.Subtask(tasks.ConvertPullRequestCommitsMeta, taskData)
	dataflowTester.VerifyTable(
		code.PullRequestCommit{},
		"./snapshot_tables/pull_request_commits.csv",
		e2ehelper.ColumnWithRawData(
			"commit_sha",
			"pull_request_id",
			"commit_author_name",
			"commit_author_email",
			"commit_authored_date",
		),
	)

	dataflowTester.FlushTabler(&crossdomain.PullRequestIssue{})
	dataflowTester.Subtask(tasks.ConvertPullRequestIssuesMeta, taskData)
	dataflowTester.VerifyTable(
		crossdomain.PullRequestIssue{},
		"./snapshot_tables/pull_request_issues.csv",
		e2ehelper.ColumnWithRawData(
			"pull_request_id",
			"issue_id",
			"pull_request_key",
			"issue_key",
		),
	)

	dataflowTester.FlushTabler(&code.PullRequestLabel{})
	dataflowTester.Subtask(tasks.ConvertPullRequestLabelsMeta, taskData)
	dataflowTester.VerifyTable(
		code.PullRequestLabel{},
		"./snapshot_tables/pull_request_labels.csv",
		e2ehelper.ColumnWithRawData(
			"pull_request_id",
			"label_name",
		),
	)
}
