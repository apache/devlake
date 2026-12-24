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

package models

import (
	"github.com/apache/devlake/core/models/common"
	"time"
)

type BitbucketDeployment struct {
	ConnectionId    uint64 `gorm:"primaryKey"`
	BitbucketId     string `gorm:"primaryKey"`
	RepoId          string `gorm:"index;type:varchar(255)"`
	PipelineId      string `gorm:"type:varchar(255)"`
	StepId          string `gorm:"type:varchar(255)"`
	Type            string `gorm:"type:varchar(255)"`
	Name            string `gorm:"type:varchar(255)"`
	Environment     string `gorm:"type:varchar(255)"`
	EnvironmentType string `gorm:"type:varchar(255)"`
	Key             string `gorm:"type:varchar(255)"`
	WebUrl          string `gorm:"type:varchar(255)"`
	Status          string `gorm:"type:varchar(100)"`
	StateUrl        string `gorm:"type:varchar(255)"`
	CommitSha       string `gorm:"type:varchar(255)"`
	CommitUrl       string `gorm:"type:varchar(255)"`
	CreatedOn       *time.Time
	StartedOn       *time.Time
	CompletedOn     *time.Time
	LastUpdateTime  *time.Time
	common.NoPKModel
}

func (BitbucketDeployment) TableName() string {
	return "_tool_bitbucket_deployments"
}
