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
	"reflect"
	"sort"
	"testing"
	"time"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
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

const (
	incConnectionId = uint64(7)
	incBoardId      = uint64(70)
	issueChanged    = uint64(1)  // re-extracted, keeps one label and gains one
	issueCleared    = uint64(2)  // re-extracted, lost all its labels
	issueUntouched  = uint64(3)  // not re-extracted
	issueOtherBoard = uint64(99) // on another board only
)

// TestIssueChildConvertersIncremental checks that an incremental run of the issue child converters
// (labels, sprint issues, worklogs, ...) only converts the children of issues re-extracted since
// the previous run, replaces their old domain rows, and that a full sync converts everything.
func TestIssueChildConvertersIncremental(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: incConnectionId, BoardId: incBoardId},
	}
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})
	dataflowTester.FlushTabler(&models.JiraIssue{})
	dataflowTester.FlushTabler(&models.JiraBoardIssue{})
	dataflowTester.FlushTabler(&models.JiraIssueLabel{})
	dataflowTester.FlushTabler(&models.JiraSprintIssue{})
	dataflowTester.FlushTabler(&ticket.IssueLabel{})
	dataflowTester.FlushTabler(&ticket.SprintIssue{})

	db := dataflowTester.Db
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	for _, issueId := range []uint64{issueChanged, issueCleared, issueUntouched} {
		require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId, IssueId: issueId}).Error)
	}
	require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId + 1, IssueId: issueOtherBoard}).Error)
	for _, issueId := range []uint64{issueChanged, issueCleared, issueUntouched, issueOtherBoard} {
		require.NoError(t, db.Create(&models.JiraIssue{
			ConnectionId: incConnectionId, IssueId: issueId, Created: lastWeek, Updated: lastWeek,
			NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
		}).Error)
	}
	addLabels(t, dataflowTester, issueChanged, "keep", "drop")
	addLabels(t, dataflowTester, issueCleared, "gone")
	addLabels(t, dataflowTester, issueUntouched, "stay")
	addLabels(t, dataflowTester, issueOtherBoard, "elsewhere")
	addSprintIssues(t, dataflowTester, 10, issueChanged, issueCleared, issueUntouched, issueOtherBoard)

	// first run: no previous state, so a full sync of the board
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueLabelsMeta, taskData)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertSprintIssuesMeta, taskData)
	assert.Equal(t, []string{"1:drop", "1:keep", "2:gone", "3:stay"}, domainLabels(t, dataflowTester))
	assert.Equal(t, []string{"10:1", "10:2", "10:3"}, domainSprintIssues(t, dataflowTester),
		"only sprint memberships of the board's issues are converted")

	// The issue extractor runs again for two issues. Like issue_extractor.go it deletes their labels
	// and sprint memberships, then upserts the issue rows and the new children with BatchSave.
	reextract := func(issueId uint64) {
		require.NoError(t, db.Where("connection_id = ? AND issue_id = ?", incConnectionId, issueId).Delete(&models.JiraIssueLabel{}).Error)
		require.NoError(t, db.Where("connection_id = ? AND issue_id = ?", incConnectionId, issueId).Delete(&models.JiraSprintIssue{}).Error)
		batchSave(t, dataflowTester, &models.JiraIssue{ConnectionId: incConnectionId, IssueId: issueId, Created: lastWeek, Updated: lastWeek})
	}
	reextract(issueChanged)
	addLabels(t, dataflowTester, issueChanged, "keep", "new")
	addSprintIssues(t, dataflowTester, 11, issueChanged)
	reextract(issueCleared)
	// A child row written without its issue row, as worklogs, comments and remote links are by their
	// own extractors, possibly in a later run: the incremental run must convert it too.
	addLabels(t, dataflowTester, issueUntouched, "late")

	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueLabelsMeta, taskData)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertSprintIssuesMeta, taskData)
	assert.Equal(t, []string{"1:keep", "1:new", "3:late", "3:stay"}, domainLabels(t, dataflowTester))
	assert.Equal(t, []string{"11:1", "10:3"}, domainSprintIssues(t, dataflowTester))

	// nothing was written since: an incremental run changes nothing, and a child row with an old
	// write time is not read
	require.NoError(t, db.Create(&models.JiraIssueLabel{
		ConnectionId: incConnectionId, IssueId: issueUntouched, LabelName: "unseen",
		NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
	}).Error)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueLabelsMeta, taskData)
	assert.Equal(t, []string{"1:keep", "1:new", "3:late", "3:stay"}, domainLabels(t, dataflowTester))

	// full sync: every child row of the board is converted again
	dataflowTester.Subtask(tasks.ConvertIssueLabelsMeta, taskData)
	assert.Equal(t, []string{"1:keep", "1:new", "3:late", "3:stay", "3:unseen"}, domainLabels(t, dataflowTester))
}

// TestIssueChildConvertersFullSyncDropsIssuesThatLeftTheBoard checks that a full sync removes the
// domain rows of issues that are no longer on the board, also when no child row is left to convert.
func TestIssueChildConvertersFullSyncDropsIssuesThatLeftTheBoard(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: incConnectionId, BoardId: incBoardId},
	}
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&models.JiraIssue{})
	dataflowTester.FlushTabler(&models.JiraBoardIssue{})
	dataflowTester.FlushTabler(&models.JiraIssueLabel{})
	dataflowTester.FlushTabler(&models.JiraIssueCommit{})
	dataflowTester.FlushTabler(&ticket.IssueLabel{})
	dataflowTester.FlushTabler(&crossdomain.IssueCommit{})

	db := dataflowTester.Db
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	for _, issueId := range []uint64{issueChanged, issueUntouched} {
		require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId, IssueId: issueId}).Error)
		require.NoError(t, db.Create(&models.JiraIssue{
			ConnectionId: incConnectionId, IssueId: issueId, Created: lastWeek, Updated: lastWeek,
			NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
		}).Error)
	}
	addLabels(t, dataflowTester, issueUntouched, "moved")
	batchSave(t, dataflowTester, &models.JiraIssueCommit{
		ConnectionId: incConnectionId, IssueId: issueUntouched, CommitSha: "0123456789abcdef0123456789abcdef01234567",
		NoPKModel: common.NoPKModel{RawDataOrigin: remotelinkRawOrigin()},
	})
	countCommits := func() int64 {
		var n int64
		require.NoError(t, db.Model(&crossdomain.IssueCommit{}).Count(&n).Error)
		return n
	}
	dataflowTester.Subtask(tasks.ConvertIssueLabelsMeta, taskData)
	dataflowTester.Subtask(tasks.ConvertIssueCommitsMeta, taskData)
	require.Equal(t, []string{"3:moved"}, domainLabels(t, dataflowTester))
	require.Equal(t, int64(1), countCommits())

	// The issue moves to another board. A full collection rebuilds the board's issue list; the
	// issue's own rows stay in the tool layer, since another board may still list it.
	require.NoError(t, db.Where("connection_id = ? AND board_id = ? AND issue_id = ?", incConnectionId, incBoardId, issueUntouched).
		Delete(&models.JiraBoardIssue{}).Error)
	dataflowTester.Subtask(tasks.ConvertIssueLabelsMeta, taskData)
	dataflowTester.Subtask(tasks.ConvertIssueCommitsMeta, taskData)
	assert.Empty(t, domainLabels(t, dataflowTester), "a full sync drops the labels this board wrote for an issue it no longer has")
	assert.Zero(t, countCommits(), "also for issue commits, whose rows come from the remote link raw table")
}

// TestIssueCommitConvertersShaPatternChange checks that changing the commit SHA pattern makes the
// next run of both commit converters a full sync. With a new pattern the remote link extractor may
// find no commit for an issue at all, so no tool row shows the change.
func TestIssueCommitConvertersShaPatternChange(t *testing.T) {
	for _, tc := range []struct {
		meta   plugin.SubTaskMeta
		domain schema.Tabler
	}{
		{tasks.ConvertIssueCommitsMeta, &crossdomain.IssueCommit{}},
		{tasks.ConvertIssueRepoCommitsMeta, &crossdomain.IssueRepoCommit{}},
	} {
		t.Run(tc.meta.Name, func(t *testing.T) {
			var jira impl.Jira
			dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
			scopeConfig := &models.JiraScopeConfig{RemotelinkCommitShaPattern: `/commit/(\w{40})`}
			taskData := &tasks.JiraTaskData{
				Options: &tasks.JiraOptions{ConnectionId: incConnectionId, BoardId: incBoardId, ScopeConfig: scopeConfig},
			}
			dataflowTester.FlushTabler(&coremodels.SubtaskState{})
			dataflowTester.FlushTabler(&models.JiraIssue{})
			dataflowTester.FlushTabler(&models.JiraBoardIssue{})
			dataflowTester.FlushTabler(&models.JiraIssueCommit{})
			dataflowTester.FlushTabler(tc.domain)

			db := dataflowTester.Db
			lastWeek := time.Now().Add(-7 * 24 * time.Hour)
			require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId, IssueId: issueUntouched}).Error)
			require.NoError(t, db.Create(&models.JiraIssue{
				ConnectionId: incConnectionId, IssueId: issueUntouched, Created: lastWeek, Updated: lastWeek,
				NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
			}).Error)
			batchSave(t, dataflowTester, &models.JiraIssueCommit{
				ConnectionId: incConnectionId, IssueId: issueUntouched,
				CommitSha: "0123456789abcdef0123456789abcdef01234567",
				CommitUrl: "https://git.example.com/group/project/-/commit/0123456789abcdef0123456789abcdef01234567",
				NoPKModel: common.NoPKModel{RawDataOrigin: remotelinkRawOrigin()},
			})
			count := func() int64 {
				var n int64
				require.NoError(t, db.Model(tc.domain).Count(&n).Error)
				return n
			}
			runSubtaskKeepingState(t, dataflowTester, tc.meta, taskData)
			require.Equal(t, int64(1), count())

			// re-extracting with a new pattern finds no commit in the remote link any more
			require.NoError(t, db.Where("connection_id = ?", incConnectionId).Delete(&models.JiraIssueCommit{}).Error)
			scopeConfig.RemotelinkCommitShaPattern = `/commits?/([0-9a-f]{7})$`
			runSubtaskKeepingState(t, dataflowTester, tc.meta, taskData)
			assert.Equal(t, int64(0), count(), "the stale commit link is removed")
		})
	}
}

// TestIssueRepoCommitConverterConfigChange checks that changing the remote link repo patterns of the
// scope config makes the next run of convertIssueRepoCommits a full sync.
func TestIssueRepoCommitConverterConfigChange(t *testing.T) {
	var jira impl.Jira
	dataflowTester := e2ehelper.NewDataFlowTester(t, "jira", jira)
	scopeConfig := &models.JiraScopeConfig{}
	taskData := &tasks.JiraTaskData{
		Options: &tasks.JiraOptions{ConnectionId: incConnectionId, BoardId: incBoardId, ScopeConfig: scopeConfig},
	}
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&models.JiraIssue{})
	dataflowTester.FlushTabler(&models.JiraBoardIssue{})
	dataflowTester.FlushTabler(&models.JiraIssueCommit{})
	dataflowTester.FlushTabler(&crossdomain.IssueRepoCommit{})

	db := dataflowTester.Db
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	require.NoError(t, db.Create(&models.JiraBoardIssue{ConnectionId: incConnectionId, BoardId: incBoardId, IssueId: issueUntouched}).Error)
	require.NoError(t, db.Create(&models.JiraIssue{
		ConnectionId: incConnectionId, IssueId: issueUntouched, Created: lastWeek, Updated: lastWeek,
		NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
	}).Error)
	const commitUrl = "https://git.example.com/group/project/-/commit/0123456789abcdef0123456789abcdef01234567"
	require.NoError(t, db.Create(&models.JiraIssueCommit{
		ConnectionId: incConnectionId, IssueId: issueUntouched,
		CommitSha: "0123456789abcdef0123456789abcdef01234567", CommitUrl: commitUrl,
		NoPKModel: common.NoPKModel{RawDataOrigin: remotelinkRawOrigin()},
	}).Error)

	repoUrl := func() string {
		var rows []crossdomain.IssueRepoCommit
		require.NoError(t, db.Find(&rows).Error)
		require.Len(t, rows, 1)
		return rows[0].RepoUrl
	}
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueRepoCommitsMeta, taskData)
	assert.Equal(t, "https://git.example.com/group/project/", repoUrl())

	// Nothing changed: an incremental run must not convert the issue again. The marker proves it:
	// a convertor that converts everything on every run (as before this change) overwrites it.
	require.NoError(t, db.Model(&crossdomain.IssueRepoCommit{}).Where("1 = 1").Update("repo_url", "not converted again").Error)
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueRepoCommitsMeta, taskData)
	assert.Equal(t, "not converted again", repoUrl())

	// a new repo pattern applies to every row, so the issue is converted again although it did not change
	scopeConfig.RemotelinkRepoPattern = []models.CommitUrlPattern{
		{Regex: `https://git.example.com/(?P<namespace>\S+)/(?P<repo_name>\S+)/-/commit/(?P<commit_sha>\w{40})`},
	}
	runSubtaskKeepingState(t, dataflowTester, tasks.ConvertIssueRepoCommitsMeta, taskData)
	assert.Equal(t, "https://git.example.com/group/project.git", repoUrl())
}

// runSubtaskKeepingState runs a subtask without the forced full sync of DataFlowTester.Subtask.
func runSubtaskKeepingState(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, subtaskMeta plugin.SubTaskMeta, taskData interface{}) {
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

// batchSave upserts rows the way the extractors do, so their write times are set like in a real run.
func batchSave[T any](t *testing.T, dataflowTester *e2ehelper.DataFlowTester, rows ...*T) {
	t.Helper()
	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)
	saver, err := api.NewBatchSave(basicRes, reflect.TypeOf(rows[0]), len(rows))
	require.NoError(t, err)
	for _, row := range rows {
		require.NoError(t, saver.Add(row))
	}
	require.NoError(t, saver.Close())
}

func addLabels(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, issueId uint64, labels ...string) {
	t.Helper()
	rows := make([]*models.JiraIssueLabel, 0, len(labels))
	for _, label := range labels {
		rows = append(rows, &models.JiraIssueLabel{ConnectionId: incConnectionId, IssueId: issueId, LabelName: label,
			NoPKModel: common.NoPKModel{RawDataOrigin: issueRawOrigin()}})
	}
	batchSave(t, dataflowTester, rows...)
}

func addSprintIssues(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, sprintId uint64, issueIds ...uint64) {
	t.Helper()
	rows := make([]*models.JiraSprintIssue, 0, len(issueIds))
	for _, issueId := range issueIds {
		rows = append(rows, &models.JiraSprintIssue{ConnectionId: incConnectionId, SprintId: sprintId, IssueId: issueId,
			NoPKModel: common.NoPKModel{RawDataOrigin: issueRawOrigin()}})
	}
	batchSave(t, dataflowTester, rows...)
}

// domainLabels returns "<jira issue id>:<label>" for every domain label, sorted.
func domainLabels(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) []string {
	t.Helper()
	var rows []ticket.IssueLabel
	require.NoError(t, dataflowTester.Db.Find(&rows).Error)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, jiraIssueSuffix(r.IssueId)+":"+r.LabelName)
	}
	sort.Strings(out)
	return out
}

// domainSprintIssues returns "<jira sprint id>:<jira issue id>" for every domain sprint issue, sorted by issue.
func domainSprintIssues(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) []string {
	t.Helper()
	var rows []ticket.SprintIssue
	require.NoError(t, dataflowTester.Db.Order("issue_id").Find(&rows).Error)
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, jiraIssueSuffix(r.SprintId)+":"+jiraIssueSuffix(r.IssueId))
	}
	return out
}

// jiraIssueSuffix returns the last segment of a domain id such as "jira:JiraIssue:7:1".
func jiraIssueSuffix(domainId string) string {
	for i := len(domainId) - 1; i >= 0; i-- {
		if domainId[i] == ':' {
			return domainId[i+1:]
		}
	}
	return domainId
}

// issueRawOrigin is the raw data origin the issue extractor gives the board's labels and sprint issues.
func issueRawOrigin() common.RawDataOrigin {
	return common.RawDataOrigin{
		RawDataTable:  "_raw_" + tasks.RAW_ISSUE_TABLE,
		RawDataParams: (&api.SubtaskCommonArgs{Params: tasks.JiraApiParams{ConnectionId: incConnectionId, BoardId: incBoardId}}).GetRawDataParams(),
		RawDataId:     1,
	}
}

// remotelinkRawOrigin is the raw data origin the remote link extractor gives the board's issue commits.
func remotelinkRawOrigin() common.RawDataOrigin {
	return common.RawDataOrigin{
		RawDataTable:  "_raw_" + tasks.RAW_REMOTELINK_TABLE,
		RawDataParams: (&api.SubtaskCommonArgs{Params: tasks.JiraApiParams{ConnectionId: incConnectionId, BoardId: incBoardId}}).GetRawDataParams(),
		RawDataId:     1,
	}
}
