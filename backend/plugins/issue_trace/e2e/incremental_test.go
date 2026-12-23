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
	"fmt"
	"sort"
	"testing"
	"time"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/issue_trace/impl"
	"github.com/apache/devlake/plugins/issue_trace/models"
	"github.com/apache/devlake/plugins/issue_trace/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	incBoard     = "inc:Board:1"
	incOther     = "inc:Board:2"
	incChanged   = "inc:Issue:1" // gets a new status and assignee change between the runs
	incNoLogs    = "inc:Issue:2" // never changed: its only rows come from the issue itself
	incUntouched = "inc:Issue:3" // has changelogs, not converted again between the runs
	incOutside   = "inc:Issue:9" // on a board outside the project
)

// TestHistoryIncremental checks that an incremental run rebuilds the status and assignee history of
// changed issues only, moves the end of the open rows of the other issues to now, leaves closed rows
// alone, and that a full sync rebuilds everything.
func TestHistoryIncremental(t *testing.T) {
	var plugin impl.IssueTrace
	dataflowTester := e2ehelper.NewDataFlowTester(t, "issue_trace", plugin)
	taskData := &tasks.TaskData{
		Options:     tasks.Options{Plugin: "jira", ProjectName: "inc", ScopeIds: []string{incBoard}},
		ScopeIds:    []string{incBoard},
		ProjectName: "inc",
	}
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&ticket.BoardIssue{})
	dataflowTester.FlushTabler(&ticket.Issue{})
	dataflowTester.FlushTabler(&ticket.IssueChangelogs{})
	dataflowTester.FlushTabler(&models.IssueStatusHistory{})
	dataflowTester.FlushTabler(&models.IssueAssigneeHistory{})

	db := dataflowTester.Db
	day := func(d int) time.Time { return time.Date(2026, 11, d, 10, 0, 0, 0, time.UTC) }
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	addIssue := func(board, id, status, assignee string) {
		require.NoError(t, db.Create(&ticket.BoardIssue{BoardId: board, IssueId: id}).Error)
		created, updated := day(1), day(5)
		require.NoError(t, db.Create(&ticket.Issue{
			DomainEntity: domainlayer.DomainEntity{
				Id:        id,
				NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
			},
			Status: status, OriginalStatus: status, AssigneeId: assignee,
			CreatedDate: &created, UpdatedDate: &updated,
		}).Error)
	}
	logId := 0
	addLog := func(issueId, field, from, to string, at time.Time) {
		logId++
		require.NoError(t, db.Create(&ticket.IssueChangelogs{
			DomainEntity: domainlayer.DomainEntity{Id: fmt.Sprintf("inc:Log:%d", logId)},
			IssueId:      issueId, FieldName: field,
			OriginalFromValue: from, OriginalToValue: to, FromValue: from, ToValue: to,
			CreatedDate: at,
		}).Error)
	}
	addIssue(incBoard, incChanged, "B", "y")
	addLog(incChanged, "status", "A", "B", day(2))
	addLog(incChanged, "assignee", "x", "y", day(2))
	addIssue(incBoard, incNoLogs, "Todo", "z")
	addIssue(incBoard, incUntouched, "B", "y")
	addLog(incUntouched, "status", "A", "B", day(3))
	addLog(incUntouched, "assignee", "x", "y", day(3))
	addIssue(incOther, incOutside, "Todo", "w")

	runBoth := func() {
		runKeepingState(t, dataflowTester, tasks.ConvertIssueStatusHistoryMeta, taskData)
		runKeepingState(t, dataflowTester, tasks.ConvertIssueAssigneeHistoryMeta, taskData)
	}

	// first run: full sync
	before1 := time.Now().Truncate(time.Second)
	runBoth()
	status1 := statusRows(t, dataflowTester)
	assert.Equal(t, []string{
		"1:A:2026-11-01", "1:B:2026-11-02", "2:Todo:2026-11-01", "3:A:2026-11-01", "3:B:2026-11-03",
	}, keys(status1))
	assertSameTime(t, day(2), status1["1:A:2026-11-01"].EndDate, "a closed row ends at its changelog")
	assertOpen(t, status1["1:B:2026-11-02"].EndDate, before1)
	assertOpen(t, status1["2:Todo:2026-11-01"].EndDate, before1)
	assignees1 := assigneeRows(t, dataflowTester)
	assert.Equal(t, []string{"1:x:2026-11-01", "1:y:2026-11-02", "2:z:2026-11-01", "3:x:2026-11-01", "3:y:2026-11-03"}, keys(assignees1))

	// the issue converters write incChanged again: it moved to C and was reassigned
	time.Sleep(1100 * time.Millisecond) // MySQL keeps timestamps to the second
	changedAt := time.Now()
	require.NoError(t, db.Model(&ticket.Issue{}).Where("id = ?", incChanged).
		Updates(map[string]any{"updated_at": changedAt, "updated_date": day(6), "status": "C", "assignee_id": "v"}).Error)
	addLog(incChanged, "status", "B", "C", day(6))
	addLog(incChanged, "assignee", "y", "v", day(6))
	// a changelog of an issue that was not converted again must not be read by an incremental run
	addLog(incUntouched, "status", "B", "D", day(4))

	before2 := time.Now().Truncate(time.Second)
	runBoth()
	status2 := statusRows(t, dataflowTester)
	assert.Equal(t, []string{
		"1:A:2026-11-01", "1:B:2026-11-02", "1:C:2026-11-06", "2:Todo:2026-11-01", "3:A:2026-11-01", "3:B:2026-11-03",
	}, keys(status2))
	assertSameTime(t, day(6), status2["1:B:2026-11-02"].EndDate, "the rebuilt issue closes its old status")
	assertOpen(t, status2["1:C:2026-11-06"].EndDate, before2)
	assertOpen(t, status2["2:Todo:2026-11-01"].EndDate, before2)
	assertOpen(t, status2["3:B:2026-11-03"].EndDate, before2)
	assertSameTime(t, day(3), status2["3:A:2026-11-01"].EndDate, "a closed row of an untouched issue stays as it is")
	assert.InDelta(t, minutesSince(day(1), *status2["2:Todo:2026-11-01"].EndDate), status2["2:Todo:2026-11-01"].StatusTimeMinutes, 1)

	assignees2 := assigneeRows(t, dataflowTester)
	assert.Equal(t, []string{
		"1:v:2026-11-06", "1:x:2026-11-01", "1:y:2026-11-02", "2:z:2026-11-01", "3:x:2026-11-01", "3:y:2026-11-03",
	}, keys(assignees2))
	assertSameTime(t, day(6), assignees2["1:y:2026-11-02"].EndDate)
	assertOpen(t, assignees2["1:v:2026-11-06"].EndDate, before2)
	assertOpen(t, assignees2["2:z:2026-11-01"].EndDate, before2)
	assertOpen(t, assignees2["3:y:2026-11-03"].EndDate, before2)
	assertSameTime(t, day(3), assignees2["3:x:2026-11-01"].EndDate)

	// full sync: every issue is rebuilt, including the changelog that was not read incrementally
	dataflowTester.Subtask(tasks.ConvertIssueStatusHistoryMeta, taskData)
	status3 := statusRows(t, dataflowTester)
	assert.Contains(t, keys(status3), "3:D:2026-11-04")
	assertSameTime(t, day(4), status3["3:B:2026-11-03"].EndDate)
}

// TestHistoryIncrementalClockSkewAndBoardJoin covers two issues that are not written again
// between the runs: one whose updated_date is ahead of DevLake's clock (a data source clock ahead,
// or another pipeline writing the issue after this run took its now), whose open rows must still
// move, and one that joins the board, which must get its history.
func TestHistoryIncrementalClockSkewAndBoardJoin(t *testing.T) {
	var plugin impl.IssueTrace
	dataflowTester := e2ehelper.NewDataFlowTester(t, "issue_trace", plugin)
	taskData := &tasks.TaskData{
		Options:     tasks.Options{Plugin: "jira", ProjectName: "inc", ScopeIds: []string{incBoard}},
		ScopeIds:    []string{incBoard},
		ProjectName: "inc",
	}
	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&ticket.BoardIssue{})
	dataflowTester.FlushTabler(&ticket.Issue{})
	dataflowTester.FlushTabler(&ticket.IssueChangelogs{})
	dataflowTester.FlushTabler(&models.IssueStatusHistory{})
	dataflowTester.FlushTabler(&models.IssueAssigneeHistory{})

	db := dataflowTester.Db
	const ahead, joiner = "inc:Issue:4", "inc:Issue:5"
	day := func(d int) time.Time { return time.Date(2026, 11, d, 10, 0, 0, 0, time.UTC) }
	lastWeek := time.Now().Add(-7 * 24 * time.Hour)
	inTwoHours := time.Now().Add(2 * time.Hour)
	for _, id := range []string{ahead, joiner} {
		created, updated := day(1), day(5)
		if id == ahead {
			updated = inTwoHours
		}
		require.NoError(t, db.Create(&ticket.Issue{
			DomainEntity: domainlayer.DomainEntity{
				Id:        id,
				NoPKModel: common.NoPKModel{CreatedAt: lastWeek, UpdatedAt: lastWeek},
			},
			Status: "B", OriginalStatus: "B", AssigneeId: "y",
			CreatedDate: &created, UpdatedDate: &updated,
		}).Error)
		for i, field := range []string{"status", "assignee"} {
			from, to := "A", "B"
			if field == "assignee" {
				from, to = "x", "y"
			}
			require.NoError(t, db.Create(&ticket.IssueChangelogs{
				DomainEntity: domainlayer.DomainEntity{Id: fmt.Sprintf("%s:Log:%d", id, i)},
				IssueId:      id, FieldName: field,
				OriginalFromValue: from, OriginalToValue: to, FromValue: from, ToValue: to,
				CreatedDate: day(3),
			}).Error)
		}
	}
	require.NoError(t, db.Create(&ticket.BoardIssue{BoardId: incBoard, IssueId: ahead}).Error)

	runBoth := func() {
		runKeepingState(t, dataflowTester, tasks.ConvertIssueStatusHistoryMeta, taskData)
		runKeepingState(t, dataflowTester, tasks.ConvertIssueAssigneeHistoryMeta, taskData)
	}
	runBoth()
	assert.Equal(t, []string{"4:A:2026-11-01", "4:B:2026-11-03"}, keys(statusRows(t, dataflowTester)))

	time.Sleep(1100 * time.Millisecond) // MySQL keeps timestamps to the second
	require.NoError(t, db.Create(&ticket.BoardIssue{BoardId: incBoard, IssueId: joiner}).Error)
	before2 := time.Now().Truncate(time.Second)
	runBoth()

	status := statusRows(t, dataflowTester)
	assert.Equal(t, []string{"4:A:2026-11-01", "4:B:2026-11-03", "5:A:2026-11-01", "5:B:2026-11-03"}, keys(status))
	assertOpen(t, status["4:B:2026-11-03"].EndDate, before2)
	assert.InDelta(t, minutesSince(day(3), *status["4:B:2026-11-03"].EndDate), status["4:B:2026-11-03"].StatusTimeMinutes, 1)
	assertSameTime(t, day(3), status["4:A:2026-11-01"].EndDate, "a closed row stays closed")
	assertOpen(t, status["5:B:2026-11-03"].EndDate, before2)
	assignees := assigneeRows(t, dataflowTester)
	assert.Equal(t, []string{"4:x:2026-11-01", "4:y:2026-11-03", "5:x:2026-11-01", "5:y:2026-11-03"}, keys(assignees))
	assertOpen(t, assignees["4:y:2026-11-03"].EndDate, before2)
	assertSameTime(t, day(3), assignees["4:x:2026-11-01"].EndDate)
}

func runKeepingState(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, subtaskMeta plugin.SubTaskMeta, taskData interface{}) {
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

func assertOpen(t *testing.T, endDate *time.Time, notBefore time.Time) {
	t.Helper()
	require.NotNil(t, endDate)
	assert.False(t, endDate.Before(notBefore), "an open row must end at the latest run (%v < %v)", endDate, notBefore)
}

func minutesSince(start, end time.Time) float64 {
	return float64(int64(end.Sub(start).Seconds()) / 60)
}

// statusRows maps "<issue no>:<status>:<start day>" to the row.
func statusRows(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) map[string]models.IssueStatusHistory {
	t.Helper()
	var rows []models.IssueStatusHistory
	require.NoError(t, dataflowTester.Db.Where("issue_id LIKE ?", "inc:%").Find(&rows).Error)
	out := map[string]models.IssueStatusHistory{}
	for _, r := range rows {
		out[fmt.Sprintf("%s:%s:%s", r.IssueId[len("inc:Issue:"):], r.OriginalStatus, r.StartDate.UTC().Format(time.DateOnly))] = r
	}
	return out
}

// assigneeRows maps "<issue no>:<assignee>:<start day>" to the row.
func assigneeRows(t *testing.T, dataflowTester *e2ehelper.DataFlowTester) map[string]models.IssueAssigneeHistory {
	t.Helper()
	var rows []models.IssueAssigneeHistory
	require.NoError(t, dataflowTester.Db.Where("issue_id LIKE ?", "inc:%").Find(&rows).Error)
	out := map[string]models.IssueAssigneeHistory{}
	for _, r := range rows {
		out[fmt.Sprintf("%s:%s:%s", r.IssueId[len("inc:Issue:"):], r.Assignee, r.StartDate.UTC().Format(time.DateOnly))] = r
	}
	return out
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func assertSameTime(t *testing.T, expected time.Time, actual *time.Time, msgAndArgs ...any) {
	t.Helper()
	require.NotNil(t, actual)
	assert.WithinDuration(t, expected, *actual, 0, msgAndArgs...)
}
