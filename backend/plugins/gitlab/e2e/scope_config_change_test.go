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

package e2e

import (
	"context"
	"strings"
	"testing"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/gitlab/impl"
	"github.com/apache/devlake/plugins/gitlab/models"
	"github.com/apache/devlake/plugins/gitlab/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The subtasks below are stateful. Without the scope config patterns in their SubtaskConfig,
// a run without fullSync after a pattern change (e.g. "Re-transform now" in the
// "Scope Config Saved" dialog or the daily run) only processes new records, so existing
// pipelines and deployments keep the classification of the old pattern.

// TestGitlabPipelineDetailExtractorPatternChange checks that a changed production pattern
// re-extracts all pipelines in a run without fullSync.
func TestGitlabPipelineDetailExtractorPatternChange(t *testing.T) {
	var gitlab impl.Gitlab
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitlab", gitlab)

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(models.GitlabPipeline{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_gitlab_api_pipeline_details.csv", "_raw_gitlab_api_pipeline_details")

	for _, productionPattern := range []string{"5394", "5500"} {
		taskData := gitlabPatternTaskData(map[string]string{
			devops.DEPLOYMENT: "merge-requests",
			devops.PRODUCTION: productionPattern,
		})
		runSubtaskIncrementally(t, dataflowTester, tasks.ExtractApiPipelineDetailsMeta, taskData)

		var pipelines []models.GitlabPipeline
		require.NoError(t, dataflowTester.Dal.All(&pipelines))
		require.Len(t, pipelines, 16)
		for _, p := range pipelines {
			expected := ""
			if strings.Contains(p.Ref, productionPattern) {
				expected = devops.PRODUCTION
			}
			assert.Equal(t, expected, p.Environment, "pipeline %d (%s) with production pattern %q", p.GitlabId, p.Ref, productionPattern)
		}
	}
}

// TestGitlabDeploymentConvertorPatternChange checks that a changed environment pattern
// re-converts all deployments in a run without fullSync.
func TestGitlabDeploymentConvertorPatternChange(t *testing.T) {
	var gitlab impl.Gitlab
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitlab", gitlab)

	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_gitlab_api_deployments.csv", "_raw_gitlab_api_deployments")
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitlab_projects.csv", &models.GitlabProject{})
	dataflowTester.FlushTabler(&models.GitlabDeployment{})
	dataflowTester.Subtask(tasks.ExtractDeploymentMeta, gitlabPatternTaskData(nil))

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&devops.CicdDeploymentCommit{})
	dataflowTester.FlushTabler(&devops.CICDDeployment{})

	for _, envNamePattern := range []string{"production", "staging"} {
		taskData := gitlabPatternTaskData(map[string]string{devops.ENV_NAME_PATTERN: envNamePattern})
		runSubtaskIncrementally(t, dataflowTester, tasks.ConvertDeploymentMeta, taskData)

		var deployments []devops.CICDDeployment
		require.NoError(t, dataflowTester.Dal.All(&deployments))
		require.Len(t, deployments, 8)
		for _, d := range deployments {
			expected := d.OriginalEnvironment
			if d.OriginalEnvironment == envNamePattern {
				expected = devops.PRODUCTION
			}
			assert.Equal(t, expected, d.Environment, "deployment %s with environment pattern %q", d.Id, envNamePattern)
		}
	}
}

func gitlabPatternTaskData(patterns map[string]string) *tasks.GitlabTaskData {
	regexEnricher := api.NewRegexEnricher()
	for name, pattern := range patterns {
		_ = regexEnricher.TryAdd(name, pattern)
	}
	return &tasks.GitlabTaskData{
		Options: &tasks.GitlabOptions{
			ConnectionId: 1,
			ProjectId:    12345678,
			ScopeConfig:  new(models.GitlabScopeConfig),
		},
		RegexEnricher: regexEnricher,
	}
}

// runSubtaskIncrementally runs the subtask with the subtask state left in place and without
// the forced full sync of DataFlowTester.Subtask.
func runSubtaskIncrementally(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, subtaskMeta plugin.SubTaskMeta, taskData interface{}) {
	t.Helper()
	subtaskCtx := contextimpl.NewStandaloneSubTaskContext(
		context.Background(),
		runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db),
		subtaskMeta.Name,
		taskData,
		dataflowTester.Name,
		&coremodels.SyncPolicy{},
	)
	require.NoError(t, subtaskMeta.EntryPoint(subtaskCtx))
}
