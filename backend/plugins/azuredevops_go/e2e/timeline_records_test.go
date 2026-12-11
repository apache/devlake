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
	"testing"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/azuredevops_go/impl"
	"github.com/apache/devlake/plugins/azuredevops_go/models"
	"github.com/apache/devlake/plugins/azuredevops_go/tasks"
	"github.com/stretchr/testify/require"
)

func TestAzuredevopsTimelineDataFlow(t *testing.T) {

	var azuredevops impl.Azuredevops
	dataflowTester := e2ehelper.NewDataFlowTester(t, "azuredevops_go", azuredevops)

	regexEnricher := api.NewRegexEnricher()
	_ = regexEnricher.TryAdd(devops.DEPLOYMENT, "(?i)deploy")
	_ = regexEnricher.TryAdd(devops.PRODUCTION, "(?i)production")

	taskData := &tasks.AzuredevopsTaskData{
		Options: &tasks.AzuredevopsOptions{
			ConnectionId:   1,
			ProjectId:      "test-project",
			OrganizationId: "johndoe",
			RepositoryId:   "0d50ba13-f9ad-49b0-9b21-d29eda50ca33",
			ScopeConfig:    new(models.AzuredevopsScopeConfig),
		},
		RegexEnricher: regexEnricher,
	}

	dataflowTester.FlushTabler(&models.AzuredevopsTimelineRecord{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_azuredevops_go_api_timeline_records.csv", "_raw_azuredevops_go_api_timeline_records")
	dataflowTester.Subtask(tasks.ExtractApiBuildRecordsMeta, taskData)

	dataflowTester.FlushTabler(&models.AzuredevopsBuild{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_azuredevops_go_api_builds.csv", "_raw_azuredevops_go_api_builds")
	dataflowTester.Subtask(tasks.ExtractApiBuildsMeta, taskData)

	// Omit the datetime columns to avoid test failures caused by the varying precision
	// in MySQL’s datetime(3) and PostgreSQL’s 'timestamp with time zone'.
	dataflowTester.VerifyTable(
		models.AzuredevopsTimelineRecord{},
		"./snapshot_tables/_tool_azuredevops_go_timeline_records.csv",
		[]string{
			"connection_id",
			"record_id",
			"build_id",
			"parent_id",
			"type",
			"name",
			"state",
			"result",
			"change_id",
		},
	)

	// Build ids are only unique within an Azure DevOps organization, so another
	// connection can hold a build with the same id. Its timeline records must
	// not be converted into tasks of the build of connection 1.
	require.NoError(t, dataflowTester.Dal.CreateOrUpdate(&models.AzuredevopsTimelineRecord{
		ConnectionId: 2,
		RecordId:     "5f0f1a52-0d3c-4e7b-9a53-6c1f1f0a2b11",
		BuildId:      12,
		Name:         "other connection job",
		State:        "completed",
		Result:       "succeeded",
	}))

	dataflowTester.FlushTabler(&devops.CICDTask{})
	// The converter is responsible for deleting the rows it wrote on an earlier
	// run, so that rows produced by an older (buggy) version do not linger.
	// The stale row carries the raw data origin of the timeline records, which
	// is the one the converter has to filter on.
	staleTaskId := "azuredevops:AzureDevopsTimelineRecord:stale"
	require.NoError(t, dataflowTester.Dal.CreateOrUpdate(&devops.CICDTask{
		DomainEntity: domainlayer.DomainEntity{
			Id: staleTaskId,
			NoPKModel: common.NoPKModel{
				RawDataOrigin: common.RawDataOrigin{
					RawDataTable:  "_raw_" + tasks.RawTimelineRecordTable,
					RawDataParams: plugin.MarshalScopeParams(taskData.Options.GetParams()),
				},
			},
		},
		Name: "stale task",
	}))
	dataflowTester.Subtask(tasks.ConvertApiTimelineRecordsMeta, taskData)

	staleRows, err := dataflowTester.Dal.Count(dal.From(&devops.CICDTask{}), dal.Where("id = ?", staleTaskId))
	require.NoError(t, err)
	require.Zero(t, staleRows, "stale cicd_tasks of a previous run were not deleted")

	// Omit the datetime columns to avoid test failures caused by the varying precision
	// in MySQL’s datetime(3) and PostgreSQL’s 'timestamp with time zone'.
	dataflowTester.VerifyTable(
		devops.CICDTask{},
		"./snapshot_tables/cicd_tasks.csv",
		[]string{
			"id",
			"name",
			"pipeline_id",
			"result",
			"status",
			"original_status",
			"original_result",
			"type",
			"environment",
			"duration_sec",
			"queued_duration_sec",
			"cicd_scope_id",
		},
	)
}
