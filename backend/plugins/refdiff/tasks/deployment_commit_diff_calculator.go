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

package tasks

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/log"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/refdiff/models"
	"github.com/apache/devlake/plugins/refdiff/utils"
)

var CalculateDeploymentCommitsDiffMeta = plugin.SubTaskMeta{
	Name:             "calculateDeploymentCommitsDiff",
	EntryPoint:       CalculateDeploymentCommitsDiff,
	EnabledByDefault: true,
	Description:      "Calculate commits diff between deployments in the specified project",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE},
}

// lostAfter is how long a deployed commit may take to be cloned
const lostAfter = 7 * 24 * time.Hour

func CalculateDeploymentCommitsDiff(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*RefdiffTaskData)
	db := taskCtx.GetDal()
	ctx := taskCtx.GetContext()
	logger := taskCtx.GetLogger()

	if data.Options.ProjectName == "" {
		return nil
	}

	// step 1. select all deployment commits that need to be calculated.
	// A deployment can be collected before its commits are cloned. Calculating then would
	// store a wrong diff and mark it finished, so such deployments wait for a later run.
	// A project without any cloned commit has nothing to wait for: its diffs hold only the deployed commit.
	cloned, err := hasClonedCommits(db, data.Options.ProjectName)
	if err != nil {
		return err
	}
	unfinished := make([]*deploymentCommitPair, 0)
	err = db.All(
		&unfinished,
		dal.Select("dc.id, dc.commit_sha, p.commit_sha as prev_commit_sha, dc.prev_success_deployment_commit_id as prev_id, "+
			"dc.cicd_scope_id, dc.repo_url, dc.created_date, dc.started_date, "+
			"CASE WHEN "+collected("dc.commit_sha")+" THEN 1 ELSE 0 END as collected, "+
			"CASE WHEN "+collected("p.commit_sha")+" THEN 1 ELSE 0 END as prev_collected"),
		dal.From("cicd_deployment_commits dc"),
		dal.Join("LEFT JOIN project_mapping pm ON (pm.table = 'cicd_scopes' AND pm.row_id = dc.cicd_scope_id)"),
		dal.Join("LEFT JOIN cicd_deployment_commits p ON (dc.prev_success_deployment_commit_id = p.id)"),
		// p.commit_sha is NULL when there is no previous successful deployment, while the
		// finished pair is stored with an empty old_commit_sha, so compare against ''
		dal.Where(
			`
			pm.project_name = ?
			AND NOT EXISTS (
				SELECT 1
				FROM _tool_refdiff_finished_commits_diffs fcd
				WHERE fcd.new_commit_sha = dc.commit_sha AND fcd.old_commit_sha = COALESCE(p.commit_sha, '')
			)
			`,
			data.Options.ProjectName,
		),
		dal.Orderby(`dc.cicd_scope_id, dc.repo_url, dc.environment, dc.started_date`),
	)
	if err != nil {
		return err
	}
	pairs := unfinished
	if cloned {
		pairs, err = resolveMissingCommits(db, logger, data.Options.ProjectName, unfinished)
		if err != nil {
			return err
		}
	}
	pairsCount := len(pairs)
	if pairsCount == 0 {
		// graph is expensive, we should avoid creating one for nothing
		return nil
	}

	// step 2. construct a commit node graph and batch save
	graph, err := loadCommitGraph(ctx, db, data)
	if err != nil {
		return err
	}
	batch_save, err := api.NewBatchSave(taskCtx, reflect.TypeOf(&code.CommitsDiff{}), 1000)
	if err != nil {
		return err
	}

	// step 3. iterate all pairs and calculate diff
	taskCtx.SetProgress(0, pairsCount)
	for _, pair := range pairs {
		select {
		case <-ctx.Done():
			return errors.Convert(ctx.Err())
		default:
		}
		baseSha := pair.PrevCommitSha
		if pair.Base != "" {
			baseSha = pair.Base
		}
		// an earlier run without the previous commit stored a diff with another base
		err = db.Delete(&code.CommitsDiff{}, dal.Where("new_commit_sha = ? AND old_commit_sha = ?", pair.CommitSha, pair.PrevCommitSha))
		if err != nil {
			return err
		}
		lostSha, oldCount, newCount := graph.CalculateLostSha(baseSha, pair.CommitSha)
		for i, sha := range lostSha {
			commitsDiff := &code.CommitsDiff{
				NewCommitSha: pair.CommitSha,
				OldCommitSha: pair.PrevCommitSha,
				CommitSha:    sha,
				SortingIndex: i + 1,
			}
			err = batch_save.Add(commitsDiff)
			if err != nil {
				return err
			}
		}
		err = batch_save.Flush()
		if err != nil {
			return err
		}
		if pair.Waiting || !cloned {
			// the commits may still come, so calculate this pair again in the next run
			taskCtx.IncProgress(1)
			continue
		}
		// mark commits_diff were calculated, no need to do it again in the future
		finishedCommitsDiff := &models.FinishedCommitsDiff{
			NewCommitSha: pair.CommitSha,
			OldCommitSha: pair.PrevCommitSha,
		}
		err = db.CreateOrUpdate(finishedCommitsDiff)
		if err != nil {
			return err
		}

		logger.Info(
			"total %d commits of difference found between [new][%s] and [old][%s(total:%d)]",
			newCount,
			pair.CommitSha,
			pair.PrevCommitSha,
			oldCount,
		)
		taskCtx.IncProgress(1)
	}
	return nil
}

// collected returns the SQL condition that the commit was cloned from a repo of the project of pm.
func collected(commitSha string) string {
	return `EXISTS (
		SELECT 1
		FROM repo_commits rc
		JOIN project_mapping rpm ON (rpm.table = 'repos' AND rpm.row_id = rc.repo_id)
		WHERE rpm.project_name = pm.project_name AND rc.commit_sha = ` + commitSha + `
	)`
}

// DeploymentCommit is exported because gorm skips an embedded struct that is not.
type DeploymentCommit struct {
	Id          string
	CommitSha   string
	PrevId      string
	CicdScopeId string
	RepoUrl     string
	CreatedDate time.Time
	StartedDate *time.Time
	Collected   int
}

func (d *DeploymentCommit) date() time.Time {
	if d.StartedDate != nil {
		return *d.StartedDate
	}
	return d.CreatedDate
}

type deploymentCommitPair struct {
	DeploymentCommit
	PrevCommitSha string
	PrevCollected int
	Base          string `gorm:"-"` // compared with this commit when the previous one is not collected; empty when none is
	Waiting       bool   `gorm:"-"` // the previous commit may still come
}

func (pair *deploymentCommitPair) missesPrevious() bool {
	return pair.PrevCommitSha != "" && pair.PrevCollected == 0
}

// resolveMissingCommits returns the pairs that can be calculated now, with the commit to compare with when the previous
// one is not collected. Pairs whose commit is not collected are left out until it is cloned or lost.
func resolveMissingCommits(db dal.Dal, logger log.Logger, projectName string, pairs []*deploymentCommitPair) ([]*deploymentCommitPair, errors.Error) {
	incomplete := false
	for _, pair := range pairs {
		incomplete = incomplete || pair.Collected == 0 || pair.missesPrevious()
	}
	if !incomplete {
		return pairs, nil
	}
	history, err := loadDeploymentHistory(db, projectName)
	if err != nil {
		return nil, err
	}
	ready := make([]*deploymentCommitPair, 0, len(pairs))
	waiting, lost := &missingCommits{}, &missingCommits{}
	for _, pair := range pairs {
		if pair.Collected == 0 {
			if !history.lost(&pair.DeploymentCommit) {
				waiting.add(pair.CommitSha)
				continue
			}
			lost.add(pair.CommitSha)
		} else if pair.missesPrevious() {
			previous := history.byId[pair.PrevId]
			pair.Base = history.collectedBase(previous)
			pair.Waiting = !history.lost(previous)
			if pair.Waiting {
				waiting.add(pair.PrevCommitSha)
			} else {
				lost.add(pair.PrevCommitSha)
			}
			// no earlier deployment has its commit: once that is final, every cloned commit is new in this deployment
			if pair.Base == "" && pair.Waiting {
				continue
			}
		}
		ready = append(ready, pair)
	}
	if waiting.count > 0 {
		logger.Warn(nil, "%d deployments of project %s wait for commits that are not cloned, for example %s",
			waiting.count, projectName, strings.Join(waiting.examples, ", "))
	}
	if lost.count > 0 {
		logger.Warn(nil, "%d deployments of project %s are finished without commits that were never cloned, for example %s",
			lost.count, projectName, strings.Join(lost.examples, ", "))
	}
	return ready, nil
}

// missingCommits counts deployments, and keeps up to 5 of the commits they miss.
type missingCommits struct {
	count    int
	examples []string
}

func (m *missingCommits) add(sha string) {
	m.count++
	if len(m.examples) < 5 && !slices.Contains(m.examples, sha) {
		m.examples = append(m.examples, sha)
	}
}

// hasClonedCommits tells whether any repo of the project was cloned. Without gitextractor there are none.
func hasClonedCommits(db dal.Dal, projectName string) (bool, errors.Error) {
	var commits []*code.RepoCommit
	err := db.All(
		&commits,
		dal.Select("rc.commit_sha"),
		dal.From("repo_commits rc"),
		dal.Join("JOIN project_mapping rpm ON (rpm.table = 'repos' AND rpm.row_id = rc.repo_id)"),
		dal.Where("rpm.project_name = ?", projectName),
		dal.Limit(1),
	)
	return len(commits) > 0, err
}

// deploymentHistory holds the successful deployments of a project.
type deploymentHistory struct {
	byId map[string]*DeploymentCommit
	// clonedUntil is, per scope and repo, when the newest collected commit was deployed for the first time
	clonedUntil map[[2]string]time.Time
}

func loadDeploymentHistory(db dal.Dal, projectName string) (*deploymentHistory, errors.Error) {
	var deployments []*DeploymentCommit
	err := db.All(
		&deployments,
		dal.Select("dc.id, dc.commit_sha, dc.prev_success_deployment_commit_id as prev_id, "+
			"dc.cicd_scope_id, dc.repo_url, dc.created_date, dc.started_date, "+
			"CASE WHEN "+collected("dc.commit_sha")+" THEN 1 ELSE 0 END as collected"),
		dal.From("cicd_deployment_commits dc"),
		dal.Join("JOIN project_mapping pm ON (pm.table = 'cicd_scopes' AND pm.row_id = dc.cicd_scope_id)"),
		dal.Where("pm.project_name = ? AND dc.result = ?", projectName, devops.RESULT_SUCCESS),
	)
	if err != nil {
		return nil, err
	}
	return newDeploymentHistory(deployments), nil
}

func newDeploymentHistory(deployments []*DeploymentCommit) *deploymentHistory {
	history := &deploymentHistory{
		byId:        make(map[string]*DeploymentCommit, len(deployments)),
		clonedUntil: make(map[[2]string]time.Time),
	}
	first := make(map[[3]string]time.Time)
	for _, d := range deployments {
		history.byId[d.Id] = d
		key := [3]string{d.CicdScopeId, d.RepoUrl, d.CommitSha}
		if date, ok := first[key]; d.Collected == 1 && (!ok || d.date().Before(date)) {
			first[key] = d.date()
		}
	}
	for key, date := range first {
		repo := [2]string{key[0], key[1]}
		if date.After(history.clonedUntil[repo]) {
			history.clonedUntil[repo] = date
		}
	}
	return history
}

// lost tells whether the commit of a deployment will never be cloned. Age alone does not prove it: in the first run old
// deployments are there before their repo. So a commit that was deployed later for the first time must be there already;
// a rollback does not count, its commit is older.
func (h *deploymentHistory) lost(d *DeploymentCommit) bool {
	return d != nil && d.Collected == 0 && time.Since(d.date()) > lostAfter &&
		h.clonedUntil[[2]string{d.CicdScopeId, d.RepoUrl}].After(d.date())
}

// collectedBase finds the nearest successful deployment, from d back, whose commit is collected. The commit of d may never
// come: after a force push nothing leads to it any more.
func (h *deploymentHistory) collectedBase(d *DeploymentCommit) string {
	for ; d != nil; d = h.byId[d.PrevId] {
		if d.Collected == 1 {
			return d.CommitSha
		}
	}
	return ""
}

func loadCommitGraph(ctx context.Context, db dal.Dal, data *RefdiffTaskData) (*utils.CommitNodeGraph, errors.Error) {
	graph := utils.NewCommitNodeGraph()

	cursor, err := db.Cursor(
		dal.Select("cp.commit_sha, cp.parent_commit_sha"),
		dal.From("commit_parents cp"),
		dal.Join("LEFT JOIN repo_commits rc ON (rc.commit_sha = cp.commit_sha)"),
		dal.Join("LEFT JOIN project_mapping pm ON (pm.table = 'repos' AND pm.row_id = rc.repo_id)"),
		dal.Where("pm.project_name = ?", data.Options.ProjectName),
	)
	if err != nil {
		return nil, err
	}
	defer cursor.Close()

	for cursor.Next() {
		select {
		case <-ctx.Done():
			return nil, errors.Convert(ctx.Err())
		default:
		}
		commitParent := &code.CommitParent{}
		err = db.Fetch(cursor, commitParent)
		if err != nil {
			return nil, err
		}
		graph.AddParent(commitParent.CommitSha, commitParent.ParentCommitSha)
	}

	return graph, nil
}
