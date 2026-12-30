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
	"testing"
	"time"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/jira/impl"
	"github.com/apache/devlake/plugins/jira/models"
	"github.com/apache/devlake/plugins/jira/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/schema"
)

// TestWorklogExtractorIncremental checks that an incremental run of
// extractWorklogs reads only the raw rows added since its previous run, and
// that a full sync still reads all of them.
func TestWorklogExtractorIncremental(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: 2, BoardId: 8},
	}
	beginJiraStatefulScenario(dataflowTester)
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_jira_api_worklogs.csv", "_raw_jira_api_worklogs")
	dataflowTester.FlushTabler(&models.JiraWorklog{})

	// first run: no previous state, so a full sync of every raw row
	runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractWorklogsMeta, taskData)
	dataflowTester.VerifyTable(
		models.JiraWorklog{},
		"./snapshot_tables/_tool_jira_worklogs.csv",
		e2ehelper.ColumnWithRawData(
			"connection_id", "issue_id", "worklog_id", "author_id", "update_author_id",
			"time_spent", "time_spent_seconds", "updated", "started", "issue_updated",
		),
	)
	all := worklogTimeSpent(t, dataflowTester)
	require.NotEmpty(t, all)

	// remove one extracted worklog, and collect a newer version of another one
	const removedWorklog = "10010" // raw row 1248
	const updatedWorklog = "10218" // raw row 1249
	require.NoError(t, dataflowTester.Db.Where("connection_id = ? AND worklog_id = ?", 2, removedWorklog).Delete(&models.JiraWorklog{}).Error)
	appendJiraRawRow(t, dataflowTester, "_raw_jira_api_worklogs", 1249, map[string]any{"timeSpent": "3h"})

	// incremental run: only the new raw row is read
	runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractWorklogsMeta, taskData)
	spent := worklogTimeSpent(t, dataflowTester)
	assert.Len(t, spent, len(all)-1)
	assert.NotContains(t, spent, removedWorklog, "an incremental run must not read old raw rows again")
	assert.Equal(t, "3h", spent[updatedWorklog])

	// full sync: every raw row is read again, and the newest raw row wins
	dataflowTester.Subtask(tasks.ExtractWorklogsMeta, taskData)
	spent = worklogTimeSpent(t, dataflowTester)
	assert.Len(t, spent, len(all))
	assert.Contains(t, spent, removedWorklog, "a full sync must read all raw rows")
	assert.Equal(t, "3h", spent[updatedWorklog], "the newest raw row must win")
}

// TestRemotelinkExtractorIncremental checks that an incremental run of
// extractRemotelinks reads only new raw rows, and that changing the commit
// patterns of the scope config makes the next run a full sync.
func TestRemotelinkExtractorIncremental(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	scopeConfig := &models.JiraScopeConfig{
		RemotelinkCommitShaPattern: ".*/commit/(.*)",
		RemotelinkRepoPattern: []models.CommitUrlPattern{
			{Regex: `https://example.com/(?P<namespace>\S+)/(?P<repo_name>\S+)/-/commits/(?P<commit_sha>\w{40})`},
		},
	}
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: 2, BoardId: 8, ScopeConfig: scopeConfig},
	}
	beginJiraStatefulScenario(dataflowTester)
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_jira_api_remotelinks.csv", "_raw_jira_api_remotelinks")
	dataflowTester.FlushTabler(&models.JiraRemotelink{})
	dataflowTester.FlushTabler(&models.JiraIssueCommit{})

	// first run: full sync, same result as the existing data flow test
	runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractRemotelinksMeta, taskData)
	dataflowTester.VerifyTable(
		models.JiraRemotelink{},
		"./snapshot_tables/_tool_jira_remotelinks.csv",
		e2ehelper.ColumnWithRawData("connection_id", "remotelink_id", "issue_id", "self", "title", "url", "issue_updated"),
	)
	all := remotelinkTitles(t, dataflowTester)
	require.NotEmpty(t, all)
	commits := countIssueCommits(t, dataflowTester)
	require.NotZero(t, commits)

	// remove one extracted link, and collect a newer version of another one
	const removedLink = uint64(10042) // raw row 101041
	const updatedLink = uint64(10035) // raw row 101042
	require.NoError(t, dataflowTester.Db.Where("connection_id = ? AND remotelink_id = ?", 2, removedLink).Delete(&models.JiraRemotelink{}).Error)
	appendJiraRawRow(t, dataflowTester, "_raw_jira_api_remotelinks", 101042, map[string]any{"object": map[string]any{
		"url":   "https://example.com/-/commit/8f91020bcf684c6ad07adfafa3d8a2f826686c42",
		"title": "renamed link",
	}})

	// incremental run: only the new raw row is read
	runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractRemotelinksMeta, taskData)
	titles := remotelinkTitles(t, dataflowTester)
	assert.Len(t, titles, len(all)-1)
	assert.NotContains(t, titles, removedLink, "an incremental run must not read old raw rows again")
	assert.Equal(t, "renamed link", titles[updatedLink])

	// a changed commit pattern must re-match every link: the next run is a full sync
	require.NoError(t, dataflowTester.Db.Where("connection_id = ?", 2).Delete(&models.JiraIssueCommit{}).Error)
	scopeConfig.RemotelinkCommitShaPattern = ".*/commit/([0-9a-f]{40})"
	runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractRemotelinksMeta, taskData)
	titles = remotelinkTitles(t, dataflowTester)
	assert.Len(t, titles, len(all), "a config change must read all raw rows")
	assert.Equal(t, "renamed link", titles[updatedLink], "the newest raw row must win")
	assert.Equal(t, commits, countIssueCommits(t, dataflowTester), "every issue commit is extracted again")
}

// TestIssueExtractorIncrementalSprints checks that an incremental run replaces the sprints of a
// re-collected issue: once Jira does not list a sprint for the issue anymore, the issue leaves it
// in the tool layer and in the domain layer, and other issues keep their sprints.
func TestIssueExtractorIncrementalSprints(t *testing.T) {
	const rawTable = "_raw_jira_api_issues"
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: 2, BoardId: 8, ScopeConfig: &models.JiraScopeConfig{}},
	}
	beginJiraStatefulScenario(dataflowTester)
	dataflowTester.FlushRawTable(rawTable)
	for _, table := range []schema.Tabler{
		&models.JiraIssue{},
		&models.JiraBoardIssue{},
		&models.JiraSprintIssue{},
		&models.JiraIssueComment{},
		&models.JiraIssueChangelogs{},
		&models.JiraIssueChangelogItems{},
		&models.JiraWorklog{},
		&models.JiraAccount{},
		&models.JiraIssueType{},
		&models.JiraIssueLabel{},
		&models.JiraIssueRelationship{},
		&models.JiraIssueField{},
		&ticket.SprintIssue{},
	} {
		dataflowTester.FlushTabler(table)
	}
	require.NoError(t, dataflowTester.Db.Create(&models.JiraIssueField{
		ConnectionId: 2, BoardId: 8, ID: "customfield_10020", Name: "Sprint", SchemaCustom: "com.pyxis.greenhopper.jira:gh-sprint",
	}).Error)
	// collect stores a response of Jira in which the issue is in the given sprints
	collect := func(issueId int, sprintIds ...int) {
		sprints := make([]map[string]any, 0, len(sprintIds))
		for _, id := range sprintIds {
			sprints = append(sprints, map[string]any{"id": id, "name": fmt.Sprintf("Sprint %d", id)})
		}
		data, err := json.Marshal(map[string]any{
			"id":  fmt.Sprint(issueId),
			"key": fmt.Sprintf("EE-%d", issueId),
			"fields": map[string]any{
				"created":           "2026-01-01T00:00:00.000+0000",
				"updated":           time.Now().Format("2006-01-02T15:04:05.000-0700"),
				"customfield_10020": sprints,
			},
		})
		require.NoError(t, err)
		require.NoError(t, dataflowTester.Db.Table(rawTable).Create(&api.RawData{
			Params: `{"ConnectionId":2,"BoardId":8}`, Data: data, Input: json.RawMessage(`{}`), CreatedAt: time.Now(),
		}).Error)
	}
	run := func() {
		runJiraSubtaskPreservingState(t, dataflowTester, tasks.ExtractIssuesMeta, taskData)
		runJiraSubtaskPreservingState(t, dataflowTester, tasks.ConvertSprintIssuesMeta, taskData)
	}

	// first run: no previous state, so a full sync
	collect(1, 10)
	collect(2, 10)
	collect(3, 10)
	collect(4, 10)
	// a row of another connection must never be touched
	require.NoError(t, dataflowTester.Db.Create(&models.JiraSprintIssue{ConnectionId: 3, SprintId: 10, IssueId: 1}).Error)
	run()
	assert.Equal(t, []string{"2:1:10", "2:2:10", "2:3:10", "2:4:10", "3:1:10"}, toolSprintIssues(t, dataflowTester))

	// incremental run: issue 1 was moved to sprint 11, issue 2 went back to the backlog, and issue 3
	// was not finished in sprint 10 and continues in sprint 11. Issue 4 did not change.
	collect(1, 11)
	collect(2)
	collect(3, 10, 11)
	run()
	assert.Equal(t, []string{"2:1:11", "2:3:10", "2:3:11", "2:4:10", "3:1:10"}, toolSprintIssues(t, dataflowTester))
	var domainRows []ticket.SprintIssue
	require.NoError(t, dataflowTester.Db.Order("issue_id, sprint_id").Find(&domainRows).Error)
	domain := make([]string, 0, len(domainRows))
	for _, row := range domainRows {
		domain = append(domain, row.IssueId+" "+row.SprintId)
	}
	assert.Equal(t, []string{
		"jira:JiraIssue:2:1 jira:JiraSprint:2:11",
		"jira:JiraIssue:2:3 jira:JiraSprint:2:10",
		"jira:JiraIssue:2:3 jira:JiraSprint:2:11",
		"jira:JiraIssue:2:4 jira:JiraSprint:2:10",
	}, domain)
}

// toolSprintIssues returns "<connection id>:<issue id>:<sprint id>" for every sprint membership, sorted.
func toolSprintIssues(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) []string {
	t.Helper()
	var rows []models.JiraSprintIssue
	require.NoError(t, dataflowTester.Db.Order("connection_id, issue_id, sprint_id").Find(&rows).Error)
	result := make([]string, 0, len(rows))
	for _, row := range rows {
		result = append(result, fmt.Sprintf("%d:%d:%d", row.ConnectionId, row.IssueId, row.SprintId))
	}
	return result
}

// beginJiraStatefulScenario removes stored states, so that the first extractor run is a full sync.
func beginJiraStatefulScenario(dataflowTester *e2ehelper.DataFlowTester) {
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})
}

// runJiraSubtaskPreservingState runs a subtask without the forced full sync of DataFlowTester.Subtask.
func runJiraSubtaskPreservingState(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, subtaskMeta plugin.SubTaskMeta, taskData interface{}) {
	t.Helper()
	subtaskCtx := contextimpl.NewStandaloneSubTaskContext(
		context.Background(),
		runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db),
		dataflowTester.Name,
		taskData,
		subtaskMeta.Name,
		&coremodels.SyncPolicy{},
	)
	require.NoError(t, subtaskMeta.EntryPoint(subtaskCtx))
}

// appendJiraRawRow adds a new raw row, created now, with the data of an existing row and the given changes.
func appendJiraRawRow(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, table string, sourceId uint64, changes map[string]any) {
	t.Helper()
	row := &api.RawData{}
	require.NoError(t, dataflowTester.Db.Table(table).First(row, sourceId).Error)
	data := map[string]any{}
	require.NoError(t, json.Unmarshal(row.Data, &data))
	for k, v := range changes {
		data[k] = v
	}
	var err error
	row.Data, err = json.Marshal(data)
	require.NoError(t, err)
	var maxId uint64
	require.NoError(t, dataflowTester.Db.Table(table).Select("COALESCE(MAX(id), 0)").Row().Scan(&maxId))
	row.ID = maxId + 1
	row.CreatedAt = time.Now()
	require.NoError(t, dataflowTester.Db.Table(table).Create(row).Error)
}

func worklogTimeSpent(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) map[string]string {
	t.Helper()
	var worklogs []models.JiraWorklog
	require.NoError(t, dataflowTester.Db.Where("connection_id = ?", 2).Find(&worklogs).Error)
	spent := make(map[string]string, len(worklogs))
	for _, w := range worklogs {
		spent[w.WorklogId] = w.TimeSpent
	}
	return spent
}

func remotelinkTitles(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) map[uint64]string {
	t.Helper()
	var links []models.JiraRemotelink
	require.NoError(t, dataflowTester.Db.Where("connection_id = ?", 2).Find(&links).Error)
	titles := make(map[uint64]string, len(links))
	for _, l := range links {
		titles[l.RemotelinkId] = l.Title
	}
	return titles
}

func countIssueCommits(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) int64 {
	t.Helper()
	var n int64
	require.NoError(t, dataflowTester.Db.Model(&models.JiraIssueCommit{}).Where("connection_id = ?", 2).Count(&n).Error)
	return n
}
