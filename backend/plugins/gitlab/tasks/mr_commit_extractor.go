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

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/gitlab/models"
)

func init() {
	RegisterSubtaskMeta(&ExtractApiMrCommitsMeta)
}

var ExtractApiMrCommitsMeta = plugin.SubTaskMeta{
	Name:             "Extract MR Commits",
	EntryPoint:       ExtractApiMergeRequestsCommits,
	EnabledByDefault: true,
	Description:      "Extract raw merge requests commit data into tool layer table GitlabMrCommit and GitlabCommit",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
	Dependencies:     []*plugin.SubTaskMeta{&CollectApiMrCommitsMeta},
}

type GitlabApiCommit struct {
	GitlabId       string `json:"id"`
	Title          string
	Message        string
	ProjectId      int
	ShortId        string             `json:"short_id"`
	AuthorName     string             `json:"author_name"`
	AuthorEmail    string             `json:"author_email"`
	AuthoredDate   common.Iso8601Time `json:"authored_date"`
	CommitterName  string             `json:"committer_name"`
	CommitterEmail string             `json:"committer_email"`
	CommittedDate  common.Iso8601Time `json:"committed_date"`
	WebUrl         string             `json:"web_url"`
	Stats          struct {
		Additions int
		Deletions int
		Total     int
	}
}

func ExtractApiMergeRequestsCommits(subtaskCtx plugin.SubTaskContext) errors.Error {
	subtaskCommonArgs, data := CreateSubtaskCommonArgs(subtaskCtx, RAW_MERGE_REQUEST_COMMITS_TABLE)

	extractor, err := api.NewStatefulApiExtractor(&api.StatefulApiExtractorArgs[GitlabApiCommit]{
		SubtaskCommonArgs: subtaskCommonArgs,
		Extract: func(gitlabApiCommit *GitlabApiCommit, row *api.RawData) ([]interface{}, errors.Error) {
			// create gitlab commit
			gitlabCommit, err := ConvertCommit(gitlabApiCommit)
			if err != nil {
				return nil, err
			}
			// get input info
			input := &GitlabInput{}
			err = errors.Convert(json.Unmarshal(row.Input, input))
			if err != nil {
				return nil, err
			}

			gitlabMrCommit := &models.GitlabMrCommit{
				CommitSha:          gitlabApiCommit.GitlabId,
				MergeRequestId:     input.GitlabId,
				ConnectionId:       data.Options.ConnectionId,
				CommitAuthorEmail:  gitlabApiCommit.AuthorEmail,
				CommitAuthorName:   gitlabApiCommit.AuthorName,
				CommitAuthoredDate: common.Iso8601TimeToTime(&gitlabApiCommit.AuthoredDate),
			}
			gitlabProjectCommit := &models.GitlabProjectCommit{
				ConnectionId:    data.Options.ConnectionId,
				GitlabProjectId: data.Options.ProjectId,
				CommitSha:       gitlabCommit.Sha,
			}

			// need to extract 2 kinds of entities here
			results := make([]interface{}, 0, 3)

			results = append(results, gitlabCommit, gitlabProjectCommit, gitlabMrCommit)
			return results, nil
		},
	})

	if err != nil {
		return err
	}

	if extractor.IsIncremental() {
		// MRs collected again come with their complete current commit list, so drop what
		// was extracted for them before: commits removed by a force-push must not linger.
		err = deleteMrCommitsOfRecollectedMrs(subtaskCtx, extractor.SubtaskStateManager, subtaskCommonArgs, data)
		if err != nil {
			return err
		}
	}

	if err := extractor.Execute(); err != nil {
		return err
	}

	return updateMrCommitUpdatedAt(subtaskCtx)
}

// deleteMrCommitsOfRecollectedMrs deletes the extracted commits of every MR that has raw
// rows in the range the incremental extraction is about to process.
func deleteMrCommitsOfRecollectedMrs(
	subtaskCtx plugin.SubTaskContext,
	stateManager *api.SubtaskStateManager,
	args *api.SubtaskCommonArgs,
	data *GitlabTaskData,
) errors.Error {
	db := subtaskCtx.GetDal()
	table := args.GetRawDataTable()
	if !db.HasTable(table) {
		return nil
	}
	clauses := []dal.Clause{dal.From(table), dal.Where("params = ?", args.GetRawDataParams())}
	if since := stateManager.GetSince(); since != nil {
		clauses = append(clauses, dal.Where("created_at >= ?", since))
	}
	clauses = append(clauses, dal.Where("created_at < ?", stateManager.GetUntil()))
	mrSet := map[int]bool{}
	err := forEachRawMrInput(db, func(_ uint64, mrId int) { mrSet[mrId] = true }, clauses...)
	if err != nil {
		return err
	}
	mrIds := make([]int, 0, len(mrSet))
	for mrId := range mrSet {
		mrIds = append(mrIds, mrId)
	}
	for start := 0; start < len(mrIds); start += deleteBatchSize {
		end := min(start+deleteBatchSize, len(mrIds))
		err = db.Delete(&models.GitlabMrCommit{}, dal.Where(
			"connection_id = ? AND merge_request_id IN ?", data.Options.ConnectionId, mrIds[start:end],
		))
		if err != nil {
			return err
		}
	}
	return nil
}

// updateMrCommitUpdatedAt refreshes `_tool_gitlab_merge_requests.commit_updated_at` with the
// latest authored date of the MR's commits. GitLab does not always bump the MR's own
// `updated_at` when commits are pushed (e.g. force-pushes), so subtasks collecting
// MR sub-entities incrementally would otherwise skip those MRs.
func updateMrCommitUpdatedAt(subtaskCtx plugin.SubTaskContext) errors.Error {
	data := subtaskCtx.GetData().(*GitlabTaskData)
	return subtaskCtx.GetDal().Exec(`
		UPDATE _tool_gitlab_merge_requests AS gmr
		SET commit_updated_at = (
			SELECT MAX(gmc.commit_authored_date)
			FROM _tool_gitlab_mr_commits gmc
			WHERE gmc.connection_id = gmr.connection_id
			  AND gmc.merge_request_id = gmr.gitlab_id
		)
		WHERE gmr.connection_id = ?
		  AND gmr.project_id = ?
		  AND EXISTS (
			SELECT 1
			FROM _tool_gitlab_mr_commits gmc
			WHERE gmc.connection_id = gmr.connection_id
			  AND gmc.merge_request_id = gmr.gitlab_id
		  )`,
		data.Options.ConnectionId, data.Options.ProjectId,
	)
}

// Convert the API response to our DB model instance
func ConvertCommit(commit *GitlabApiCommit) (*models.GitlabCommit, errors.Error) {
	gitlabCommit := &models.GitlabCommit{
		Sha:            commit.GitlabId,
		Title:          commit.Title,
		Message:        commit.Message,
		ShortId:        commit.ShortId,
		AuthorName:     commit.AuthorName,
		AuthorEmail:    commit.AuthorEmail,
		AuthoredDate:   commit.AuthoredDate.ToTime(),
		CommitterName:  commit.CommitterName,
		CommitterEmail: commit.CommitterEmail,
		CommittedDate:  commit.CommittedDate.ToTime(),
		WebUrl:         commit.WebUrl,
		Additions:      commit.Stats.Additions,
		Deletions:      commit.Stats.Deletions,
		Total:          commit.Stats.Total,
	}
	return gitlabCommit, nil
}
