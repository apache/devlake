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
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/plugins/gitextractor/impl"
	"github.com/apache/devlake/plugins/gitextractor/models"
	"github.com/apache/devlake/plugins/gitextractor/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const repoId = "test:repo:1"

type origin struct {
	t   *testing.T
	dir string
}

func (o origin) git(age time.Duration, args ...string) string {
	o.t.Helper()
	date := time.Now().Add(-age).UTC().Format(time.RFC3339)
	cmd := exec.Command("git", args...)
	cmd.Dir = o.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_AUTHOR_DATE="+date,
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com", "GIT_COMMITTER_DATE="+date)
	output, err := cmd.CombinedOutput()
	require.NoError(o.t, err, "git %v: %s", args, output)
	return strings.TrimSpace(string(output))
}

// commit adds a commit with that age to the current branch and returns its sha.
func (o origin) commit(age time.Duration, name string) string {
	o.t.Helper()
	require.NoError(o.t, os.WriteFile(filepath.Join(o.dir, name), []byte(name+"\n"), 0o644))
	o.git(age, "add", "-A")
	o.git(age, "commit", "-q", "-m", name)
	return o.git(0, "rev-parse", "HEAD")
}

func TestIncrementalRuns(t *testing.T) {
	t.Run("shallow clone", func(t *testing.T) { testIncrementalRuns(t, false) })
	t.Run("data source without shallow clone", func(t *testing.T) { testIncrementalRuns(t, true) })
}

func testIncrementalRuns(t *testing.T, noShallowClone bool) {
	const day = 24 * time.Hour
	var gitextractor impl.GitExtractor
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitextractor", gitextractor)
	db := dataflowTester.Dal
	basicRes := runner.CreateBasicRes(dataflowTester.Cfg, dataflowTester.Log, dataflowTester.Db)
	for _, table := range []dal.Tabler{
		&code.Commit{}, &code.RepoCommit{}, &code.CommitParent{}, &code.Ref{}, &code.CommitFile{}, &crossdomain.Account{},
		&coremodels.SubtaskState{}, &models.RepoState{},
	} {
		dataflowTester.FlushTabler(table)
	}

	repo := origin{t, t.TempDir()}
	repo.git(0, "init", "-q", "-b", "main")
	tooOld := repo.commit(60*day, "too-old")
	repo.commit(50*day, "old")
	timeAfter := time.Now().Add(-40 * day).Truncate(time.Second)
	first := repo.commit(20*day, "first")
	repo.git(0, "tag", "v1")
	repo.git(0, "checkout", "-q", "-b", "feature")
	feature := repo.commit(10*day, "feature")
	repo.git(0, "checkout", "-q", "main")

	// run runs the plugin like a pipeline does and tells whether it skipped the repo
	run := func(disabled ...string) (skipped bool) {
		t.Helper()
		enabled := map[string]bool{}
		for _, subtask := range gitextractor.SubTaskMetas() {
			enabled[subtask.Name] = subtask.EnabledByDefault
		}
		for _, name := range disabled {
			enabled[name] = false
		}
		taskCtx := contextimpl.NewDefaultTaskContext(context.Background(), basicRes, "gitextractor", enabled, nil)
		taskCtx.SetSyncPolicy(&coremodels.SyncPolicy{TimeAfter: &timeAfter})
		data, err := gitextractor.PrepareTaskData(taskCtx, map[string]any{
			"repoId": repoId, "url": "file://" + repo.dir, "noShallowClone": noShallowClone,
		})
		require.Nil(t, err)
		taskCtx.SetData(data)
		defer func() { _ = gitextractor.Close(taskCtx) }()
		for _, subtask := range gitextractor.SubTaskMetas() {
			subtaskCtx, err := taskCtx.SubTaskContext(subtask.Name)
			require.Nil(t, err)
			if subtaskCtx != nil {
				require.Nil(t, subtask.EntryPoint(subtaskCtx), subtask.Name)
			}
		}
		return data.(*parser.GitExtractorTaskData).SkipAllSubtasks
	}
	pluck := func(column string, clauses ...dal.Clause) []string {
		t.Helper()
		var values []string
		require.Nil(t, db.Pluck(column, &values, clauses...))
		sort.Strings(values)
		return values
	}
	hasCommit := func(sha string) bool {
		return len(pluck("commit_sha", dal.From(&code.RepoCommit{}), dal.Where("repo_id = ? AND commit_sha = ?", repoId, sha))) == 1
	}
	refs := func() string {
		var names []string
		for _, name := range pluck("name", dal.From(&code.Ref{}), dal.Where("repo_id = ?", repoId)) {
			names = append(names, strings.TrimPrefix(name, "origin/"))
		}
		sort.Strings(names)
		return strings.Join(names, " ")
	}

	assert.False(t, run())
	assert.True(t, hasCommit(first))
	assert.True(t, hasCommit(feature))
	assert.False(t, hasCommit(tooOld), "commits from before timeAfter stay out")
	assert.True(t, run(), "nothing changed")

	repo.git(0, "checkout", "-q", "-b", "late", first)
	late := repo.commit(5*day, "late") + " " + repo.commit(4*day, "later") + " " + repo.commit(3*day, "latest")
	assert.False(t, run())
	parent := first
	for _, sha := range strings.Fields(late) {
		assert.True(t, hasCommit(sha), "a commit made before the last run and pushed after it is found")
		assert.Equal(t, []string{parent}, pluck("parent_commit_sha", dal.From(&code.CommitParent{}), dal.Where("commit_sha = ?", sha)))
		parent = sha
	}
	var stat code.Commit
	require.Nil(t, db.First(&stat, dal.Where("sha = ?", parent)))
	assert.Equal(t, 1, stat.Additions, "line counts are against the parent, not the whole tree")
	assert.True(t, run())

	repo.git(0, "checkout", "-q", "main")
	repo.git(0, "branch", "-D", "feature")
	assert.Equal(t, "feature late main refs/tags/v1", refs(), "each branch once")
	assert.False(t, run(), "a deleted branch is a change")
	assert.NotContains(t, refs(), "feature")
	assert.True(t, hasCommit(feature), "its commits stay")

	repo.git(0, "tag", "-d", "v1")
	repo.git(0, "tag", "v2", first)
	assert.False(t, run(), "so is a tag")
	assert.NotContains(t, refs(), "refs/tags/v1")
	assert.Contains(t, refs(), "refs/tags/v2")

	repo.git(0, "checkout", "-q", "-B", "late", first)
	rewritten := repo.commit(6*day, "rewritten")
	assert.False(t, run(), "a force push to an older commit is a change")
	assert.True(t, hasCommit(rewritten))
	assert.False(t, hasCommit(tooOld), "commits from before timeAfter still stay out")

	repo.git(0, "checkout", "-q", "main")
	assert.False(t, run(), "so is another default branch")

	stored := repo.commit(time.Minute, "store-fails")
	require.Nil(t, db.Exec("DROP TABLE commit_parents"))
	run() // the last batch is written, and fails, when the plugin closes
	dataflowTester.FlushTabler(&code.CommitParent{})
	assert.False(t, run(), "a run that could not store everything is not remembered")
	assert.True(t, hasCommit(stored))
	assert.Len(t, pluck("parent_commit_sha", dal.From(&code.CommitParent{}), dal.Where("commit_sha = ?", stored)), 1,
		"a commit the failed run stored without its parent is completed")

	assert.True(t, run())
	require.Nil(t, db.Delete(&code.Ref{}, dal.Where("repo_id = ?", repoId)))
	assert.False(t, run(), "deleted data is collected again")

	repo.commit(time.Minute, "without-tags")
	assert.False(t, run("Collect Tags"))
	assert.True(t, run("Collect Tags"), "a step that is off does not keep the repo from being skipped")
}
