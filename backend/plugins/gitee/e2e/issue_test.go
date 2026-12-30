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

	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/gitee/impl"
	"github.com/apache/devlake/plugins/gitee/models"
	"github.com/apache/devlake/plugins/gitee/tasks"
)

func newTaskData() *tasks.GiteeTaskData {
	return &tasks.GiteeTaskData{
		Options: &tasks.GiteeOptions{
			ConnectionId: 1,
			Owner:        "devlake-test",
			Repo:         "demo",
		},
		Repo: &models.GiteeRepo{GiteeId: 8000001},
	}
}

// The tool tables also hold rows of connection 2, which has the same
// repository. Its comments and labels point at issue 1001, an id that
// connection 1 also has, and must not be converted for connection 1.
func TestGiteeIssueChildrenDataFlow(t *testing.T) {
	var gitee impl.Gitee
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitee", gitee)
	taskData := newTaskData()

	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_issues.csv", &models.GiteeIssue{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_issue_comments.csv", &models.GiteeIssueComment{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_issue_labels.csv", &models.GiteeIssueLabel{})

	dataflowTester.FlushTabler(&ticket.IssueComment{})
	dataflowTester.Subtask(tasks.ConvertIssueCommentsMeta, taskData)
	dataflowTester.VerifyTable(
		ticket.IssueComment{},
		"./snapshot_tables/issue_comments.csv",
		e2ehelper.ColumnWithRawData(
			"id",
			"issue_id",
			"body",
			"account_id",
			"created_date",
			"updated_date",
		),
	)

	dataflowTester.FlushTabler(&ticket.IssueLabel{})
	dataflowTester.Subtask(tasks.ConvertIssueLabelsMeta, taskData)
	dataflowTester.VerifyTable(
		ticket.IssueLabel{},
		"./snapshot_tables/issue_labels.csv",
		e2ehelper.ColumnWithRawData(
			"issue_id",
			"label_name",
		),
	)
}
