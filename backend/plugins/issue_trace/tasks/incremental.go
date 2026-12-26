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

package tasks

import (
	"slices"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/issue_trace/utils"
)

// historyDeleteChunkSize bounds the number of ids in one DELETE ... IN (...) statement.
const historyDeleteChunkSize = 500

// historyRun decides which issues a history converter has to rebuild.
//
// The history of an issue only changes when the issue or its changelogs change, and the issue
// converters rewrite the domain `issues` row (bumping updated_at) whenever that happens. So an
// incremental run rebuilds the history of the scope's issues whose row was written since the
// previous successful run, plus the issues that joined one of the scope's boards since then (see
// changedIssues). A full sync rebuilds every issue of the scope. Either way, the old history rows
// of the rebuilt issues are deleted first, so rows of corrected or removed changelogs do not
// linger.
//
// The open rows of all other issues (current status, current assignees) end at the previous run's
// "now"; refreshOpenRows moves their end to this run's now. That is one upsert per open row of
// the scope per run, not per change: status_time_minutes of an open row depends on its end.
type historyRun struct {
	stateManager *helper.SubtaskStateManager
	// since is nil in full-sync mode
	since *time.Time
	// now ends every open history row written by this run
	now      time.Time
	scopeIds []string
}

func beginHistoryRun(taskCtx plugin.SubTaskContext, data *TaskData, model any) (*historyRun, errors.Error) {
	scopeIds := slices.Clone(data.ScopeIds)
	slices.Sort(scopeIds)
	stateManager, err := helper.NewSubtaskStateManager(&helper.SubtaskCommonArgs{
		SubTaskContext: taskCtx,
		Table:          "issues",
		Params: map[string]string{
			"plugin":      data.Options.Plugin,
			"projectName": data.ProjectName,
		},
		// the boards of a project can change: rebuild everything when they do
		SubtaskConfig: map[string]any{"scopeIds": scopeIds},
	})
	if err != nil {
		return nil, err
	}
	run := &historyRun{
		stateManager: stateManager,
		// not before the state's end, which the next run gets as since, see openRows
		now:      time.Now(),
		scopeIds: data.ScopeIds,
	}
	if stateManager.IsIncremental() {
		run.since = stateManager.GetSince()
	}

	db := taskCtx.GetDal()
	issueIds, err := run.changedIssueIds(db)
	if err != nil {
		return nil, err
	}
	for start := 0; start < len(issueIds); start += historyDeleteChunkSize {
		end := min(start+historyDeleteChunkSize, len(issueIds))
		err = db.Delete(model, dal.Where("issue_id IN ?", issueIds[start:end]))
		if err != nil {
			return nil, err
		}
	}
	return run, nil
}

// changedIssues limits a query that joins `issues` and `board_issues` to the issues whose history
// is rebuilt: the ones written since the previous run, and the ones that joined a board since then
// without being written again, which would otherwise never get a history row.
func (r *historyRun) changedIssues() []dal.Clause {
	if r.since == nil {
		return nil
	}
	return []dal.Clause{dal.Where("(issues.updated_at >= ? OR board_issues.created_at >= ?)", r.since, r.since)}
}

func (r *historyRun) changedIssueIds(db dal.Dal) ([]string, errors.Error) {
	clauses := append([]dal.Clause{
		dal.Select("DISTINCT issues.id"),
		dal.From("issues"),
		dal.Join("INNER JOIN board_issues ON board_issues.issue_id = issues.id"),
		dal.Where("board_issues.board_id IN ?", r.scopeIds),
	}, r.changedIssues()...)
	var issueIds []string
	err := db.Pluck("issues.id", &issueIds, clauses...)
	return issueIds, err
}

// openRows selects the history rows in table that a previous run left open for the issues of the
// scope that are not rebuilt. The previous run ended its open rows at its "now", which is not
// before the end of its state, and that end is this run's since. A closed row of an issue that is
// not rebuilt ends at a changelog that is older than since: an issue with a newer changelog was
// written again and is rebuilt. So the open rows are the rows ending at or after since. This
// needs no agreement between the data source's clock (updated_date) and DevLake's.
//
// end_date is kept to the second on MySQL (timestamp), rounded, so the bound is one second lower.
func (r *historyRun) openRows(table string) []dal.Clause {
	return []dal.Clause{
		dal.Select("h.*"),
		dal.From(table + " h"),
		dal.Join("INNER JOIN issues ON issues.id = h.issue_id"),
		dal.Join("INNER JOIN board_issues ON board_issues.issue_id = h.issue_id"),
		dal.Where("board_issues.board_id IN ? AND issues.updated_at < ? AND board_issues.created_at < ? AND h.end_date >= ?",
			r.scopeIds, r.since, r.since, r.since.Add(-time.Second)),
	}
}

// refreshOpenRows moves the end of the open rows (see openRows) to this run's now. T is the history
// model stored in table; refresh updates a row read from it before it is saved again.
func refreshOpenRows[T any](taskCtx plugin.SubTaskContext, r *historyRun, table string, batch *helper.BatchSave, refresh func(row *T)) errors.Error {
	db := taskCtx.GetDal()
	cursor, err := db.Cursor(r.openRows(table)...)
	if err != nil {
		return err
	}
	defer cursor.Close()
	for cursor.Next() {
		if ctxErr := utils.CheckCancel(taskCtx); ctxErr != nil {
			return ctxErr
		}
		row := new(T)
		if err = db.Fetch(cursor, row); err != nil {
			return err
		}
		refresh(row)
		if err = batch.Add(row); err != nil {
			return err
		}
	}
	return nil
}

// finish saves the state after all rows were written.
func (r *historyRun) finish() errors.Error {
	return r.stateManager.Close()
}
