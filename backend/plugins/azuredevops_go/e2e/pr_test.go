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
	"github.com/apache/devlake/core/models/domainlayer/code"
	"testing"

	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/azuredevops_go/impl"
	"github.com/apache/devlake/plugins/azuredevops_go/models"
	"github.com/apache/devlake/plugins/azuredevops_go/tasks"
	"github.com/stretchr/testify/require"
)

func TestAzuredevopsPRDataFlow(t *testing.T) {

	var azuredevops impl.Azuredevops
	dataflowTester := e2ehelper.NewDataFlowTester(t, "azuredevops_go", azuredevops)

	taskData := &tasks.AzuredevopsTaskData{
		Options: &tasks.AzuredevopsOptions{
			ConnectionId:   1,
			ProjectId:      "test-project",
			OrganizationId: "johndoe",
			RepositoryId:   "0d50ba13-f9ad-49b0-9b21-d29eda50ca33",
			ScopeConfig:    new(models.AzuredevopsScopeConfig),
		},
	}
	// import raw data table
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_azuredevops_go_api_pull_requests.csv",
		"_raw_azuredevops_go_api_pull_requests")

	// verify extraction
	dataflowTester.FlushTabler(&models.AzuredevopsPullRequest{})
	dataflowTester.FlushTabler(&models.AzuredevopsPrLabel{})
	dataflowTester.Subtask(tasks.ExtractApiPullRequestsMeta, taskData)
	dataflowTester.VerifyTableWithOptions(&models.AzuredevopsPullRequest{}, e2ehelper.TableOptions{
		CSVRelPath:  "./snapshot_tables/_tool_azuredevops_go_pull_requests.csv",
		IgnoreTypes: []interface{}{common.NoPKModel{}},
	})

	dataflowTester.VerifyTableWithOptions(&models.AzuredevopsPrLabel{}, e2ehelper.TableOptions{
		CSVRelPath:  "./snapshot_tables/_tool_azuredevops_go_pull_request_labels.csv",
		IgnoreTypes: []interface{}{common.NoPKModel{}},
	})

	// verify conversion
	dataflowTester.FlushTabler(&code.PullRequest{})
	dataflowTester.Subtask(tasks.ConvertApiPullRequestsMeta, taskData)
	dataflowTester.VerifyTableWithOptions(&code.PullRequest{}, e2ehelper.TableOptions{
		CSVRelPath:  "./snapshot_tables/pull_requests.csv",
		IgnoreTypes: []interface{}{common.NoPKModel{}},
	})

	// A pull request with the same id on another connection must not lend its
	// labels to the pull request of connection 1.
	require.NoError(t, dataflowTester.Dal.CreateOrUpdate(&models.AzuredevopsPrLabel{
		ConnectionId:  2,
		PullRequestId: 1,
		LabelName:     "other-connection",
	}))

	// verify conversion
	dataflowTester.FlushTabler(&code.PullRequestLabel{})
	dataflowTester.Subtask(tasks.ConvertPrLabelsMeta, taskData)
	dataflowTester.VerifyTableWithOptions(&code.PullRequestLabel{}, e2ehelper.TableOptions{
		CSVRelPath:  "./snapshot_tables/pull_request_labels.csv",
		IgnoreTypes: []interface{}{common.NoPKModel{}},
	})

}
