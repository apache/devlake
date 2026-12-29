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

package parser

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/helpers/unithelper"
	mockdal "github.com/apache/devlake/mocks/core/dal"
	mockplugin "github.com/apache/devlake/mocks/core/plugin"
	gitmodels "github.com/apache/devlake/plugins/gitextractor/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// runGit runs git in the bare repository dir (if given) with a fixed identity
// (and date, if given), and returns its trimmed stdout.
func runGit(t *testing.T, dir, date string, args ...string) string {
	t.Helper()
	if dir != "" {
		args = append([]string{"--git-dir=" + dir}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=DevLake Test", "GIT_AUTHOR_EMAIL=test@devlake.apache.org",
		"GIT_COMMITTER_NAME=DevLake Test", "GIT_COMMITTER_EMAIL=test@devlake.apache.org",
	)
	if date != "" {
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	}
	output, err := cmd.Output()
	var stderr []byte
	if exitErr, ok := err.(*exec.ExitError); ok {
		stderr = exitErr.Stderr
	}
	require.NoError(t, err, "git %v: %s", args, stderr)
	return strings.TrimSpace(string(output))
}

// buildMergeBoundaryRepo creates a bare repo with the history from issue #9189:
//
//	R ---- Q ---- P ---- M   main
//	 \                  /
//	  F ---------------+     feature
//
// The previous incremental run started at 12:00, after F (10:00) and before
// Q (13:00), P (14:00) and M (16:00).
func buildMergeBoundaryRepo(t *testing.T) (dir string, commits map[string]string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "origin.git")
	require.NoError(t, os.Mkdir(dir, 0o755))
	runGit(t, dir, "", "init", "-q", "--bare")
	runGit(t, dir, "", "symbolic-ref", "HEAD", "refs/heads/main")
	tree := runGit(t, dir, "", "mktree")
	commit := func(date, message string, parents ...string) string {
		args := []string{"commit-tree", tree, "-m", message}
		for _, parent := range parents {
			args = append(args, "-p", parent)
		}
		return runGit(t, dir, date, args...)
	}
	commits = map[string]string{}
	commits["R"] = commit("2024-01-01T00:00:00Z", "R")
	commits["F"] = commit("2024-01-02T10:00:00Z", "F", commits["R"])
	commits["Q"] = commit("2024-01-02T13:00:00Z", "Q", commits["R"])
	commits["P"] = commit("2024-01-02T14:00:00Z", "P", commits["Q"])
	commits["M"] = commit("2024-01-02T16:00:00Z", "M", commits["P"], commits["F"])
	runGit(t, dir, "", "update-ref", "refs/heads/main", commits["M"])
	runGit(t, dir, "", "update-ref", "refs/heads/feature", commits["F"])
	return dir, commits
}

func newTestCloner(t *testing.T, remoteDir string, since time.Time) *GitcliCloner {
	t.Helper()
	ctx := new(mockplugin.SubTaskContext)
	ctx.On("GetContext").Return(context.Background())
	return &GitcliCloner{
		ctx:       ctx,
		taskData:  &GitExtractorTaskData{Options: &GitExtractorOptions{}},
		logger:    unithelper.DummyLogger(),
		since:     &since,
		remoteUrl: "file://" + remoteDir,
		localDir:  filepath.Join(t.TempDir(), "clone.git"),
	}
}

func TestSSHProxyCommand(t *testing.T) {
	for _, tc := range []struct {
		name  string
		proxy string
		want  string
	}{
		{"DNS host", "http://proxy.example.com:3128", "GIT_SSH_COMMAND=ssh -o 'ProxyCommand=corkscrew proxy.example.com 3128 %h %p'"},
		{"internal hostname", "http://proxy-service:8080/", "GIT_SSH_COMMAND=ssh -o 'ProxyCommand=corkscrew proxy-service 8080 %h %p'"},
		{"IPv6", "http://[::1]:3128", "GIT_SSH_COMMAND=ssh -o 'ProxyCommand=corkscrew ::1 3128 %h %p'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloner := newTestCloner(t, "", time.Now())
			cloner.remoteUrl = "ssh://git@example.com/repo.git"
			skip := false
			cloner.taskData.Options.SkipCommitStat = &skip
			cloner.taskData.Options.Proxy = tc.proxy
			require.NoError(t, cloner.prepareSync())
			assert.Contains(t, cloner.syncEnvs, tc.want)
			// Git's shell must hand ssh one intact -o option.
			command := strings.TrimPrefix(tc.want, "GIT_SSH_COMMAND=")
			cmd := exec.Command("sh", "-c", `ssh() { test "$#" -eq 2 && test "$1" = -o && test "$2" = "$EXPECTED"; }; `+command)
			cmd.Env = append(os.Environ(), "EXPECTED="+strings.TrimSuffix(strings.SplitN(command, " '", 2)[1], "'"))
			require.NoError(t, cmd.Run())
		})
	}
}

func TestSSHProxyCommandRejectsUnsafeOrMalformedURLs(t *testing.T) {
	for _, proxy := range []string{
		"http://$(id):3128",
		"http://proxy\";id;\".example:3128",
		"http://proxy:$(id)",
		"http://proxy:3128;id",
		"http://proxy:3128/;id",
		"http://proxy:3128?command=id",
		"http://proxy:3128?",
		"http://proxy:3128#",
		"http://user:pass@proxy:3128",
		"http://proxy",
		"http://:3128",
		"http://proxy:0",
		"http://proxy:65536",
		"http://proxy:abc",
		"http://-proxy:3128",
		"http://proxy..example:3128",
		"http://proxy_service:3128",
		"http://proxy.example.com.:3128",
		"proxy:3128",
	} {
		t.Run(proxy, func(t *testing.T) {
			cloner := newTestCloner(t, "", time.Now())
			cloner.remoteUrl = "ssh://git@example.com/repo.git"
			skip := false
			cloner.taskData.Options.SkipCommitStat = &skip
			cloner.taskData.Options.Proxy = proxy
			require.Error(t, cloner.prepareSync())
			assert.Empty(t, cloner.syncEnvs)
		})
	}
}

func TestShellQuoteSSHKeyPath(t *testing.T) {
	// TMPDIR is configurable and its path is also interpolated into GIT_SSH_COMMAND.
	path := "/tmp/key dir'$(id)/pk"
	assert.Equal(t, `'/tmp/key dir'\''$(id)/pk'`, shellQuote(path))
	cmd := exec.Command("sh", "-c", "set -- "+shellQuote(path)+"; test \"$#\" -eq 1 && test \"$1\" = \"$EXPECTED\"")
	cmd.Env = append(os.Environ(), "EXPECTED="+path)
	require.NoError(t, cmd.Run())
}

func hasObject(dir, sha string) bool {
	cmd := exec.Command("git", "--git-dir="+dir, "cat-file", "-e", sha)
	cmd.Dir = dir
	return cmd.Run() == nil
}

func TestIncrementalCloneKeepsCommitsBehindMergeBoundary(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin, commits := buildMergeBoundaryRepo(t)
	cloner := newTestCloner(t, origin, time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC))

	require.NoError(t, cloner.CloneRepo())

	// Q, P and M are newer than since. Each must be fetched together with its
	// first parent, otherwise CollectCommits skips it and no later run collects it.
	for _, name := range []string{"Q", "P", "M"} {
		assert.True(t, hasObject(cloner.localDir, commits[name]), "%s should be fetched", name)
	}
	assert.True(t, hasObject(cloner.localDir, commits["R"]), "R, the first parent of Q, should be fetched")
	newest, err := cloner.newestShallowCommitTime()
	require.NoError(t, err)
	assert.True(t, newest.Before(*cloner.since), "shallow boundary %s should be older than since", newest)
}

func TestFullCloneSavesSubtaskState(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin, _ := buildMergeBoundaryRepo(t)
	cloner := newTestCloner(t, origin, time.Now())
	cloner.since = nil

	db := new(mockdal.Dal)
	db.On("First", mock.Anything, mock.Anything).Return(nil).Once()
	var digests []string
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.RepoState"), mock.Anything).Return(nil).Run(func(args mock.Arguments) {
		digests = append(digests, args.Get(0).(*gitmodels.RepoState).RefsDigest)
	}).Twice()
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.SubtaskState"), mock.Anything).Return(nil).Once()
	taskCtx := new(mockplugin.TaskContext)
	taskCtx.On("SyncPolicy").Return(&models.SyncPolicy{})
	taskCtx.On("GetName").Return("gitextractor")
	subtaskCtx := new(mockplugin.SubTaskContext)
	subtaskCtx.On("TaskContext").Return(taskCtx)
	subtaskCtx.On("GetName").Return("Clone Repo")
	subtaskCtx.On("GetDal").Return(db)
	stateManager, err := api.NewSubtaskStateManager(&api.SubtaskCommonArgs{
		SubTaskContext: subtaskCtx,
		Params:         "test",
	})
	require.NoError(t, err)
	cloner.stateManager = stateManager
	cloner.ctx.(*mockplugin.SubTaskContext).On("GetDal").Return(db)
	cloner.refsDigest = "digest"

	require.NoError(t, cloner.CloneRepo())
	require.NoError(t, cloner.CloseRepo())
	assert.Equal(t, []string{"", "digest"}, digests, "a run counts as unfinished until everything is stored")
	db.AssertExpectations(t)
}

// git fetch may start `git maintenance run --auto` / `git gc --auto` in the
// background. That repacks the repo while the collector is reading it, so
// temporary pack files (.tmp-<pid>-pack-*.idx) vanish under its feet and the
// collection fails with "could not find ... to open".
func TestCloneDoesNotStartAutoMaintenance(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin, _ := buildMergeBoundaryRepo(t)
	cloner := newTestCloner(t, origin, time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC))
	skipCommitStat := false
	cloner.taskData.Options.SkipCommitStat = &skipCommitStat
	require.NoError(t, cloner.prepareSync())
	traceFile := filepath.Join(t.TempDir(), "git-trace.log")
	t.Setenv("GIT_TRACE", traceFile)

	require.NoError(t, cloner.CloneRepo())

	trace, e := os.ReadFile(traceFile)
	require.NoError(t, e)
	require.Contains(t, string(trace), "fetch", "the incremental clone should run git fetch")
	for _, line := range strings.Split(string(trace), "\n") {
		if strings.Contains(line, "run_command:") {
			assert.NotContains(t, line, "maintenance run", "git must not start automatic maintenance")
			assert.NotContains(t, line, "gc --auto", "git must not start automatic gc")
		}
	}
}

func TestNewestShallowCommitTimeIgnoresMissingCommits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin, commits := buildMergeBoundaryRepo(t)
	cloner := newTestCloner(t, origin, time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC))
	runGit(t, "", "", "clone", "-q", "--bare", "--depth=1", cloner.remoteUrl, cloner.localDir)

	// a depth=1 clone of main leaves only M on the boundary
	newest, err := cloner.newestShallowCommitTime()
	require.NoError(t, err)
	assert.Equal(t, time.Date(2024, 1, 2, 16, 0, 0, 0, time.UTC), newest.UTC())

	// git may list a boundary commit it did not fetch; it must not fail the lookup
	shallowFile := filepath.Join(cloner.localDir, "shallow")
	shallow, e := os.ReadFile(shallowFile)
	require.NoError(t, e)
	require.NoError(t, os.WriteFile(shallowFile, append(shallow, commits["P"]+"\n"...), 0o644))
	require.False(t, hasObject(cloner.localDir, commits["P"]))
	newest, err = cloner.newestShallowCommitTime()
	require.NoError(t, err)
	assert.Equal(t, time.Date(2024, 1, 2, 16, 0, 0, 0, time.UTC), newest.UTC())

	// a full clone has no shallow file
	require.NoError(t, os.Remove(shallowFile))
	newest, err = cloner.newestShallowCommitTime()
	require.NoError(t, err)
	assert.True(t, newest.IsZero())
}

// safe.bareRepository=explicit (git 2.38+) makes git refuse to use a bare
// repository found from the working directory. Hardened hosts and some CI
// runners set it; the cloner and the collector must still work on bare clones.
func TestCloneAndCollectWithSafeBareRepositoryExplicit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	origin, commits := buildMergeBoundaryRepo(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "safe.bareRepository")
	t.Setenv("GIT_CONFIG_VALUE_0", "explicit")
	cloner := newTestCloner(t, origin, time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC))

	require.NoError(t, cloner.CloneRepo())
	assert.True(t, hasObject(cloner.localDir, commits["M"]))

	collector, err := NewGitcliRepoCollector(cloner.localDir, "test-repo", nil, unithelper.DummyLogger())
	require.Nil(t, err)
	branches, e := collector.CountBranches(context.Background())
	require.NoError(t, e)
	assert.Positive(t, branches)
}
