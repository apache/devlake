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
	"encoding/json"
	"reflect"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
)

func init() {
	RegisterSubtaskMeta(&CollectApiMrCommitsMeta)
}

const RAW_MERGE_REQUEST_COMMITS_TABLE = "gitlab_api_merge_request_commits"

var CollectApiMrCommitsMeta = plugin.SubTaskMeta{
	Name:             "Collect MR Commits",
	EntryPoint:       CollectApiMergeRequestsCommits,
	EnabledByDefault: true,
	Description:      "Collect merge requests commits data from gitlab api, supports timeFilter but not diffSync.",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
	Dependencies:     []*plugin.SubTaskMeta{&ExtractApiMrNotesMeta},
}

// CollectApiMergeRequestsCommits collects the commits of each merge request.
//
// In incremental mode it only asks for the commits of MRs that can have changed
// since the last successful run: MRs updated since then, and MRs that are still
// open. Open MRs are always collected because GitLab does not reliably bump an
// MR's updated_at when commits are pushed to its source branch (force-pushes in
// particular), while the commits of merged or closed MRs no longer change.
// After a successful incremental run the raw rows of earlier runs are removed
// for every MR collected again, so the raw table keeps exactly one copy of the
// current commit list of each MR.
func CollectApiMergeRequestsCommits(taskCtx plugin.SubTaskContext) errors.Error {
	if skipIfFeatureDisabled(taskCtx, FeatureMergeRequests) {
		return nil
	}
	rawDataSubTaskArgs, data := CreateRawDataSubTaskArgs(taskCtx, RAW_MERGE_REQUEST_COMMITS_TABLE)
	collectorWithState, err := helper.NewStatefulApiCollector(*rawDataSubTaskArgs)
	if err != nil {
		return err
	}

	iterator, err := getMrCommitsIterator(taskCtx, collectorWithState)
	if err != nil {
		return err
	}

	// raw rows with an id above this one are written by this run
	lastRawId, err := maxRawId(taskCtx.GetDal(), rawDataSubTaskArgs)
	if err != nil {
		return err
	}

	err = collectorWithState.InitCollector(helper.ApiCollectorArgs{
		ApiClient:      data.ApiClient,
		PageSize:       100,
		Input:          iterator,
		UrlTemplate:    "projects/{{ .Params.ProjectId }}/merge_requests/{{ .Input.Iid }}/commits",
		Query:          GetQuery,
		GetTotalPages:  GetTotalPagesFromResponse,
		ResponseParser: GetRawMessageFromResponse,
		AfterResponse:  ignoreHTTPStatus404,
	})
	if err != nil {
		return err
	}

	err = collectorWithState.Execute()
	if err != nil {
		return err
	}
	if !collectorWithState.IsIncremental() {
		// a full collection deleted all earlier raw rows before it started
		return nil
	}
	return deleteSupersededMrRawRows(taskCtx.GetDal(), rawDataSubTaskArgs, lastRawId)
}

func getMrCommitsIterator(taskCtx plugin.SubTaskContext, collector *helper.StatefulApiCollector) (*helper.DalCursorIterator, errors.Error) {
	db := taskCtx.GetDal()
	data := taskCtx.GetData().(*GitlabTaskData)
	clauses := []dal.Clause{
		dal.Select("gmr.gitlab_id, gmr.iid"),
		dal.From("_tool_gitlab_merge_requests gmr"),
		dal.Where(
			`gmr.project_id = ? AND gmr.connection_id = ?`,
			data.Options.ProjectId, data.Options.ConnectionId,
		),
	}
	if collector.IsIncremental() && collector.GetSince() != nil {
		clauses = append(clauses, dal.Where(
			`(gmr.gitlab_updated_at > ? OR gmr.state IN ('opened', 'locked'))`,
			*collector.GetSince(),
		))
	}
	cursor, err := db.Cursor(clauses...)
	if err != nil {
		return nil, err
	}
	return helper.NewDalCursorIterator(db, cursor, reflect.TypeOf(GitlabInput{}))
}

func maxRawId(db dal.Dal, args *helper.RawDataSubTaskArgs) (uint64, errors.Error) {
	table := "_raw_" + args.Table
	if !db.HasTable(table) {
		return 0, nil
	}
	var ids []uint64
	err := db.Pluck("COALESCE(MAX(id), 0)", &ids, dal.From(table))
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}

// forEachRawMrInput calls fn with the id of each raw row matching clauses and the
// gitlab id of the MR the row was collected for
func forEachRawMrInput(db dal.Dal, fn func(rawId uint64, mrId int), clauses ...dal.Clause) errors.Error {
	cursor, err := db.Cursor(append([]dal.Clause{dal.Select("id, input")}, clauses...)...)
	if err != nil {
		return err
	}
	defer cursor.Close()
	for cursor.Next() {
		row := &helper.RawData{}
		if err = db.Fetch(cursor, row); err != nil {
			return err
		}
		input := &GitlabInput{}
		if err = errors.Convert(json.Unmarshal(row.Input, input)); err != nil {
			return err
		}
		fn(row.ID, input.GitlabId)
	}
	return nil
}

// deleteSupersededMrRawRows deletes the raw rows written before lastRawId for every MR
// that got new raw rows after it, so that commits removed by a force-push are gone
// from the raw layer and a later full extraction does not bring them back.
func deleteSupersededMrRawRows(db dal.Dal, args *helper.RawDataSubTaskArgs, lastRawId uint64) errors.Error {
	table := "_raw_" + args.Table
	params := plugin.MarshalScopeParams(args.Params)
	collected := map[int]bool{}
	err := forEachRawMrInput(db, func(_ uint64, mrId int) { collected[mrId] = true },
		dal.From(table), dal.Where("params = ? AND id > ?", params, lastRawId))
	if err != nil || len(collected) == 0 {
		return err
	}
	var stale []uint64
	err = forEachRawMrInput(db, func(rawId uint64, mrId int) {
		if collected[mrId] {
			stale = append(stale, rawId)
		}
	}, dal.From(table), dal.Where("params = ? AND id <= ?", params, lastRawId))
	if err != nil {
		return err
	}
	for start := 0; start < len(stale); start += deleteBatchSize {
		end := min(start+deleteBatchSize, len(stale))
		err = db.Delete(&helper.RawData{}, dal.From(table), dal.Where("id IN ?", stale[start:end]))
		if err != nil {
			return err
		}
	}
	return nil
}

const deleteBatchSize = 1000
