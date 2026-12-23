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
	"github.com/apache/devlake/core/context"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/helpers/migrationhelper"
)

// sprint_issues has the primary key (sprint_id, issue_id), so looking up the sprints of an issue,
// which incremental converters do to replace an issue's sprint memberships, scanned the table.
type addIssueIdIndexToSprintIssues struct{}

type sprintIssue20261209 struct {
	SprintId string `gorm:"primaryKey;type:varchar(255)"`
	IssueId  string `gorm:"primaryKey;type:varchar(255);index"`
}

func (sprintIssue20261209) TableName() string {
	return "sprint_issues"
}

func (*addIssueIdIndexToSprintIssues) Up(basicRes context.BasicRes) errors.Error {
	return migrationhelper.AutoMigrateTables(basicRes, &sprintIssue20261209{})
}

func (*addIssueIdIndexToSprintIssues) Version() uint64 {
	return 20261209000001
}

func (*addIssueIdIndexToSprintIssues) Name() string {
	return "add issue_id index for sprint_issues"
}
