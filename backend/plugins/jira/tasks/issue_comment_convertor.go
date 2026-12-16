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
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/plugins/jira/models"
)

var ConvertIssueCommentsMeta = plugin.SubTaskMeta{
	Name:             "ConvertIssueComments",
	EntryPoint:       ConvertIssueComments,
	EnabledByDefault: false,
	Description:      "convert Jira issue comments",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CROSS},
}

func ConvertIssueComments(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*JiraTaskData)
	issueIdGen := didgen.NewDomainIdGenerator(&models.JiraIssue{})
	accountIdGen := didgen.NewDomainIdGenerator(&models.JiraAccount{})
	return convertIssueChildren(issueChildConverterArgs[models.JiraIssueComment]{
		SubtaskCtx:        taskCtx,
		Data:              data,
		RawTable:          RAW_ISSUE_COMMENT_TABLE,
		ToolTable:         "_tool_jira_issue_comments",
		DomainModel:       &ticket.IssueComment{},
		DomainIssueColumn: "issue_id",
		Convert: func(issueComment *models.JiraIssueComment) ([]any, errors.Error) {
			domainIssueComment := &ticket.IssueComment{
				DomainEntity: domainlayer.DomainEntity{
					Id: issueIdGen.Generate(data.Options.ConnectionId, issueComment.IssueId),
				},
				IssueId:     issueIdGen.Generate(data.Options.ConnectionId, issueComment.IssueId),
				Body:        issueComment.Body,
				AccountId:   accountIdGen.Generate(data.Options.ConnectionId, issueComment.CreatorAccountId),
				CreatedDate: issueComment.Created,
			}
			if !issueComment.Updated.IsZero() {
				domainIssueComment.UpdatedDate = &issueComment.Updated
			}
			return []any{domainIssueComment}, nil
		},
	})
}
