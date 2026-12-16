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
	"regexp"

	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/didgen"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/jira/models"
)

var ConvertIssueRepoCommitsMeta = plugin.SubTaskMeta{
	Name:             "convertIssueRepoCommits",
	EntryPoint:       ConvertIssueRepoCommits,
	EnabledByDefault: true,
	Description:      "convert Jira issue repo commits",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CROSS},
}

// ConvertIssueRepoCommits is to extract issue_repo_commits from jira_issue_commits, nothing difference with
// issue_commits but added a RepoUrl. This task is needed by EE group.
func ConvertIssueRepoCommits(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*JiraTaskData)
	connectionId := data.Options.ConnectionId
	var commitRepoUrlRegex *regexp.Regexp
	commitRepoUrlPattern := `(.*)\-\/commit`
	commitRepoUrlRegex, err := errors.Convert01(regexp.Compile(commitRepoUrlPattern))
	if err != nil {
		return errors.Default.Wrap(err, "regexp Compile commitRepoUrlPattern failed")
	}
	var commitRepoUrlRegexps []*regexp.Regexp
	var repoPatterns []string
	var commitShaPattern string
	if sc := data.Options.ScopeConfig; sc != nil {
		commitShaPattern = sc.RemotelinkCommitShaPattern
		for _, s := range sc.RemotelinkRepoPattern {
			pattern, e := regexp.Compile(s.Regex)
			if e != nil {
				return errors.Convert(e)
			}
			commitRepoUrlRegexps = append(commitRepoUrlRegexps, pattern)
			repoPatterns = append(repoPatterns, s.Regex)
		}
	}

	issueIdGenerator := didgen.NewDomainIdGenerator(&models.JiraIssue{})
	return convertIssueChildren(issueChildConverterArgs[models.JiraIssueCommit]{
		SubtaskCtx:        taskCtx,
		Data:              data,
		RawTable:          RAW_ISSUE_TABLE,
		ToolTable:         "_tool_jira_issue_commits",
		DomainModel:       &crossdomain.IssueRepoCommit{},
		DomainIssueColumn: "issue_id",
		// The repo url patterns shape every row, and the remote link extractor derives the commit rows
		// from both patterns without touching the issue row, so changing either must reconvert everything.
		SubtaskConfig: map[string]any{
			"remotelinkCommitShaPattern": commitShaPattern,
			"remotelinkRepoPattern":      repoPatterns,
		},
		Convert: func(issueCommit *models.JiraIssueCommit) ([]any, errors.Error) {
			item := &crossdomain.IssueRepoCommit{
				IssueId:   issueIdGenerator.Generate(connectionId, issueCommit.IssueId),
				CommitSha: issueCommit.CommitSha,
				RepoUrl:   issueCommit.RepoUrl,
			}
			if commitRepoUrlRegex != nil {
				groups := commitRepoUrlRegex.FindStringSubmatch(issueCommit.CommitUrl)
				if len(groups) > 1 {
					item.RepoUrl = groups[1]
				}
			}
			api.RefineIssueRepoCommit(item, commitRepoUrlRegexps, issueCommit.CommitUrl)
			return []any{item}, nil
		},
	})
}
