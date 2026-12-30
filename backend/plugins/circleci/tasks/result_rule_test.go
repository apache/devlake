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

// TestConvertJobResult covers every job status listed for
// https://circleci.com/docs/api/v2/index.html#operation/listWorkflowJobs
func TestConvertJobResult(t *testing.T) {
	assert.NoError(t, plugin.RegisterPlugin("circleci", circleciMeta{}))

	data := &CircleciTaskData{
		Options:       &CircleciOptions{ConnectionId: 1, ProjectSlug: "github/coldgust/coldgust.github.io"},
		RegexEnricher: api.NewRegexEnricher(),
	}
	for status, want := range map[string]string{
		"success":             devops.RESULT_SUCCESS,
		"failed":              devops.RESULT_FAILURE,
		"infrastructure_fail": devops.RESULT_FAILURE,
		"timedout":            devops.RESULT_FAILURE,
		"terminated-unknown":  devops.RESULT_FAILURE,
		"canceled":            devops.RESULT_FAILURE,
		"not_run":             devops.RESULT_DEFAULT,
		"running":             devops.RESULT_DEFAULT,
		"queued":              devops.RESULT_DEFAULT,
		"not_running":         devops.RESULT_DEFAULT,
		"on_hold":             devops.RESULT_DEFAULT,
		"blocked":             devops.RESULT_DEFAULT,
		"retried":             devops.RESULT_DEFAULT,
		"unauthorized":        devops.RESULT_DEFAULT,
	} {
		job := &models.CircleciJob{
			ConnectionId: 1,
			WorkflowId:   "6731159f-5275-4bfa-ba70-39d343d63814",
			Id:           "ab8c3282-0e74-4a41-834e-152a71280bed",
			ProjectSlug:  "github/coldgust/coldgust.github.io",
			Name:         "build",
			Status:       status,
		}
		assert.Equal(t, want, convertJob(job, data).Result, status)
	}
}

// TestWorkflowResultRule covers every workflow status listed for
// https://circleci.com/docs/api/v2/index.html#operation/getWorkflowById
func TestWorkflowResultRule(t *testing.T) {
	for status, want := range map[string]string{
		"success":      devops.RESULT_SUCCESS,
		"failed":       devops.RESULT_FAILURE,
		"failing":      devops.RESULT_FAILURE,
		"error":        devops.RESULT_FAILURE,
		"canceled":     devops.RESULT_FAILURE,
		"not_run":      devops.RESULT_DEFAULT,
		"running":      devops.RESULT_DEFAULT,
		"on_hold":      devops.RESULT_DEFAULT,
		"unauthorized": devops.RESULT_DEFAULT,
	} {
		assert.Equal(t, want, devops.GetResult(workflowResultRule, status), status)
	}
}
