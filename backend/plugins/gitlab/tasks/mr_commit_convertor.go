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
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/gitlab/models"
)

func init() {
	RegisterSubtaskMeta(&ConvertApiMrCommitsMeta)
}

var ConvertApiMrCommitsMeta = plugin.SubTaskMeta{
	Name:             "Convert MR Commits",
	EntryPoint:       ConvertApiMergeRequestsCommits,
	EnabledByDefault: true,
	Description:      "Add domain layer PullRequestCommit according to GitlabMrCommit",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
	// ExtractApiMrCommitsMeta must run first: it populates _tool_gitlab_mr_commits, which
	// this subtask reads from. Without this dependency, conversion can race ahead of
	// extraction and silently convert zero or partial commits.
	Dependencies: []*plugin.SubTaskMeta{&ConvertApiMergeRequestsMeta, &ExtractApiMrCommitsMeta},
}

func ConvertApiMergeRequestsCommits(subtaskCtx plugin.SubTaskContext) errors.Error {
	subtaskCommonArgs, data := CreateSubtaskCommonArgs(subtaskCtx, RAW_MERGE_REQUEST_COMMITS_TABLE)
	db := subtaskCtx.GetDal()

	domainIdGenerator := didgen.NewDomainIdGenerator(&models.GitlabMergeRequest{})

	converter, err := api.NewStatefulDataConverter(&api.StatefulDataConverterArgs[models.GitlabMrCommit]{
		SubtaskCommonArgs: subtaskCommonArgs,
		Input: func(stateManager *api.SubtaskStateManager) (dal.Rows, errors.Error) {
			clauses := []dal.Clause{
				dal.Select("c.*"),
				dal.From("_tool_gitlab_mr_commits c"),
				dal.Join(`LEFT JOIN _tool_gitlab_merge_requests mr ON mr.gitlab_id = c.merge_request_id AND c.connection_id = mr.connection_id`),
				dal.Where(`mr.project_id = ?  and mr.connection_id = ?`, data.Options.ProjectId, data.Options.ConnectionId),
			}
			if stateManager.IsIncremental() {
				since := stateManager.GetSince()
				if since != nil {
					clauses = append(clauses, dal.Where("c.updated_at >= ? ", since))
					// the extractor rewrote the complete commit list of these MRs, so replace
					// their converted commits as well: commits removed by a force-push must go
					err := deletePrCommitsOfReextractedMrs(db, domainIdGenerator, data, *since)
					if err != nil {
						return nil, err
					}
				}
			}
			return db.Cursor(clauses...)
		},
		Convert: func(mrCommit *models.GitlabMrCommit) ([]interface{}, errors.Error) {
			domainPrcommit := &code.PullRequestCommit{
				CommitSha:          mrCommit.CommitSha,
				PullRequestId:      domainIdGenerator.Generate(data.Options.ConnectionId, mrCommit.MergeRequestId),
				CommitAuthorName:   mrCommit.CommitAuthorName,
				CommitAuthorEmail:  mrCommit.CommitAuthorEmail,
				CommitAuthoredDate: *mrCommit.CommitAuthoredDate,
			}
			return []interface{}{
				domainPrcommit,
			}, nil
		},
	})
	if err != nil {
		return err
	}

	return converter.Execute()
}

func deletePrCommitsOfReextractedMrs(db dal.Dal, idGen *didgen.DomainIdGenerator, data *GitlabTaskData, since time.Time) errors.Error {
	var mrIds []int
	err := db.Pluck("DISTINCT c.merge_request_id", &mrIds,
		dal.From("_tool_gitlab_mr_commits c"),
		dal.Join(`LEFT JOIN _tool_gitlab_merge_requests mr ON mr.gitlab_id = c.merge_request_id AND c.connection_id = mr.connection_id`),
		dal.Where(`mr.project_id = ? AND mr.connection_id = ? AND c.updated_at >= ?`, data.Options.ProjectId, data.Options.ConnectionId, since),
	)
	if err != nil {
		return err
	}
	prIds := make([]string, 0, len(mrIds))
	for _, mrId := range mrIds {
		prIds = append(prIds, idGen.Generate(data.Options.ConnectionId, mrId))
	}
	for start := 0; start < len(prIds); start += deleteBatchSize {
		end := min(start+deleteBatchSize, len(prIds))
		err = db.Delete(&code.PullRequestCommit{}, dal.Where("pull_request_id IN ?", prIds[start:end]))
		if err != nil {
			return err
		}
	}
	return nil
}
