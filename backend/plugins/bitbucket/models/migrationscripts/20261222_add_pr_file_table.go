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
	"github.com/apache/devlake/core/plugin"
)

var _ plugin.MigrationScript = (*addPrFileTable)(nil)

type prFile20261222 struct {
	ConnectionId  uint64 `gorm:"primaryKey"`
	RepoId        string `gorm:"primaryKey;type:varchar(255)"`
	PullRequestId int    `gorm:"primaryKey;autoIncrement:false"`
	FilePath      string `gorm:"primaryKey;type:varchar(500)"`
	LinesAdded    int
	LinesRemoved  int
	Status        string `gorm:"type:varchar(100)"`
	archived.NoPKModel
}

func (prFile20261222) TableName() string {
	return "_tool_bitbucket_pull_request_files"
}

type addPrFileTable struct{}

func (*addPrFileTable) Up(basicRes context.BasicRes) errors.Error {
	db := basicRes.GetDal()
	if err := db.AutoMigrate(&prFile20261222{}); err != nil {
		return err
	}
	if db.Dialect() != "mysql" {
		return nil
	}
	// MySQL's default collation ignores case, so README.md and readme.md of one PR would share a primary key
	return db.Exec("ALTER TABLE _tool_bitbucket_pull_request_files MODIFY file_path varchar(500) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL")
}

func (*addPrFileTable) Version() uint64 {
	return 20261222090000
}

func (*addPrFileTable) Name() string {
	return "add _tool_bitbucket_pull_request_files table"
}
