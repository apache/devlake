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

// Without gitextractor a project has no commits at all. Its deployments keep the diff they always had, the deployed
// commit alone, until a repo is cloned.
func TestDeploymentCommitDiffProjectWithoutCommits(t *testing.T) {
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
	// only another project has cloned commits
	create(
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "cicd_scopes", RowId: "cicd"},
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "repos", RowId: "repo"},
		&crossdomain.ProjectMapping{ProjectName: "project2", Table: "repos", RowId: "repo2"},
		deployment("1", "", "first"), deployment("2", "1", "second"),
		&code.RepoCommit{RepoId: "repo2", CommitSha: "elsewhere"},
	)
	run := func() []string {
		t.Helper()
		taskData := &tasks.RefdiffTaskData{Options: &models.RefdiffOptions{ProjectName: "project1"}}
		dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
		shas := []string{}
		require.Nil(t, db.Pluck("commit_sha", &shas, dal.From(&code.CommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", "second", "first")))
		sort.Strings(shas)
		return shas
	}

	assert.Equal(t, []string{"second"}, run())
	assert.Equal(t, []string{"second"}, run(), "a second run stores it once")
	finished, err := db.Count(dal.From(&models.FinishedCommitsDiff{}))
	require.Nil(t, err)
	assert.Zero(t, finished, "the repo may still be cloned")

	create(
		&code.RepoCommit{RepoId: "repo", CommitSha: "first"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "between"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "second"},
		&code.CommitParent{CommitSha: "between", ParentCommitSha: "first"},
		&code.CommitParent{CommitSha: "second", ParentCommitSha: "between"},
	)
	assert.Equal(t, []string{"between", "second"}, run(), "then the diff is exact")
	finished, err = db.Count(dal.From(&models.FinishedCommitsDiff{}), dal.Where("new_commit_sha = ?", "second"))
	require.Nil(t, err)
	assert.EqualValues(t, 1, finished)
}

// A commit that is still missing a week after its deployment, while a later one is there, will never be cloned. Its
// deployment and the next one are finished without it, so they do not wait in every run.
func TestDeploymentCommitDiffCommitLost(t *testing.T) {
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
	deployment := func(id, prev, sha string, daysAgo int) *devops.CicdDeploymentCommit {
		return &devops.CicdDeploymentCommit{
			DomainEntity: domainlayer.DomainEntity{Id: id}, CicdScopeId: "cicd", CommitSha: sha,
			Result: devops.RESULT_SUCCESS, PrevSuccessDeploymentCommitId: prev,
			TaskDatesInfo: devops.TaskDatesInfo{CreatedDate: time.Now().UTC().AddDate(0, 0, -daysAgo)},
		}
	}
	// base <- kept <- new, "gone" was deployed between base and new; "late" was deployed two days ago, "last" yesterday
	create(
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "cicd_scopes", RowId: "cicd"},
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "repos", RowId: "repo"},
		deployment("1", "", "base", 30), deployment("2", "1", "gone", 20), deployment("3", "2", "new", 10),
		deployment("4", "3", "late", 2), deployment("5", "4", "last", 1),
		&code.RepoCommit{RepoId: "repo", CommitSha: "base"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "kept"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "new"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "last"},
		&code.CommitParent{CommitSha: "kept", ParentCommitSha: "base"},
		&code.CommitParent{CommitSha: "new", ParentCommitSha: "kept"},
		&code.CommitParent{CommitSha: "last", ParentCommitSha: "new"},
	)
	taskData := &tasks.RefdiffTaskData{Options: &models.RefdiffOptions{ProjectName: "project1"}}
	dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
	diff := func(newSha, oldSha string) []string {
		t.Helper()
		shas := []string{}
		require.Nil(t, db.Pluck("commit_sha", &shas, dal.From(&code.CommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", newSha, oldSha)))
		sort.Strings(shas)
		return shas
	}
	finished := func(newSha, oldSha string) int64 {
		t.Helper()
		count, err := db.Count(dal.From(&models.FinishedCommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", newSha, oldSha))
		require.Nil(t, err)
		return count
	}

	assert.Equal(t, []string{"gone"}, diff("gone", "base"), "only the deployed commit is known")
	assert.EqualValues(t, 1, finished("gone", "base"))
	assert.Equal(t, []string{"kept", "new"}, diff("new", "gone"), "compared with the nearest deployment whose commit is there")
	assert.EqualValues(t, 1, finished("new", "gone"))

	assert.Empty(t, diff("late", "new"), "a commit missing for less than a week may still come")
	assert.Zero(t, finished("late", "new"))
	assert.Equal(t, []string{"last"}, diff("last", "late"))
	assert.Zero(t, finished("last", "late"))
}

// After the history of a repository was replaced, no earlier deployment has its commit. The first deployment after that
// is the first one with any of the new commits, so it gets them all, and it is finished.
func TestDeploymentCommitDiffNoBaseLeft(t *testing.T) {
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
	deployment := func(scope, id, prev, sha string, daysAgo int) *devops.CicdDeploymentCommit {
		return &devops.CicdDeploymentCommit{
			DomainEntity: domainlayer.DomainEntity{Id: id}, CicdScopeId: scope, CommitSha: sha,
			Result: devops.RESULT_SUCCESS, PrevSuccessDeploymentCommitId: prev,
			TaskDatesInfo: devops.TaskDatesInfo{CreatedDate: time.Now().UTC().AddDate(0, 0, -daysAgo)},
		}
	}
	// root <- new <- next is the new history; in the other repo the replaced commit was deployed two days ago
	create(
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "cicd_scopes", RowId: "cicd"},
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "cicd_scopes", RowId: "cicd2"},
		&crossdomain.ProjectMapping{ProjectName: "project1", Table: "repos", RowId: "repo"},
		deployment("cicd", "1", "", "gone1", 30), deployment("cicd", "2", "1", "gone2", 20),
		deployment("cicd", "3", "2", "new", 10), deployment("cicd", "4", "3", "next", 5),
		deployment("cicd2", "5", "", "recent", 2), deployment("cicd2", "6", "5", "other", 1),
		&code.RepoCommit{RepoId: "repo", CommitSha: "root"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "new"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "next"},
		&code.RepoCommit{RepoId: "repo", CommitSha: "other"},
		&code.CommitParent{CommitSha: "new", ParentCommitSha: "root"},
		&code.CommitParent{CommitSha: "next", ParentCommitSha: "new"},
		&code.CommitParent{CommitSha: "other", ParentCommitSha: "root"},
	)
	taskData := &tasks.RefdiffTaskData{Options: &models.RefdiffOptions{ProjectName: "project1"}}
	dataflowTester.Subtask(tasks.CalculateDeploymentCommitsDiffMeta, taskData)
	diff := func(newSha, oldSha string) []string {
		t.Helper()
		shas := []string{}
		require.Nil(t, db.Pluck("commit_sha", &shas, dal.From(&code.CommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", newSha, oldSha)))
		sort.Strings(shas)
		return shas
	}
	finished := func(newSha, oldSha string) int64 {
		t.Helper()
		count, err := db.Count(dal.From(&models.FinishedCommitsDiff{}),
			dal.Where("new_commit_sha = ? AND old_commit_sha = ?", newSha, oldSha))
		require.Nil(t, err)
		return count
	}

	assert.Equal(t, []string{"new", "root"}, diff("new", "gone2"), "no deployment had these commits before")
	assert.EqualValues(t, 1, finished("new", "gone2"))
	assert.Equal(t, []string{"next"}, diff("next", "new"), "the next one is exact")
	assert.EqualValues(t, 1, finished("next", "new"))

	assert.Empty(t, diff("other", "recent"), "the previous commit may still come")
	assert.Zero(t, finished("other", "recent"))
}
