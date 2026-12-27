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

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/helpers/e2ehelper"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/github/impl"
	"github.com/apache/devlake/plugins/github/models"
	"github.com/apache/devlake/plugins/github/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Extract Workflow Runs and Extract Jobs are stateful. Without the scope config patterns in
// their SubtaskConfig, a run without fullSync after a pattern change only extracts new raw
// rows, so existing runs and jobs keep the type/environment of the old pattern.

// TestGithubRunExtractorPatternChange checks that a changed production pattern re-extracts
// all runs in a run without fullSync.
func TestGithubRunExtractorPatternChange(t *testing.T) {
	var github impl.Github
	dataflowTester := e2ehelper.NewDataFlowTester(t, "github", github)

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&models.GithubRun{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_github_api_runs.csv", "_raw_github_api_runs")

	for _, productionPattern := range []string{"master", "Fix_rm_redundancy_code"} {
		runSubtaskIncrementally(t, dataflowTester, tasks.ExtractRunsMeta, githubPatternTaskData("CodeQL", productionPattern))

		var runs []models.GithubRun
		require.NoError(t, dataflowTester.Dal.All(&runs))
		require.Len(t, runs, 35)
		for _, r := range runs {
			expected := ""
			if r.Name == productionPattern || r.HeadBranch == productionPattern {
				expected = devops.PRODUCTION
			}
			assert.Equal(t, expected, r.Environment, "run %d (%s on %s) with production pattern %q", r.ID, r.Name, r.HeadBranch, productionPattern)
		}
	}
}

// TestGithubJobExtractorPatternChange checks that a changed production pattern re-extracts
// all jobs in a run without fullSync.
func TestGithubJobExtractorPatternChange(t *testing.T) {
	var github impl.Github
	dataflowTester := e2ehelper.NewDataFlowTester(t, "github", github)

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&models.GithubJob{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_github_api_jobs.csv", "_raw_github_api_jobs")

	for _, productionPattern := range []string{"deploywindows", "deployubuntu"} {
		runSubtaskIncrementally(t, dataflowTester, tasks.ExtractJobsMeta, githubPatternTaskData("deploy", productionPattern))

		var jobs []models.GithubJob
		require.NoError(t, dataflowTester.Dal.All(&jobs))
		require.Len(t, jobs, 35)
		for _, j := range jobs {
			expected := ""
			if j.Name == productionPattern {
				expected = devops.PRODUCTION
			}
			assert.Equal(t, expected, j.Environment, "job %d (%s) with production pattern %q", j.ID, j.Name, productionPattern)
		}
	}
}

func githubPatternTaskData(deploymentPattern, productionPattern string) *tasks.GithubTaskData {
	regexEnricher := helper.NewRegexEnricher()
	_ = regexEnricher.TryAdd(devops.DEPLOYMENT, deploymentPattern)
	_ = regexEnricher.TryAdd(devops.PRODUCTION, productionPattern)
	return &tasks.GithubTaskData{
		Options: &tasks.GithubOptions{
			ConnectionId: 1,
			Name:         "panjf2000/ants",
			GithubId:     134018330,
		},
		RegexEnricher: regexEnricher,
	}
}
