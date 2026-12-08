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
	"sort"
	"testing"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/azuredevops_go/impl"
	"github.com/apache/devlake/plugins/azuredevops_go/models"
	"github.com/apache/devlake/plugins/azuredevops_go/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A build or timeline record that is no longer in the tool layer must be
// removed from the domain layer the next time the converters run.
func TestAzuredevopsCicdReconvertDataFlow(t *testing.T) {

	var azuredevops impl.Azuredevops
	dataflowTester := e2ehelper.NewDataFlowTester(t, "azuredevops_go", azuredevops)

	regexEnricher := api.NewRegexEnricher()
	_ = regexEnricher.TryAdd(devops.DEPLOYMENT, "(?i)deploy")
	_ = regexEnricher.TryAdd(devops.PRODUCTION, "(?i)prod")

	taskData := &tasks.AzuredevopsTaskData{
		Options: &tasks.AzuredevopsOptions{
			ConnectionId:   1,
			ProjectId:      "test-project",
			OrganizationId: "johndoe",
			RepositoryId:   "0d50ba13-f9ad-49b0-9b21-d29eda50ca33",
			RepositoryType: models.RepositoryTypeADO,
			ScopeConfig:    new(models.AzuredevopsScopeConfig),
		},
		RegexEnricher: regexEnricher,
	}

	dataflowTester.FlushTabler(&models.AzuredevopsBuild{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_azuredevops_go_api_builds.csv", "_raw_azuredevops_go_api_builds")
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_azuredevops_go_repos.csv", &models.AzuredevopsRepo{})
	dataflowTester.Subtask(tasks.ExtractApiBuildsMeta, taskData)

	dataflowTester.FlushTabler(&models.AzuredevopsTimelineRecord{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_azuredevops_go_api_timeline_records.csv", "_raw_azuredevops_go_api_timeline_records")
	dataflowTester.Subtask(tasks.ExtractApiBuildRecordsMeta, taskData)

	dataflowTester.FlushTabler(&devops.CICDPipeline{})
	dataflowTester.FlushTabler(&devops.CiCDPipelineCommit{})
	dataflowTester.FlushTabler(&devops.CICDTask{})

	convert := func() {
		dataflowTester.Subtask(tasks.ConvertBuildsMeta, taskData)
		dataflowTester.Subtask(tasks.ConvertApiTimelineRecordsMeta, taskData)
	}
	pluck := func(column string, table interface{}) []string {
		var values []string
		require.NoError(t, dataflowTester.Dal.Pluck(column, &values, dal.From(table)))
		sort.Strings(values)
		return values
	}

	const (
		pipelinePrefix = "azuredevops_go:AzuredevopsBuild:1:"
		taskPrefix     = "azuredevops_go:AzuredevopsTimelineRecord:1:"
	)
	pipelineIds := []string{
		pipelinePrefix + "12",
		pipelinePrefix + "13",
		pipelinePrefix + "14",
		pipelinePrefix + "15",
		pipelinePrefix + "16",
		pipelinePrefix + "17",
		pipelinePrefix + "18",
	}
	taskIds := []string{
		taskPrefix + "02645afb-a196-4c8b-bb38-a83bf68d4729:13",
		taskPrefix + "20193cff-ae1b-4ec5-8bef-d1565901932d:13",
		taskPrefix + "6a89fe25-b324-470d-9c9d-d2d889ab7965:13",
		taskPrefix + "c3d72b53-372e-4b2b-8876-fb1021bbbe5e:13",
		taskPrefix + "cfa20e98-6997-523c-4233-f0a7302c929f:12",
	}

	convert()
	assert.Equal(t, pipelineIds, pluck("id", &devops.CICDPipeline{}))
	assert.Equal(t, pipelineIds, pluck("pipeline_id", &devops.CiCDPipelineCommit{}))
	assert.Equal(t, taskIds, pluck("id", &devops.CICDTask{}))

	// Build 18 and the timeline record of build 12 are gone from the tool
	// layer, as they are after a collection that no longer returns them.
	require.NoError(t, dataflowTester.Dal.Delete(
		&models.AzuredevopsBuild{},
		dal.Where("connection_id = ? AND azuredevops_id = ?", 1, 18),
	))
	require.NoError(t, dataflowTester.Dal.Delete(
		&models.AzuredevopsTimelineRecord{},
		dal.Where("connection_id = ? AND record_id = ? AND build_id = ?", 1, "cfa20e98-6997-523c-4233-f0a7302c929f", 12),
	))

	convert()
	assert.Equal(t, pipelineIds[:6], pluck("id", &devops.CICDPipeline{}))
	assert.Equal(t, pipelineIds[:6], pluck("pipeline_id", &devops.CiCDPipelineCommit{}))
	assert.Equal(t, taskIds[:4], pluck("id", &devops.CICDTask{}))
}
