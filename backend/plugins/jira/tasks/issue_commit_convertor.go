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
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/plugins/jira/models"
)

var ConvertIssueCommitsMeta = plugin.SubTaskMeta{
	Name:             "convertIssueCommits",
	EntryPoint:       ConvertIssueCommits,
	EnabledByDefault: true,
	Description:      "convert Jira issue commits",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CROSS},
}

func ConvertIssueCommits(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*JiraTaskData)
	connectionId := data.Options.ConnectionId
	var commitShaPattern string
	if sc := data.Options.ScopeConfig; sc != nil {
		commitShaPattern = sc.RemotelinkCommitShaPattern
	}
	issueIdGenerator := didgen.NewDomainIdGenerator(&models.JiraIssue{})
	return convertIssueChildren(issueChildConverterArgs[models.JiraIssueCommit]{
		SubtaskCtx:        taskCtx,
		Data:              data,
		RawTable:          RAW_ISSUE_TABLE,
		ToolTable:         "_tool_jira_issue_commits",
		DomainModel:       &crossdomain.IssueCommit{},
		DomainIssueColumn: "issue_id",
		// The remote link extractor derives the commit rows from the SHA pattern without touching the
		// issue row, and a pattern change can remove an issue's commits altogether, so changing it
		// must reconvert everything.
		SubtaskConfig: map[string]any{"remotelinkCommitShaPattern": commitShaPattern},
		Convert: func(issueCommit *models.JiraIssueCommit) ([]any, errors.Error) {
			return []any{&crossdomain.IssueCommit{
				IssueId:   issueIdGenerator.Generate(connectionId, issueCommit.IssueId),
				CommitSha: issueCommit.CommitSha,
			}}, nil
		},
	})
}
