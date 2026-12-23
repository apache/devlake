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
	"strconv"
	"time"

	"github.com/apache/devlake/core/plugin"

	"github.com/apache/devlake/core/models/common"
)

var _ plugin.ToolLayerScope = (*GitlabProject)(nil)

type GitlabProject struct {
	common.Scope            `mapstructure:",squash" gorm:"embedded"`
	GitlabId                int        `json:"gitlabId" mapstructure:"gitlabId" validate:"required" gorm:"primaryKey"`
	Name                    string     `json:"name" mapstructure:"name" gorm:"type:varchar(255)"`
	Description             string     `json:"description" mapstructure:"description"`
	DefaultBranch           string     `json:"defaultBranch" mapstructure:"defaultBranch" gorm:"type:varchar(255)"`
	PathWithNamespace       string     `json:"pathWithNamespace" mapstructure:"pathWithNamespace" gorm:"type:varchar(255)"`
	WebUrl                  string     `json:"webUrl" mapstructure:"webUrl" gorm:"type:varchar(255)"`
	CreatorId               int        `json:"creatorId" mapstructure:"creatorId"`
	Visibility              string     `json:"visibility" mapstructure:"visibility" gorm:"type:varchar(255)"`
	OpenIssuesCount         int        `json:"openIssuesCount" mapstructure:"openIssuesCount"`
	StarCount               int        `json:"starCount" mapstructure:"StarCount"`
	ForkedFromProjectId     int        `json:"forkedFromProjectId" mapstructure:"forkedFromProjectId"`
	ForkedFromProjectWebUrl string     `json:"forkedFromProjectWebUrl" mapstructure:"forkedFromProjectWebUrl" gorm:"type:varchar(255)"`
	HttpUrlToRepo           string     `json:"httpUrlToRepo" gorm:"type:varchar(255)"`
	CreatedDate             *time.Time `json:"createdDate" mapstructure:"-"`
	UpdatedDate             *time.Time `json:"updatedDate" mapstructure:"-"`
	Archived                bool       `json:"archived" mapstructure:"archived"`
}

func (GitlabProject) TableName() string {
	return "_tool_gitlab_projects"
}

func (p GitlabProject) ScopeId() string {
	return strconv.Itoa(p.GitlabId)
}

func (p GitlabProject) ScopeName() string {
	return p.Name
}

func (p GitlabProject) ScopeFullName() string {
	return p.PathWithNamespace
}

func (p GitlabProject) ScopeParams() interface{} {
	return &GitlabApiParams{
		ConnectionId: p.ConnectionId,
		ProjectId:    p.GitlabId,
	}
}

// Convert the API response to our DB model instance
func (gitlabApiProject GitlabApiProject) ConvertApiScope() *GitlabProject {
	p := &GitlabProject{}
	p.GitlabId = gitlabApiProject.GitlabId
	p.Name = gitlabApiProject.Name
	p.Description = gitlabApiProject.Description
	p.DefaultBranch = gitlabApiProject.DefaultBranch
	p.CreatorId = gitlabApiProject.CreatorId
	p.PathWithNamespace = gitlabApiProject.PathWithNamespace
	p.WebUrl = gitlabApiProject.WebUrl
	p.HttpUrlToRepo = gitlabApiProject.HttpUrlToRepo
	p.Visibility = gitlabApiProject.Visibility
	p.OpenIssuesCount = gitlabApiProject.OpenIssuesCount
	p.StarCount = gitlabApiProject.StarCount
	p.Archived = gitlabApiProject.Archived
	p.CreatedDate = gitlabApiProject.CreatedAt.ToNullableTime()
	p.UpdatedDate = common.Iso8601TimeToTime(gitlabApiProject.LastActivityAt)
	if gitlabApiProject.ForkedFromProject != nil {
		p.ForkedFromProjectId = gitlabApiProject.ForkedFromProject.GitlabId
		p.ForkedFromProjectWebUrl = gitlabApiProject.ForkedFromProject.WebUrl
	}
	// this might happen when GitlabConnection.SearchScopes
	if len(p.Name) > len(p.PathWithNamespace) {
		p.Name, p.PathWithNamespace = p.PathWithNamespace, p.Name
	}
	return p
}

type GitlabApiProject struct {
	GitlabId          int    `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	DefaultBranch     string `json:"default_branch"`
	PathWithNamespace string `json:"path_with_namespace"`
	WebUrl            string `json:"web_url"`
	CreatorId         int
	Visibility        string              `json:"visibility"`
	OpenIssuesCount   int                 `json:"open_issues_count"`
	StarCount         int                 `json:"star_count"`
	ForkedFromProject *GitlabApiProject   `json:"forked_from_project"`
	CreatedAt         common.Iso8601Time  `json:"created_at"`
	LastActivityAt    *common.Iso8601Time `json:"last_activity_at"`
	HttpUrlToRepo     string              `json:"http_url_to_repo"`
	Archived          bool                `json:"archived"`
	Permissions       Permissions         `json:"permissions"`
	// Feature access levels ("disabled", "private", "enabled", "public").
	// Owners can turn features off per project; the related API endpoints then
	// answer 403. An empty value means the GitLab version does not report it.
	// https://docs.gitlab.com/api/projects/#get-a-single-project
	IssuesAccessLevel        string `json:"issues_access_level"`
	RepositoryAccessLevel    string `json:"repository_access_level"`
	MergeRequestsAccessLevel string `json:"merge_requests_access_level"`
	BuildsAccessLevel        string `json:"builds_access_level"`
	EnvironmentsAccessLevel  string `json:"environments_access_level"`
	Namespace                struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Path     string `json:"path"`
		Kind     string `json:"kind"`
		FullPath string `json:"full_path"`
		ParentID any    `json:"parent_id"`
	} `json:"namespace"`
	Owner struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"owner"`
}

type Permissions struct {
	ProjectAccess *ProjectAccess `json:"project_access"`
	GroupAccess   *GroupAccess   `json:"group_access"`
}

type ProjectAccess struct {
	AccessLevel       int `json:"access_level"`
	NotificationLevel int `json:"notification_level"`
}

type GroupAccess struct {
	AccessLevel       int `json:"access_level"`
	NotificationLevel int `json:"notification_level"`
}

type GroupResponse struct {
	Id          int    `json:"id" group:"id"`
	WebUrl      string `json:"web_url"`
	Name        string `json:"name" group:"name"`
	Path        string `json:"path"`
	Description string `json:"description"`
	FullName    string `json:"full_name"`
	FullPath    string `json:"full_path"`
	ParentId    *int   `json:"parent_id"`
}

type GitlabApiParams struct {
	ConnectionId uint64
	ProjectId    int
}
