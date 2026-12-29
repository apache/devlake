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
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/log"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/gitextractor/models"
	giturls "github.com/chainguard-dev/git-urls"
	"github.com/go-playground/validator/v10"
)

var _ RepoCloner = (*GitcliCloner)(nil)
var ErrNoData = errors.NotModified.New("No data to be collected")
var sshProxyValidator = validator.New()

// maxExtraDeepenRounds caps the extra deepen rounds in deepenUntilSince. The
// depth doubles every round, so up to 1023 extra generations are covered.
const maxExtraDeepenRounds = 10

// dbBatchSize bounds the number of parameters of one query.
const dbBatchSize = 500

// CloneRepoConfig is the configuration for the CloneRepo method
// the subtask should run in Full Sync mode whenever the configuration is changed
type CloneRepoConfig struct {
	SkipCommitStat  *bool
	SkipCommitFiles *bool
	NoShallowClone  bool
}

type GitcliCloner struct {
	ctx              plugin.SubTaskContext
	taskData         *GitExtractorTaskData
	logger           log.Logger
	stateManager     *api.SubtaskStateManager
	since            *time.Time
	refsDigest       string
	lastRunComplete  bool
	intermediaryDir  string
	remoteUrl        string
	localDir         string
	success          bool
	syncEnvs         []string
	syncArgs         []string
	globalConfigArgs []string
}

func NewGitcliCloner(ctx plugin.SubTaskContext, localDir string) (*GitcliCloner, errors.Error) {
	taskData := ctx.GetData().(*GitExtractorTaskData)
	stateManager := errors.Must1(api.NewSubtaskStateManager(&api.SubtaskCommonArgs{
		SubTaskContext: ctx,
		Params:         taskData.Options.GitExtractorApiParams,
		SubtaskConfig: CloneRepoConfig{
			SkipCommitStat:  taskData.Options.SkipCommitStat,
			SkipCommitFiles: taskData.Options.SkipCommitFiles,
			NoShallowClone:  taskData.Options.NoShallowClone,
		},
	}))

	cloner := &GitcliCloner{
		ctx:          ctx,
		taskData:     taskData,
		logger:       ctx.GetLogger().Nested("gitcli"),
		stateManager: stateManager,
		since:        stateManager.GetSince(),
		remoteUrl:    taskData.Options.Url,
		localDir:     localDir,
		success:      false,
	}
	return cloner, cloner.prepareSync()
}

func (g *GitcliCloner) prepareSync() errors.Error {
	taskData := g.taskData
	// Disable automatic (detached) gc/maintenance after clone/fetch. Otherwise git may
	// repack the repo in the background while the collector is reading it, which
	// makes temporary pack files (.tmp-<pid>-pack-*.idx) vanish and the collection fail.
	g.globalConfigArgs = append(g.globalConfigArgs,
		"-c", "gc.auto=0",
		"-c", "gc.autoDetach=false",
		"-c", "maintenance.auto=false",
	)
	if *taskData.Options.SkipCommitStat {
		g.syncArgs = append(g.syncArgs, "--filter=blob:none")
	}
	remoteUrl, e := giturls.Parse(g.remoteUrl)
	if e != nil {
		return errors.Convert(e)
	}
	// support proxy and http auth
	if remoteUrl.Scheme == "http" || remoteUrl.Scheme == "https" {
		g.globalConfigArgs = append(g.globalConfigArgs, "-c", "credential.helper=")
		if remoteUrl.User != nil {
			password, ok := remoteUrl.User.Password()
			if ok && password != "" {
				username := remoteUrl.User.Username()
				auth := base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", username, password)))
				g.globalConfigArgs = append(g.globalConfigArgs, "-c", fmt.Sprintf("http.extraHeader=Authorization: Basic %s", auth))
			}
		}
		if taskData.Options.Proxy != "" {
			g.syncEnvs = append(g.syncEnvs, fmt.Sprintf("HTTPS_PROXY=%s", taskData.Options.Proxy))
		}
		if remoteUrl.Scheme == "https" && g.ctx.GetConfigReader().GetBool("IN_SECURE_SKIP_VERIFY") {
			g.syncEnvs = append(g.syncEnvs, "GIT_SSL_NO_VERIFY=true")
		}
	} else if remoteUrl.Scheme == "ssh" {
		var sshCmdArgs []string
		if taskData.Options.Proxy != "" {
			host, port, e := sshProxyAddress(taskData.Options.Proxy)
			if e != nil {
				return errors.BadInput.Wrap(e, "invalid SSH proxy URL")
			}
			// Git runs GIT_SSH_COMMAND through a shell, and ssh runs ProxyCommand
			// through another shell. Validate host/port before either shell sees them.
			sshCmdArgs = append(sshCmdArgs, "-o", shellQuote(fmt.Sprintf("ProxyCommand=corkscrew %s %s %%h %%p", host, port)))
		}
		// support private key
		if taskData.Options.PrivateKey != "" {
			// Create a restricted temp directory so the key file is protected from the moment of creation (CWE-367, CWE-732)
			pkDir, err := os.MkdirTemp("", "gitext-pk-")
			if err != nil {
				g.logger.Error(err, "create temp private key dir error")
				return errors.Default.New("failed to handle the private key")
			}
			defer os.RemoveAll(pkDir)
			pkFilePath := path.Join(pkDir, "pk")
			pkFile, err := os.OpenFile(pkFilePath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
			if err != nil {
				g.logger.Error(err, "create private key file error")
				return errors.Default.New("failed to handle the private key")
			}
			if _, e := pkFile.WriteString(taskData.Options.PrivateKey + "\n"); e != nil {
				g.logger.Error(e, "write private key file error")
				return errors.Default.New("failed to write the private key")
			}
			pkFile.Close()

			if taskData.Options.Passphrase != "" {
				// Pass passphrase via stdin to avoid exposure in /proc/<pid>/cmdline (CWE-214)
				pp := exec.CommandContext(
					g.ctx.GetContext(),
					"ssh-keygen", "-p",
					"-N", "",
					"-f", pkFilePath,
				)
				pp.Stdin = strings.NewReader(taskData.Options.Passphrase + "\n")
				if _, pperr := pp.CombinedOutput(); pperr != nil {
					g.logger.Error(pperr, "change private key passphrase error")
					return errors.Default.New("failed to decrypt the private key")
				}
			}
			sshCmdArgs = append(sshCmdArgs, fmt.Sprintf("-i %s -o StrictHostKeyChecking=no", shellQuote(pkFilePath)))
		}
		if len(sshCmdArgs) > 0 {
			g.syncEnvs = append(g.syncEnvs, fmt.Sprintf("GIT_SSH_COMMAND=ssh %s", strings.Join(sshCmdArgs, " ")))
		}
	}
	return nil
}

// sshProxyAddress accepts only host and port values that can safely be passed
// as individual arguments to corkscrew's shell-based ProxyCommand.
func sshProxyAddress(raw string) (string, string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(raw, "#") || u.Opaque != "" {
		return "", "", fmt.Errorf("proxy must be an HTTP(S) URL with only a host and port")
	}
	host, port := u.Hostname(), u.Port()
	if host == "" || port == "" {
		return "", "", fmt.Errorf("proxy host and port are required")
	}
	// url.Parse does not validate DNS names. Validate both possible host
	// forms before inserting the address into ssh's shell-based ProxyCommand.
	if err := sshProxyValidator.Var(host, "hostname_rfc1123|ip"); err != nil {
		return "", "", fmt.Errorf("invalid proxy host: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", "", fmt.Errorf("invalid proxy port: %w", err)
	}
	if err := sshProxyValidator.Var(n, "port"); err != nil {
		return "", "", fmt.Errorf("invalid proxy port: %w", err)
	}
	return host, port, nil
}

// shellQuote keeps the generated SSH arguments intact when Git parses
// GIT_SSH_COMMAND (including when TMPDIR contains spaces or shell syntax).
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (g *GitcliCloner) IsIncremental() bool {
	if g != nil && g.stateManager != nil {
		if g.stateManager.GetSince() != nil {
			return true
		}
		return g.stateManager.IsIncremental()
	}

	return false
}

// Unchanged tells whether every branch and tag is where the last complete run found it, so there is nothing to clone.
func (g *GitcliCloner) Unchanged() (bool, errors.Error) {
	output, err := g.gitOutputIn("", nil, "ls-remote", "--symref", g.remoteUrl, "HEAD", "refs/heads/*", "refs/tags/*")
	if err != nil {
		g.logger.Warn(err, "failed to list the remote branches and tags")
		return false, nil
	}
	g.refsDigest = digestRefs(output)
	if !g.hasPreviousRun() || g.refsDigest == "" {
		return false, nil
	}
	state := &models.RepoState{}
	err = g.ctx.GetDal().First(state, dal.Where("repo_id = ?", g.repoId()))
	if err != nil {
		if g.ctx.GetDal().IsErrorNotFound(err) {
			return false, nil
		}
		return false, err
	}
	g.lastRunComplete = state.RefsDigest != ""
	if state.RefsDigest != g.refsDigest {
		return false, nil
	}
	// the data of the scope may have been deleted since
	count, err := g.ctx.GetDal().Count(dal.From(&code.Ref{}), dal.Where("repo_id = ?", g.repoId()))
	return count > 0, err
}

// digestRefs returns a digest of the output of `git ls-remote`, or "" for a repository without branches and tags.
func digestRefs(output string) string {
	if !strings.Contains(output, "\trefs/") {
		return ""
	}
	digest := sha256.Sum256([]byte(output))
	return hex.EncodeToString(digest[:])
}

// hasPreviousRun tells whether an earlier run stored this repository with the same settings. Without one, since is
// only the start date of the project.
func (g *GitcliCloner) hasPreviousRun() bool {
	return g.stateManager != nil && g.stateManager.IsIncremental()
}

func (g *GitcliCloner) repoId() string {
	return g.taskData.Options.RepoId
}

func (g *GitcliCloner) CloneRepo() errors.Error {
	// no digest means a run is on its way or did not finish
	if err := g.saveRepoState(""); err != nil {
		return err
	}
	defer func() {
		if g.intermediaryDir != "" {
			_ = os.RemoveAll(g.intermediaryDir) // CWE-459: ensure cleanup on all exit paths
		}
	}()
	if g.since == nil || g.hasPreviousRun() {
		// Full sync, or a repo that changed since the last run. A shallow clone cuts the history off by date, so it misses
		// commits made before the last run and pushed after it; the collector picks the new commits instead.
		if err := g.fullClone(); err != nil {
			return err
		}
	} else {
		if g.taskData.Options.NoShallowClone {
			// data source does not support shallow clone
			//   1. perform a full clone to accommodate
			//   2. perform a local shallow clone so the collector reads a smaller repo
			if err := g.doubleClone(); err != nil {
				return err
			}
		} else {
			// data source support shallow clone
			if err := g.shallowClone(); err != nil {
				return err
			}
		}
		if err := g.deepen(); err != nil {
			return err
		}
		g.deepenUntilSince()
	}
	g.success = true
	return nil
}

// CloseRepo remembers how far this run came. Call it only after everything was stored: the next run starts there.
func (g *GitcliCloner) CloseRepo() errors.Error {
	if g.success {
		g.logger.Info("save state")
		if err := g.saveRepoState(g.refsDigest); err != nil {
			return err
		}
		return g.stateManager.Close()
	}
	return nil
}

func (g *GitcliCloner) saveRepoState(refsDigest string) errors.Error {
	if g.stateManager == nil {
		return nil
	}
	return g.ctx.GetDal().CreateOrUpdate(&models.RepoState{RepoId: g.repoId(), RefsDigest: refsDigest})
}

// NewCommits returns those of the commits that no earlier run stored completely, without the ones from before the start
// date of the project.
func (g *GitcliCloner) NewCommits(shas []string) ([]string, errors.Error) {
	if !g.hasPreviousRun() {
		return shas, nil
	}
	skip := make(map[string]struct{}, len(shas))
	for start := 0; start < len(shas); start += dbBatchSize {
		clauses := []dal.Clause{
			dal.From(&code.RepoCommit{}),
			dal.Where("repo_id = ? AND commit_sha IN ?", g.repoId(), shas[start:min(start+dbBatchSize, len(shas))]),
		}
		if !g.lastRunComplete {
			// a run that stopped halfway may have stored a commit without its parents; do not trust what it wrote
			clauses = append(clauses, dal.Where("created_at < ?", g.since))
		}
		var stored []string
		if err := g.ctx.GetDal().Pluck("commit_sha", &stored, clauses...); err != nil {
			return nil, err
		}
		for _, sha := range stored {
			skip[sha] = struct{}{}
		}
	}
	if syncPolicy := g.ctx.TaskContext().SyncPolicy(); syncPolicy != nil && syncPolicy.TimeAfter != nil {
		times, err := g.gitOutput(nil, "rev-list", "--all", "--timestamp")
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(times, "\n") {
			when, sha, _ := strings.Cut(line, " ")
			if seconds, e := strconv.ParseInt(when, 10, 64); e == nil && seconds < syncPolicy.TimeAfter.Unix() {
				skip[sha] = struct{}{}
			}
		}
	}
	return slices.DeleteFunc(shas, func(sha string) bool {
		_, ok := skip[sha]
		return ok
	}), nil
}

func (g *GitcliCloner) fullClone() errors.Error {
	return g.gitClone(g.remoteUrl, g.localDir, "--bare")
}

func (g *GitcliCloner) deepen() errors.Error {
	// deepen the commits by 1 more step to avoid https://github.com/apache/devlake/issues/7426
	// fixes error described on https://stackoverflow.com/questions/63878612/git-fatal-error-in-object-unshallow-sha-1
	// It might be caused by the commit which being deepen has multiple parent(e.g. a merge commit), not sure.
	if err := g.gitCmd("repack", "-d"); err != nil {
		return errors.Default.Wrap(err, "failed to repack the repo")
	}
	// deepen would fail on a EMPTY repo, ignore the error
	if err := g.gitFetch("--deepen=1"); err != nil {
		g.logger.Error(err, "failed to deepen the cloned repo")
	}
	return nil
}

// deepenUntilSince fetches more history for as long as a shallow boundary
// commit is newer than g.since, doubling the depth each round (1, 2, 4, ...).
//
// Git makes a commit shallow (cuts it off from all of its parents) when any of
// its parents is older than --shallow-since. For a merge commit whose
// feature-branch parent is old, this also hides newer commits on its other
// parent, and a single --deepen=1 can still leave them without their own first
// parent. The collectors skip commits whose first parent is missing, and the
// next incremental run starts after them, so they would never be collected.
// See https://github.com/apache/devlake/issues/9189
func (g *GitcliCloner) deepenUntilSince() {
	depth := 1
	for round := 0; ; round++ {
		newest, err := g.newestShallowCommitTime()
		if err != nil {
			g.logger.Warn(err, "failed to read the shallow boundary")
			return
		}
		if newest.Before(*g.since) {
			return
		}
		if round == maxExtraDeepenRounds {
			g.logger.Warn(nil, "shallow boundary is still newer than %s after %d extra deepen rounds", g.since.Format(time.RFC3339), maxExtraDeepenRounds)
			return
		}
		if err := g.gitFetch(fmt.Sprintf("--deepen=%d", depth)); err != nil {
			g.logger.Warn(err, "failed to deepen the cloned repo")
			return
		}
		depth *= 2
	}
}

// newestShallowCommitTime returns the newest committer time of the shallow
// boundary commits present in the local repo, or the zero time if there are none.
func (g *GitcliCloner) newestShallowCommitTime() (time.Time, errors.Error) {
	// all clones are bare, so the shallow file is in the repo dir itself
	shallow, e := os.ReadFile(path.Join(g.localDir, "shallow"))
	if os.IsNotExist(e) {
		return time.Time{}, nil
	}
	if e != nil {
		return time.Time{}, errors.Convert(e)
	}
	// the shallow file may list commits that were not fetched; `git log` fails on those
	objects, err := g.gitOutput(shallow, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return time.Time{}, err
	}
	var commits bytes.Buffer
	for _, line := range strings.Split(objects, "\n") {
		if sha, objectType, ok := strings.Cut(line, " "); ok && objectType == "commit" {
			commits.WriteString(sha + "\n")
		}
	}
	if commits.Len() == 0 {
		return time.Time{}, nil
	}
	// --no-walk lists the given commits newest first by committer time
	newest, err := g.gitOutput(commits.Bytes(), "log", "--no-walk", "--stdin", "-n1", "--format=%ct")
	if err != nil {
		return time.Time{}, err
	}
	seconds, e := strconv.ParseInt(strings.TrimSpace(newest), 10, 64)
	if e != nil {
		return time.Time{}, errors.Convert(e)
	}
	return time.Unix(seconds, 0), nil
}

func (g *GitcliCloner) shallowClone() errors.Error {
	// to fetch newly added commits from ALL branches, we need to the following guide:
	//    https://stackoverflow.com/questions/23708231/git-shallow-clone-clone-depth-misses-remote-branches
	// 1. clone the repo with depth 1
	if err := g.gitClone(g.remoteUrl, g.localDir, "--depth=1", "--bare"); err != nil {
		return err
	}
	// 2. configure to fetch all branches from the remote server, so we can collect new commits from them
	gitConfig, err := os.OpenFile(path.Join(g.localDir, "config"), os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return errors.Default.Wrap(err, "failed to open git config file")
	}
	_, err = gitConfig.WriteString("\tfetch = +refs/heads/*:refs/remotes/origin/*\n")
	if err != nil {
		return errors.Default.Wrap(err, "failed to write to git config file")
	}
	g.logger.Debug("updated git config to fetch all remote branches")
	// 3. fetch all branches with depth=1 so the next step would collect fewer commits
	// (I don't know why, but it reduced total number of commits from 18k to 7k on https://gitlab.com/gitlab-org/gitlab-foss.git with the same parameters)
	if err := g.gitFetch("--depth=1", "origin"); err != nil {
		return errors.Default.Wrap(err, "failed to fetch all branches from the remote server")
	}
	// 4. fetch all new commits from all branches since the given time
	if err := g.gitFetch(fmt.Sprintf("--shallow-since=%s", g.since.Format(time.RFC3339))); err != nil {
		g.logger.Warn(err, "shallow fetch failed")
	}
	return nil
}

func (g *GitcliCloner) doubleClone() errors.Error {
	intermediaryDir, e := os.MkdirTemp("", "gitextint")
	if e != nil {
		return errors.Convert(e)
	}
	g.intermediaryDir = intermediaryDir // the shallow clone still fetches from it, CloneRepo removes it
	// step 1: full clone into a intermediary dir
	backup := g.localDir
	g.localDir = intermediaryDir
	if err := g.fullClone(); err != nil {
		return err
	}
	g.localDir = backup
	// step 2: perform shallow clone against the intermediary dir
	backup = g.remoteUrl
	g.remoteUrl = fmt.Sprintf("file://%s", intermediaryDir) // the file:// prefix is required for shallow clone to work
	if err := g.shallowClone(); err != nil {
		return err
	}
	g.remoteUrl = backup
	return nil
}

func (g *GitcliCloner) gitClone(args ...string) errors.Error {
	args = append(args, g.syncArgs...)
	return g.git(g.syncEnvs, "", "clone", args...)
}

func (g *GitcliCloner) gitFetch(args ...string) errors.Error {
	empty, err := g.repoIsEmpty(args...)
	if err != nil {
		g.logger.Error(err, "repo is empty")
		return err
	}
	if empty {
		g.logger.Info("repo is empty, doesn't need to fetch")
		return nil
	}
	args = append(args, g.syncArgs...)
	return g.git(g.syncEnvs, g.localDir, "fetch", args...)
}

func (g *GitcliCloner) repoIsEmpty(args ...string) (bool, errors.Error) {
	// try to run command: git log
	// if repo is empty, it will return an error
	err := g.git(g.syncEnvs, g.localDir, "log")
	if err != nil {
		g.logger.Warn(err, "git log failed")
		return true, nil
	}
	return false, nil
}

func (g *GitcliCloner) gitCmd(gitcmd string, args ...string) errors.Error {
	return g.git(nil, g.localDir, gitcmd, args...)
}

func (g *GitcliCloner) git(env []string, dir string, gitcmd string, args ...string) errors.Error {
	return g.execCommand(g.gitCommand(env, dir, gitcmd, args...))
}

// gitCommand builds a git command with the global config args (auth, credential helper).
func (g *GitcliCloner) gitCommand(env []string, dir string, gitcmd string, args ...string) *exec.Cmd {
	g.logger.Debug("git %s %v", gitcmd, sanitizeArgs(args)) // CWE-532: sanitize before logging
	cmdArgs := append([]string{}, g.globalConfigArgs...)
	if dir != "" {
		// dir is always a bare clone; see gitRunner.command for why --git-dir is passed
		cmdArgs = append(cmdArgs, "--git-dir="+dir)
	}
	cmdArgs = append(cmdArgs, gitcmd)
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(g.ctx.GetContext(), "git", cmdArgs...)
	cmd.Env = env
	cmd.Dir = dir
	return cmd
}

// gitOutput runs a git command in the cloned repo and returns its stdout.
//
// In a partial clone (--filter=blob:none, used when SkipCommitStat is set),
// looking up a missing object makes git fetch it from origin. GIT_NO_LAZY_FETCH
// prevents that where it is supported (git 2.45+ and some backports); with older
// git the fetch uses the same auth and proxy settings as the other fetches.
func (g *GitcliCloner) gitOutput(stdin []byte, gitcmd string, args ...string) (string, errors.Error) {
	return g.gitOutputIn(g.localDir, stdin, gitcmd, args...)
}

func (g *GitcliCloner) gitOutputIn(dir string, stdin []byte, gitcmd string, args ...string) (string, errors.Error) {
	cmd := g.gitCommand(g.syncEnvs, dir, gitcmd, args...)
	cmd.Env = append(cmd.Environ(), "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, e := cmd.Output()
	if e != nil {
		return "", errors.Default.New(fmt.Sprintf("git %s in %s failed: %s", gitcmd, cmd.Dir, generateErrMsg(stderr.Bytes(), e)))
	}
	return string(output), nil
}

func (g *GitcliCloner) execCommand(cmd *exec.Cmd) errors.Error {
	output, err := cmd.CombinedOutput()
	if err != nil {
		g.logger.Debug("err: %v, output: %s", err, string(output))
		outputString := string(output)
		if strings.Contains(outputString, "fatal: error processing shallow info: 4") ||
			strings.Contains(outputString, "fatal: the remote end hung up unexpectedly") {
			return ErrNoData
		}
		return errors.Default.New(fmt.Sprintf("git cmd %v in %s failed: %s", sanitizeArgs(cmd.Args), cmd.Dir, generateErrMsg(output, err)))
	}
	return nil
}
func generateErrMsg(output []byte, err error) string {
	errMsg := strings.TrimSpace(string(output))
	if errMsg == "" {
		errMsg = err.Error()
	}
	if errMsg == "" {
		errMsg = "unknown error"
	}
	return errMsg
}

// sensitiveQueryParams lists URL query parameter names that may carry credentials.
var sensitiveQueryParams = []string{"token", "access_token", "private_token", "api_key", "key", "apikey"}

func sanitizeArgs(args []string) []string {
	var ret []string
	for _, arg := range args {
		// Redact Authorization header values (e.g. --header=Authorization: Bearer TOKEN) (CWE-532)
		lower := strings.ToLower(arg)
		if authIdx := strings.Index(lower, "authorization:"); authIdx != -1 {
			colonPos := authIdx + len("authorization:")
			rest := strings.TrimSpace(arg[colonPos:])
			parts := strings.SplitN(rest, " ", 2)
			if len(parts) == 2 {
				arg = arg[:colonPos] + " " + parts[0] + " " + strings.Repeat("*", len(parts[1]))
			} else if len(rest) > 0 {
				arg = arg[:colonPos] + " " + strings.Repeat("*", len(rest))
			}
			ret = append(ret, arg)
			continue
		}
		u, err := url.Parse(arg)
		if err == nil && u != nil && u.User != nil {
			password, ok := u.User.Password()
			if ok {
				// Redact password in user:password@host URLs
				arg = strings.Replace(arg, password, strings.Repeat("*", len(password)), -1)
			} else {
				// Redact username-only tokens (e.g. https://TOKEN@github.com/..., GitHub App pattern)
				username := u.User.Username()
				if len(username) >= 16 {
					arg = strings.Replace(arg, username, strings.Repeat("*", len(username)), -1)
				}
			}
		}
		// Redact sensitive query parameters (e.g. ?private_token=..., ?access_token=...)
		if err == nil && u != nil && u.RawQuery != "" {
			q := u.Query()
			for _, param := range sensitiveQueryParams {
				if val := q.Get(param); val != "" {
					arg = strings.Replace(arg, val, strings.Repeat("*", len(val)), -1)
				}
			}
		}
		ret = append(ret, arg)
	}
	return ret
}
