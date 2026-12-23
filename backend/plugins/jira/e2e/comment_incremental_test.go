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
	"encoding/json"
	"fmt"
	"testing"
	"time"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/jira/impl"
	"github.com/apache/devlake/plugins/jira/models"
	"github.com/apache/devlake/plugins/jira/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIssueCommentsIncremental checks extractIssueComments and convertIssueComments together: an
// incremental run reads only the comment raw rows collected since the previous run, so it rewrites
// only the comment tool rows of the issues collected again, and the convertor converts only those.
func TestIssueCommentsIncremental(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	taskData := &tasks.JiraTaskData{
		Options:        &tasks.JiraOptions{ConnectionId: incConnectionId, BoardId: incBoardId},
		JiraServerInfo: models.JiraServerInfo{DeploymentType: models.DeploymentCloud},
	}
	const rawTable = "_raw_" + tasks.RAW_ISSUE_COMMENT_TABLE
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushRawTable(rawTable)
	dataflowTester.FlushTabler(&models.JiraIssue{})
	dataflowTester.FlushTabler(&models.JiraBoardIssue{})
	dataflowTester.FlushTabler(&models.JiraIssueComment{})
	dataflowTester.FlushTabler(&ticket.IssueComment{})

	db := dataflowTester.Db
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	for _, issueId := range []uint64{issueChanged, issueUntouched} {
		require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId, IssueId: issueId}).Error)
		require.NoError(t, db.Create(&models.JiraIssue{
			ConnectionId: incConnectionId, IssueId: issueId, Created: lastWeek, Updated: lastWeek,
			NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
		}).Error)
	}
	params := (&api.SubtaskCommonArgs{Params: tasks.JiraApiParams{ConnectionId: incConnectionId, BoardId: incBoardId}}).GetRawDataParams()
	addRawComment := func(issueId uint64, body string) {
		data, err := json.Marshal(map[string]any{
			"id": fmt.Sprintf("%d00", issueId), "body": body,
			"created": "2026-12-01T10:00:00.000+0000", "updated": time.Now().UTC().Format("2006-01-02T15:04:05.000-0700"),
		})
		require.NoError(t, err)
		input, err := json.Marshal(map[string]any{"issue_id": issueId, "update_time": time.Now().UTC()})
		require.NoError(t, err)
		require.NoError(t, db.Table(rawTable).Create(&api.RawData{Params: params, Data: data, Input: input, CreatedAt: time.Now()}).Error)
	}
	addRawComment(issueChanged, "first")
	addRawComment(issueUntouched, "stays")

	// first run: full sync of both subtasks
	runSubtaskKeepingState(t, dataflowTester, tasks.ExtractIssueCommentsMeta, taskData)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueCommentsMeta, taskData)
	require.Equal(t, map[string]string{"1": "first", "3": "stays"}, domainCommentBodies(t, dataflowTester))

	// Mark the domain row of the untouched issue. It may only change if the incremental run
	// converts that issue again, which it must not, since nothing about it was collected.
	require.NoError(t, db.Model(&ticket.IssueComment{}).
		Where("issue_id = ?", jiraDomainIssueId(issueUntouched)).Update("body", "not converted again").Error)

	// the comments of one issue are collected again
	addRawComment(issueChanged, "edited")
	runSubtaskKeepingState(t, dataflowTester, tasks.ExtractIssueCommentsMeta, taskData)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueCommentsMeta, taskData)
	assert.Equal(t, map[string]string{"1": "edited", "3": "not converted again"}, domainCommentBodies(t, dataflowTester),
		"an incremental run converts only the comments of the issue collected again")

	// full sync: everything is converted again
	dataflowTester.Subtask(tasks.ConvertIssueCommentsMeta, taskData)
	assert.Equal(t, map[string]string{"1": "edited", "3": "stays"}, domainCommentBodies(t, dataflowTester))
}

// domainCommentBodies returns the body of each domain comment by Jira issue id.
func domainCommentBodies(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) map[string]string {
	t.Helper()
	var rows []ticket.IssueComment
	require.NoError(t, dataflowTester.Db.Find(&rows).Error)
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[jiraIssueSuffix(r.IssueId)] = r.Body
	}
	return out
}

func jiraDomainIssueId(issueId uint64) string {
	return fmt.Sprintf("jira:JiraIssue:%d:%d", incConnectionId, issueId)
}
