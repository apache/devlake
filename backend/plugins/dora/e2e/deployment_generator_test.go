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

	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/dora/impl"
	"github.com/apache/devlake/plugins/dora/tasks"
)

func TestGenerateDeploymentsDataFlow(t *testing.T) {
	scopeId := "cicd1"
	for _, tt := range []struct {
		name    string
		scopeId *string
	}{
		{name: "project"},
		{name: "scope", scopeId: &scopeId},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var plugin impl.Dora
			dataflowTester := e2ehelper.NewDataFlowTester(t, "dora", plugin)

			taskData := &tasks.DoraTaskData{
				Options: &tasks.DoraOptions{
					ProjectName: "project1",
					ScopeId:     tt.scopeId,
				},
			}
			dataflowTester.ImportCsvIntoTabler("./deployment_generator/project_mapping.csv", &crossdomain.ProjectMapping{})
			dataflowTester.ImportCsvIntoTabler("./deployment_generator/cicd_pipelines.csv", &devops.CICDPipeline{})
			dataflowTester.ImportCsvIntoTabler("./deployment_generator/cicd_tasks.csv", &devops.CICDTask{})

			dataflowTester.FlushTabler(&devops.CICDDeployment{})
			dataflowTester.Subtask(tasks.DeploymentGeneratorMeta, taskData)
			dataflowTester.VerifyTableWithOptions(&devops.CICDDeployment{}, e2ehelper.TableOptions{
				CSVRelPath: "./deployment_generator/cicd_deployments.csv",
				TargetFields: []string{
					"id",
					"cicd_scope_id",
					"result",
					"environment",
					"started_date",
					"finished_date",
					"duration_sec",
				},
			})
		})
	}
}
