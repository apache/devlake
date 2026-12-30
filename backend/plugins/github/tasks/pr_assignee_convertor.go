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
	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/github/models"
)

func init() {
	RegisterSubtaskMeta(&ConvertPullRequestAssigneesMeta)
}

var ConvertPullRequestAssigneesMeta = plugin.SubTaskMeta{
	Name:             "Convert PR Assignees",
	EntryPoint:       ConvertPullRequestAssignees,
	EnabledByDefault: true,
	Description:      "Convert tool layer table _tool_github_pull_request_assignees into domain layer table pull_request_assignees",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
	DependencyTables: []string{
		models.GithubPrAssignee{}.TableName(),  // cursor
		models.GithubPullRequest{}.TableName(), // id generator
		RAW_PULL_REQUEST_TABLE},
	ProductTables: []string{code.PullRequestAssignee{}.TableName()},
}

func ConvertPullRequestAssignees(taskCtx plugin.SubTaskContext) errors.Error {
	db := taskCtx.GetDal()
	data := taskCtx.GetData().(*GithubTaskData)
	repoId := data.Options.GithubId

	prIdGen := didgen.NewDomainIdGenerator(&models.GithubPullRequest{})
	accountIdGen := didgen.NewDomainIdGenerator(&models.GithubAccount{})

	converter, err := api.NewStatefulDataConverter(&api.StatefulDataConverterArgs[models.GithubPrAssignee]{
		SubtaskCommonArgs: &api.SubtaskCommonArgs{
			SubTaskContext: taskCtx,
			Table:          RAW_PULL_REQUEST_TABLE,
			Params: GithubApiParams{
				ConnectionId: data.Options.ConnectionId,
				Name:         data.Options.Name,
			},
		},
		Input: func(stateManager *api.SubtaskStateManager) (dal.Rows, errors.Error) {
			clauses := []dal.Clause{
				dal.From(&models.GithubPrAssignee{}),
				dal.Where("repo_id = ? AND connection_id = ?", repoId, data.Options.ConnectionId),
			}
			if stateManager.IsIncremental() {
				since := stateManager.GetSince()
				if since != nil {
					// the extractors write the assignees of a pull request again whenever it is collected
					clauses = append(clauses, dal.Where("updated_at >= ?", since))
				}
			}
			return db.Cursor(clauses...)
		},
		Convert: func(prAssignee *models.GithubPrAssignee) ([]interface{}, errors.Error) {
			domainPrAssignee := &code.PullRequestAssignee{
				PullRequestId: prIdGen.Generate(data.Options.ConnectionId, prAssignee.PullRequestId),
				AssigneeId:    accountIdGen.Generate(data.Options.ConnectionId, prAssignee.AccountId),
				UserName:      prAssignee.Username,
			}
			return []interface{}{domainPrAssignee}, nil
		},
	})
	if err != nil {
		return err
	}
	if err := deleteOutdatedPrAssignees(db, data, prIdGen, converter); err != nil {
		return err
	}

	return converter.Execute()
}

// deleteOutdatedPrAssignees removes the domain assignees that are about to be converted again,
// so the ones a pull request lost do not stay behind.
func deleteOutdatedPrAssignees(
	db dal.Dal,
	data *GithubTaskData,
	prIdGen *didgen.DomainIdGenerator,
	converter *api.StatefulDataConverter[models.GithubPrAssignee],
) errors.Error {
	if !converter.IsIncremental() {
		// the params are the same for github and github_graphql, unlike the raw table
		return db.Delete(&code.PullRequestAssignee{},
			dal.Where("_raw_data_params = ? AND pull_request_id LIKE ?", converter.GetRawDataParams(), "github:GithubPullRequest:%"))
	}
	clauses := []dal.Clause{
		dal.Select("github_id"),
		dal.From(&models.GithubPullRequest{}),
		dal.Where("repo_id = ? AND connection_id = ?", data.Options.GithubId, data.Options.ConnectionId),
	}
	if since := converter.GetSince(); since != nil {
		clauses = append(clauses, dal.Where("updated_at >= ?", since))
	}
	// read the pull requests, not their assignees, so a pull request that lost all of them is cleaned too
	cursor, err := db.Cursor(clauses...)
	if err != nil {
		return err
	}
	defer cursor.Close()
	for cursor.Next() {
		pr := &models.GithubPullRequest{}
		if err := db.Fetch(cursor, pr); err != nil {
			return err
		}
		if err := db.Delete(
			&code.PullRequestAssignee{},
			dal.Where("pull_request_id = ?", prIdGen.Generate(data.Options.ConnectionId, pr.GithubId)),
		); err != nil {
			return err
		}
	}
	return nil
}
