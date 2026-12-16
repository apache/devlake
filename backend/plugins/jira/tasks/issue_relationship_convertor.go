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
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/plugins/jira/models"
)

var ConvertIssueRelationshipsMeta = plugin.SubTaskMeta{
	Name:             "convertIssueRelationships",
	EntryPoint:       ConvertIssueRelationships,
	EnabledByDefault: true,
	Description:      "Convert tool layer table jira_issue_relationships into  domain layer table issue_relationships",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_TICKET},
}

func ConvertIssueRelationships(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*JiraTaskData)
	issueIdGen := didgen.NewDomainIdGenerator(&models.JiraIssue{})
	return convertIssueChildren(issueChildConverterArgs[models.JiraIssueRelationship]{
		SubtaskCtx:        taskCtx,
		Data:              data,
		RawTable:          RAW_ISSUE_TABLE,
		ToolTable:         "_tool_jira_issue_relationships",
		DomainModel:       &ticket.IssueRelationship{},
		DomainIssueColumn: "source_issue_id",
		Convert: func(issueRelationship *models.JiraIssueRelationship) ([]any, errors.Error) {
			domainIssueRelationship := &ticket.IssueRelationship{
				SourceIssueId: issueIdGen.Generate(issueRelationship.ConnectionId, issueRelationship.IssueId),
			}
			if issueRelationship.InwardIssueId != 0 {
				domainIssueRelationship.TargetIssueId = issueIdGen.Generate(issueRelationship.ConnectionId, issueRelationship.InwardIssueId)
				domainIssueRelationship.OriginalType = issueRelationship.Inward
			} else {
				domainIssueRelationship.TargetIssueId = issueIdGen.Generate(issueRelationship.ConnectionId, issueRelationship.OutwardIssueId)
				domainIssueRelationship.OriginalType = issueRelationship.Outward
			}
			return []any{domainIssueRelationship}, nil
		},
	})
}
