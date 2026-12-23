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
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/jira/models"
)

// issueChildDeleteChunkSize bounds the number of ids in one DELETE ... IN (...) statement.
const issueChildDeleteChunkSize = 500

// issueChildConverterArgs describes a converter that turns tool-layer rows hanging off a Jira issue
// (labels, worklogs, comments, sprint memberships, ...) into domain-layer rows.
type issueChildConverterArgs[T any] struct {
	SubtaskCtx plugin.SubTaskContext
	Data       *JiraTaskData
	// RawTable is recorded on the domain rows; a full sync deletes the board's rows by it.
	RawTable string
	// ToolTable holds the child rows. It must have connection_id and issue_id columns.
	ToolTable string
	// DomainModel and DomainIssueColumn name the domain rows that belong to an issue. The domain
	// rows of every converted issue are deleted before the issue is converted again, so children removed
	// in Jira disappear from the domain layer too.
	DomainModel       any
	DomainIssueColumn string
	// SubtaskConfig forces a full sync when it changes, see api.SubtaskCommonArgs.
	SubtaskConfig any
	Convert       func(row *T) ([]any, errors.Error)
}

// convertIssueChildren runs a StatefulDataConverter over the child rows of the board's issues.
//
// The unit of change is the issue. In incremental mode an issue is converted again when its tool
// row or one of its child rows in ToolTable was written since the last successful run: the issue
// extractor rewrites the issue row together with its labels, relationships, sprints, ..., while
// worklogs, comments and remote links are written by their own extractors, possibly in a later
// run. Looking at both keeps the converter correct whichever subtasks a run includes. Then all
// child rows of a changed issue are converted, not only the new ones. In full-sync mode every
// child row of the board is converted. In both modes the old domain rows of those issues are
// deleted first, so children removed in Jira disappear from the domain layer too.
func convertIssueChildren[T any](args issueChildConverterArgs[T]) errors.Error {
	db := args.SubtaskCtx.GetDal()
	connectionId := args.Data.Options.ConnectionId
	boardId := args.Data.Options.BoardId

	commonArgs := &api.SubtaskCommonArgs{
		SubTaskContext: args.SubtaskCtx,
		Table:          args.RawTable,
		Params: JiraApiParams{
			ConnectionId: connectionId,
			BoardId:      boardId,
		},
		SubtaskConfig: args.SubtaskConfig,
	}
	converter, err := api.NewStatefulDataConverter(&api.StatefulDataConverterArgs[T]{
		SubtaskCommonArgs: commonArgs,
		Input: func(stateManager *api.SubtaskStateManager) (dal.Rows, errors.Error) {
			var since *time.Time
			if stateManager.IsIncremental() {
				since = stateManager.GetSince()
			} else {
				// A full sync also drops every domain row this board wrote before, including those of
				// issues that have left the board since. The batch saver does the same, but only once
				// the first row is saved, so a board without any child row left would keep them. The
				// domain rows carry the raw origin of their tool row, which for issue commits is the
				// remote link or development panel table, so any Jira raw table of the board matches.
				err := db.Delete(args.DomainModel, dal.Where("_raw_data_table LIKE ? AND _raw_data_params = ?",
					"_raw_jira_%", commonArgs.GetRawDataParams()))
				if err != nil {
					return nil, err
				}
			}
			// Replace, not merge: drop the domain rows of every issue about to be converted. The
			// raw-origin based delete of a full sync alone misses rows whose tool row came from
			// another raw table (remote links, development panels) or that another board wrote.
			err := deleteDomainRowsOfBoardIssues(db, connectionId, boardId, args.ToolTable, since, args.DomainModel, args.DomainIssueColumn)
			if err != nil {
				return nil, err
			}
			clauses := []dal.Clause{
				dal.Select("child.*"),
				dal.From(args.ToolTable + " child"),
				dal.Join(`INNER JOIN _tool_jira_board_issues jbi
					ON jbi.connection_id = child.connection_id AND jbi.issue_id = child.issue_id`),
				dal.Where("jbi.connection_id = ? AND jbi.board_id = ?", connectionId, boardId),
			}
			if since != nil {
				clauses = append(clauses, issueChangedSince(connectionId, args.ToolTable, *since))
			}
			return db.Cursor(clauses...)
		},
		Convert: args.Convert,
	})
	if err != nil {
		return err
	}
	return converter.Execute()
}

// issueChangedSince matches the rows of _tool_jira_board_issues jbi whose issue row, or one of
// whose child rows in toolTable, was written at or after since. The subqueries are uncorrelated,
// so the database evaluates each of them once instead of once per board issue.
func issueChangedSince(connectionId uint64, toolTable string, since time.Time) dal.Clause {
	return dal.Where(`(jbi.issue_id IN (SELECT issue_id FROM _tool_jira_issues WHERE connection_id = ? AND updated_at >= ?)
		OR jbi.issue_id IN (SELECT issue_id FROM `+toolTable+` WHERE connection_id = ? AND updated_at >= ?))`,
		connectionId, since, connectionId, since)
}

// boardIssueIds returns the ids of the board's issues, or with since only those changed at or
// after since (see issueChangedSince).
func boardIssueIds(db dal.Dal, connectionId, boardId uint64, toolTable string, since *time.Time) ([]uint64, errors.Error) {
	clauses := []dal.Clause{
		dal.From("_tool_jira_board_issues jbi"),
		dal.Where("jbi.connection_id = ? AND jbi.board_id = ?", connectionId, boardId),
	}
	if since != nil {
		clauses = append(clauses, issueChangedSince(connectionId, toolTable, *since))
	}
	var issueIds []uint64
	err := db.Pluck("jbi.issue_id", &issueIds, clauses...)
	return issueIds, err
}

// deleteDomainRowsOfBoardIssues deletes the domain rows of model that belong to the board's issues
// (with since: to those changed at or after since). issueColumn holds the domain issue id in model.
func deleteDomainRowsOfBoardIssues(db dal.Dal, connectionId, boardId uint64, toolTable string, since *time.Time, model any, issueColumn string) errors.Error {
	issueIds, err := boardIssueIds(db, connectionId, boardId, toolTable, since)
	if err != nil {
		return err
	}
	issueIdGen := didgen.NewDomainIdGenerator(&models.JiraIssue{})
	domainIds := make([]string, 0, issueChildDeleteChunkSize)
	for start := 0; start < len(issueIds); start += issueChildDeleteChunkSize {
		end := min(start+issueChildDeleteChunkSize, len(issueIds))
		domainIds = domainIds[:0]
		for _, issueId := range issueIds[start:end] {
			domainIds = append(domainIds, issueIdGen.Generate(connectionId, issueId))
		}
		err = db.Delete(model, dal.Where(issueColumn+" IN ?", domainIds))
		if err != nil {
			return err
		}
	}
	return nil
}
