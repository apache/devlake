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
	"testing"

	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/circleci/models"
	"github.com/stretchr/testify/assert"
)

// circleciMeta lets didgen resolve the plugin name of circleci models.
type circleciMeta struct{}

func (circleciMeta) Description() string { return "circleci" }
func (circleciMeta) Name() string        { return "circleci" }
func (circleciMeta) RootPkgPath() string { return "github.com/apache/devlake/plugins/circleci" }

func TestConvertJobUsesProjectSlugForCicdScopeId(t *testing.T) {
	assert.NoError(t, plugin.RegisterPlugin("circleci", circleciMeta{}))

	data := &CircleciTaskData{
		Options: &CircleciOptions{
			ConnectionId: 1,
			ProjectSlug:  "github/coldgust/coldgust.github.io",
		},
		RegexEnricher: api.NewRegexEnricher(),
		Project: &models.CircleciProject{
			Id:   "7c2a5a3f-0d0e-4d4b-9d2a-1f1f1f1f1f1f",
			Slug: "github/coldgust/coldgust.github.io",
		},
	}
	job := &models.CircleciJob{
		ConnectionId: 1,
		WorkflowId:   "6731159f-5275-4bfa-ba70-39d343d63814",
		Id:           "ab8c3282-0e74-4a41-834e-152a71280bed",
		ProjectSlug:  "github/coldgust/coldgust.github.io",
		Name:         "build",
		Status:       "success",
	}

	task := convertJob(job, data)

	// must match the cicd_scopes id written by ConvertProjects and the
	// workflow converter's cicd_pipelines.cicd_scope_id
	assert.Equal(t, getProjectIdGen().Generate(uint64(1), "github/coldgust/coldgust.github.io"), task.CicdScopeId)
	assert.Equal(t, "circleci:CircleciProject:1:github/coldgust/coldgust.github.io", task.CicdScopeId)
}

// Jobs that end because the infrastructure failed, the job timed out, or it
// was terminated for an unknown reason are DONE, so their result must be
// FAILURE instead of empty; otherwise failure-rate metrics miss them (#9594).
func TestConvertJobResultForTerminalFailureStatuses(t *testing.T) {
	assert.NoError(t, plugin.RegisterPlugin("circleci", circleciMeta{}))

	data := &CircleciTaskData{
		Options: &CircleciOptions{
			ConnectionId: 1,
			ProjectSlug:  "github/coldgust/coldgust.github.io",
		},
		RegexEnricher: api.NewRegexEnricher(),
	}
	for _, status := range []string{"infrastructure_fail", "timedout", "terminated-unknown"} {
		job := &models.CircleciJob{
			ConnectionId: 1,
			WorkflowId:   "6731159f-5275-4bfa-ba70-39d343d63814",
			Id:           "ab8c3282-0e74-4a41-834e-152a71280bed",
			ProjectSlug:  "github/coldgust/coldgust.github.io",
			Name:         "build",
			Status:       status,
		}
		task := convertJob(job, data)
		assert.Equal(t, devops.STATUS_DONE, task.Status, status)
		assert.Equal(t, devops.RESULT_FAILURE, task.Result, status)
		assert.Equal(t, status, task.OriginalStatus)
	}
}
