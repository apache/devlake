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
	"github.com/apache/devlake/core/models/migrationscripts/archived"
)

type githubPrAssignee20261218 struct {
	archived.NoPKModel
	ConnectionId  uint64 `gorm:"primaryKey"`
	PullRequestId int    `gorm:"primaryKey;autoIncrement:false"`
	AccountId     int    `gorm:"primaryKey;autoIncrement:false"`
	RepoId        int    `gorm:"index"`
	Username      string `gorm:"type:varchar(255)"`
}

func (githubPrAssignee20261218) TableName() string {
	return "_tool_github_pull_request_assignees"
}

type addGithubPrAssignee struct{}

func (*addGithubPrAssignee) Up(res context.BasicRes) errors.Error {
	db := res.GetDal()
	return db.AutoMigrate(&githubPrAssignee20261218{})
}

func (*addGithubPrAssignee) Version() uint64 {
	return 20261218000001
}

func (*addGithubPrAssignee) Name() string {
	return "add _tool_github_pull_request_assignees table"
}
