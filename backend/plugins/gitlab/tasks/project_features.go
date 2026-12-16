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
	"net/http"
	"sync/atomic"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	coreModels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/gitlab/models"
)

// GitlabFeature is a project feature that the project owner can turn off in
// Settings > General > Visibility, project features, permissions.
type GitlabFeature string

const (
	FeatureIssues        GitlabFeature = "issues"
	FeatureRepository    GitlabFeature = "repository"
	FeatureMergeRequests GitlabFeature = "merge_requests"
	FeatureBuilds        GitlabFeature = "builds" // CI/CD: pipelines and jobs
	FeatureEnvironments  GitlabFeature = "environments"

	accessLevelDisabled = "disabled"
)

// GitlabProjectFeatures holds the access level of each project feature, as
// reported by GET /projects/:id when the task starts.
//
// Projects in one scope config often differ here (one team turns off
// Environments, another turns off Issues). Reading the levels per project lets
// a single scope config serve all of them: the collectors for a disabled
// feature are skipped instead of failing the pipeline with a 403.
type GitlabProjectFeatures map[GitlabFeature]string

// NewGitlabProjectFeatures reads the feature access levels of an API project.
func NewGitlabProjectFeatures(p *models.GitlabApiProject) GitlabProjectFeatures {
	if p == nil {
		return nil
	}
	return GitlabProjectFeatures{
		FeatureIssues:        p.IssuesAccessLevel,
		FeatureRepository:    p.RepositoryAccessLevel,
		FeatureMergeRequests: p.MergeRequestsAccessLevel,
		FeatureBuilds:        p.BuildsAccessLevel,
		FeatureEnvironments:  p.EnvironmentsAccessLevel,
	}
}

// IsDisabled reports whether the feature is known to be disabled. Unknown
// levels (older GitLab, project lookup failed) count as enabled, so we keep
// collecting and rely on the 403 fallback.
func (f GitlabProjectFeatures) IsDisabled(feature GitlabFeature) bool {
	return f[feature] == accessLevelDisabled
}

// skipIfFeatureDisabled returns true, and logs why, when the subtask should not
// run because the project has the feature turned off.
func skipIfFeatureDisabled(taskCtx plugin.SubTaskContext, feature GitlabFeature) bool {
	data := taskCtx.GetData().(*GitlabTaskData)
	if !data.ProjectFeatures.IsDisabled(feature) {
		return false
	}
	taskCtx.GetLogger().Info(
		"skipping %s: feature %q is disabled for gitlab project %d",
		taskCtx.GetName(), feature, data.Options.ProjectId,
	)
	return true
}

// featureGuard is the fallback for when the access level was unknown (older
// GitLab, failed lookup) or is "private" and the token cannot see it: a 403 on
// a feature endpoint is logged and skipped rather than failing the pipeline.
// 401 (bad token) and every other status keep failing as before.
type featureGuard struct {
	taskCtx   plugin.SubTaskContext
	feature   GitlabFeature
	forbidden atomic.Bool
}

func newFeatureGuard(taskCtx plugin.SubTaskContext, feature GitlabFeature) *featureGuard {
	return &featureGuard{taskCtx: taskCtx, feature: feature}
}

// AfterResponse is meant for ApiCollectorArgs.AfterResponse. It may be called
// from several goroutines at once.
func (g *featureGuard) AfterResponse(res *http.Response) errors.Error {
	if res.StatusCode != http.StatusForbidden {
		return nil
	}
	path := ""
	if res.Request != nil && res.Request.URL != nil {
		path = res.Request.URL.Path
	}
	g.taskCtx.GetLogger().Warn(nil,
		"got 403 for %s, treating feature %q as unavailable for this project and skipping",
		path, g.feature,
	)
	g.forbidden.Store(true)
	return api.ErrIgnoreAndContinue
}

// Finish wraps the collector's Execute result. Stateful collectors record the
// run as a success even when requests were skipped, and the next run would
// then only ask for records updated after it. If anything was refused, drop
// that state so the first run after access is granted collects everything.
func (g *featureGuard) Finish(execErr errors.Error, args *api.RawDataSubTaskArgs) errors.Error {
	if execErr != nil || !g.forbidden.Load() {
		return execErr
	}
	rawData, err := api.NewRawDataSubTask(*args)
	if err != nil {
		return err
	}
	return g.taskCtx.GetDal().Delete(
		&coreModels.CollectorLatestState{},
		dal.Where("raw_data_table = ? AND raw_data_params = ?", rawData.GetTable(), rawData.GetParams()),
	)
}
