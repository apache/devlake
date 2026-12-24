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
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/refdiff/impl"
	"github.com/apache/devlake/plugins/refdiff/models"
	"github.com/apache/devlake/plugins/refdiff/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The commit of the previous deployment may never be cloned, because a force push removed it. The next deployment must
// not wait for it, and must not get the whole history either.
func TestDeploymentCommitDiffPreviousCommitGone(t *testing.T) {
	dataflowTester := e2ehelper.NewDataFlowTester(t, "refdiff", impl.RefDiff{})
	db := dataflowTester.Dal
	for _, table := range []dal.Tabler{
		&crossdomain.ProjectMapping{}, &devops.CicdDeploymentCommit{}, &code.RepoCommit{}, &code.CommitParent{},
		&code.CommitsDiff{}, &models.FinishedCommitsDiff{},
	} {
		dataflowTester.FlushTabler(table)
	}
	create := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			require.Nil(t, db.Create(row))
		}
	}
	deployment := func(id, prev, sha string) *devops.CicdDeploymentCommit {
		return &devops.CicdDeploymentCommit{
			DomainEntity: domainlayer.DomainEntity{Id: id}, CicdScopeId: "cicd", CommitSha: sha,
			Result: devops.RESULT_SUCCESS, PrevSuccessDeploymentCommitId: prev,
			TaskDatesInfo: devops.TaskDatesInfo{CreatedDate: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)},
		}
	}
	// base <- kept <- gone was deployed first, then a force push replaced gone: base <- kept <- new
	// "elsewhere" was also deployed from here, but only a repo of another project has it
	create(
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "cicd_scopes", RowId: "cicd"},
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "repos", RowId: "repo"},
		&crossdomain.ProjectMapping{ProjectName: "project2", Table: "repos", RowId: "repo2"},
		deployment("1", "", "base"), deployment("2", "1", "elsewhere"), deployment("3", "2", "gone"), deployment("4", "3", "new"),
		&code.RepoCommit{RepoId: "repo", CommitSha: "old"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "base"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "kept"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "new"},
		&code.RepoCommit{RepoId: "repo2", CommitSha: "elsewhere"},
		&code.CommitParent{CommitSha: "base", ParentCommitSha: "old"},
		&code.CommitParent{CommitSha: "kept", ParentCommitSha: "base"},
		&code.CommitParent{CommitSha: "new", ParentCommitSha: "kept"},
	)
	diff := func(newSha, oldSha string) []string {
		t.Helper()
		taskData := &tasks.RefdiffTaskData{Options: &models.RefdiffOptions{ProjectName: "project1"}}
		dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
		shas := []string{}
		require.Nil(t, db.Pluck("commit_sha", &shas, dal.From(&code.CommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", newSha, oldSha)))
		sort.Strings(shas)
		return shas
	}
	finished := func(newSha string) int64 {
		t.Helper()
		count, err := db.Count(dal.From(&models.FinishedCommitsDiff{}), dal.Where("new_commit_sha = ?", newSha))
		require.Nil(t, err)
		return count
	}

	assert.Equal(t, []string{"kept", "new"}, diff("new", "gone"), "compared with the nearest deployment whose commit is there")
	assert.Zero(t, finished("new"), "and calculated again, the commit may still come")

	create(&code.RepoCommit{RepoId: "repo", CommitSha: "gone"}, &code.CommitParent{CommitSha: "gone", ParentCommitSha: "kept"})
	assert.Equal(t, []string{"new"}, diff("new", "gone"), "once it is there the diff is exact")
	assert.EqualValues(t, 1, finished("new"))
}
