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

	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/refdiff/impl"
	"github.com/apache/devlake/plugins/refdiff/models"
	"github.com/apache/devlake/plugins/refdiff/tasks"
)

// A deployment can be collected before the deployed commit is cloned, e.g. a CI
// run or a webhook deployment that finishes after gitextractor cloned the repo.
// Its diffs must not be marked finished until both commits are cloned,
// otherwise the next runs never calculate them.
func TestDeploymentCommitDiffUncollectedCommit(t *testing.T) {
	var plugin impl.RefDiff
	dataflowTester := e2ehelper.NewDataFlowTester(t, "refdiff", plugin)

	taskData := &tasks.RefdiffTaskData{
		Options: &models.RefdiffOptions{
			ProjectName: "project1",
		},
	}

	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/project_mapping.csv", &crossdomain.ProjectMapping{})
	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/cicd_deployment_commits.csv", &devops.CicdDeploymentCommit{})
	dataflowTester.FlushTabler(&code.CommitsDiff{})
	dataflowTester.FlushTabler(&models.FinishedCommitsDiff{})

	// commit_sha4 has not been cloned yet: it is deployed by the second deployment
	// and is the previous commit of the third one, a rollback to commit_sha2
	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/repo_commits_before_clone.csv", &code.RepoCommit{})
	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/commit_parents_before_clone.csv", &code.CommitParent{})
	dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
	dataflowTester.VerifyTableWithOptions(&code.CommitsDiff{}, e2ehelper.TableOptions{
		CSVRelPath: "./deployment_commit_diff_uncollected/commits_diffs_before_clone.csv",
	})
	dataflowTester.VerifyTableWithOptions(&models.FinishedCommitsDiff{}, e2ehelper.TableOptions{
		CSVRelPath: "./deployment_commit_diff_uncollected/_tool_refdiff_finished_commits_diffs_before_clone.csv",
	})

	// the next run has the commit and calculates the pending diffs
	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/repo_commits_after_clone.csv", &code.RepoCommit{})
	dataflowTester.ImportCsvIntoTabler("./deployment_commit_diff_uncollected/commit_parents_after_clone.csv", &code.CommitParent{})
	dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
	dataflowTester.VerifyTableWithOptions(&code.CommitsDiff{}, e2ehelper.TableOptions{
		CSVRelPath: "./deployment_commit_diff_uncollected/commits_diffs_after_clone.csv",
	})
	dataflowTester.VerifyTableWithOptions(&models.FinishedCommitsDiff{}, e2ehelper.TableOptions{
		CSVRelPath: "./deployment_commit_diff_uncollected/_tool_refdiff_finished_commits_diffs_after_clone.csv",
	})
}
