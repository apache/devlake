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

package migrationscripts

import (
	"time"

	"github.com/apache/devlake/core/context"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/helpers/migrationhelper"
)

// The incremental issue child convertors select the issues whose tool row, or one of whose child
// rows, was written since the last run: `issue_id IN (SELECT issue_id FROM <table> WHERE
// connection_id = ? AND updated_at >= ?)`. Without an index on (connection_id, updated_at) each
// of these subqueries scans the whole table. The structs list only the columns of the index;
// AutoMigrate adds the missing index and leaves the other columns and the primary keys alone.
type addUpdatedAtIndexes20261223 struct{}

type jiraIssueUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_issues_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_issues_conn_updated,priority:2"`
}

func (jiraIssueUpdatedAt20261223) TableName() string { return "_tool_jira_issues" }

type jiraIssueLabelUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_issue_labels_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_issue_labels_conn_updated,priority:2"`
}

func (jiraIssueLabelUpdatedAt20261223) TableName() string { return "_tool_jira_issue_labels" }

type jiraWorklogUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_worklogs_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_worklogs_conn_updated,priority:2"`
}

func (jiraWorklogUpdatedAt20261223) TableName() string { return "_tool_jira_worklogs" }

type jiraIssueCommentUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_issue_comments_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_issue_comments_conn_updated,priority:2"`
}

func (jiraIssueCommentUpdatedAt20261223) TableName() string { return "_tool_jira_issue_comments" }

type jiraSprintIssueUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_sprint_issues_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_sprint_issues_conn_updated,priority:2"`
}

func (jiraSprintIssueUpdatedAt20261223) TableName() string { return "_tool_jira_sprint_issues" }

type jiraIssueRelationshipUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_issue_relationships_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_issue_relationships_conn_updated,priority:2"`
}

func (jiraIssueRelationshipUpdatedAt20261223) TableName() string {
	return "_tool_jira_issue_relationships"
}

type jiraIssueCommitUpdatedAt20261223 struct {
	ConnectionId uint64    `gorm:"primaryKey;index:idx_tool_jira_issue_commits_conn_updated,priority:1"`
	UpdatedAt    time.Time `gorm:"index:idx_tool_jira_issue_commits_conn_updated,priority:2"`
}

func (jiraIssueCommitUpdatedAt20261223) TableName() string { return "_tool_jira_issue_commits" }

func (*addUpdatedAtIndexes20261223) Up(basicRes context.BasicRes) errors.Error {
	return migrationhelper.AutoMigrateTables(basicRes,
		&jiraIssueUpdatedAt20261223{},
		&jiraIssueLabelUpdatedAt20261223{},
		&jiraWorklogUpdatedAt20261223{},
		&jiraIssueCommentUpdatedAt20261223{},
		&jiraSprintIssueUpdatedAt20261223{},
		&jiraIssueRelationshipUpdatedAt20261223{},
		&jiraIssueCommitUpdatedAt20261223{},
	)
}

func (*addUpdatedAtIndexes20261223) Version() uint64 {
	return 20261223000001
}

func (*addUpdatedAtIndexes20261223) Name() string {
	return "add (connection_id, updated_at) indexes for the incremental issue child convertors"
}
