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
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	mockdal "github.com/apache/devlake/mocks/core/dal"
	mocklog "github.com/apache/devlake/mocks/core/log"
	mockplugin "github.com/apache/devlake/mocks/core/plugin"
	"github.com/apache/devlake/plugins/gitlab/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// Trimmed GET /projects/:id response of a project that turned off
// Environments and CI/CD, like the one that failed with 403 on /deployments.
const projectWithDisabledFeatures = `{
	"id": 42,
	"path_with_namespace": "team/service",
	"issues_access_level": "enabled",
	"repository_access_level": "enabled",
	"merge_requests_access_level": "private",
	"builds_access_level": "disabled",
	"environments_access_level": "disabled"
}`

func TestProjectFeaturesFromApi(t *testing.T) {
	var p models.GitlabApiProject
	assert.NoError(t, json.Unmarshal([]byte(projectWithDisabledFeatures), &p))
	f := NewGitlabProjectFeatures(&p)

	assert.True(t, f.IsDisabled(FeatureEnvironments))
	assert.True(t, f.IsDisabled(FeatureBuilds))
	assert.False(t, f.IsDisabled(FeatureIssues))
	assert.False(t, f.IsDisabled(FeatureRepository))
	// "private" means members only; the token may well be a member.
	assert.False(t, f.IsDisabled(FeatureMergeRequests))
}

func TestProjectFeaturesUnknownCountAsEnabled(t *testing.T) {
	// project lookup failed
	var nilFeatures GitlabProjectFeatures
	assert.False(t, nilFeatures.IsDisabled(FeatureEnvironments))
	assert.Nil(t, NewGitlabProjectFeatures(nil))

	// older GitLab that does not report the access levels
	var p models.GitlabApiProject
	assert.NoError(t, json.Unmarshal([]byte(`{"id": 42}`), &p))
	f := NewGitlabProjectFeatures(&p)
	for _, feature := range []GitlabFeature{FeatureIssues, FeatureRepository, FeatureMergeRequests, FeatureBuilds, FeatureEnvironments} {
		assert.False(t, f.IsDisabled(feature), feature)
	}
}

func newFeatureTestCtx(features GitlabProjectFeatures, db dal.Dal) *mockplugin.SubTaskContext {
	logger := new(mocklog.Logger)
	logger.On("Info", mock.Anything, mock.Anything).Maybe()
	logger.On("Warn", mock.Anything, mock.Anything, mock.Anything).Maybe()
	ctx := new(mockplugin.SubTaskContext)
	ctx.On("GetLogger").Return(logger).Maybe()
	ctx.On("GetName").Return("test").Maybe()
	ctx.On("GetDal").Return(db).Maybe()
	ctx.On("GetData").Return(&GitlabTaskData{
		Options:         &GitlabOptions{ConnectionId: 1, ProjectId: 42},
		ProjectFeatures: features,
	})
	return ctx
}

func TestCollectorsSkipDisabledFeature(t *testing.T) {
	// No ApiClient and no DB: a collector that did not skip would panic.
	ctx := newFeatureTestCtx(GitlabProjectFeatures{
		FeatureIssues:        accessLevelDisabled,
		FeatureRepository:    accessLevelDisabled,
		FeatureMergeRequests: accessLevelDisabled,
		FeatureBuilds:        accessLevelDisabled,
		FeatureEnvironments:  accessLevelDisabled,
	}, nil)

	for _, meta := range []*plugin.SubTaskMeta{
		&CollectApiIssuesMeta,
		&CollectApiMergeRequestsMeta,
		&CollectApiMergeRequestDetailsMeta,
		&CollectApiMrNotesMeta,
		&CollectApiMrCommitsMeta,
		&CollectApiPipelinesMeta,
		&CollectApiPipelineDetailsMeta,
		&CollectApiChildPipelinesMeta,
		&CollectApiJobsMeta,
		&CollectApiTriggerJobsMeta,
		&CollectDeploymentMeta,
		&CollectTagMeta,
	} {
		assert.NoError(t, meta.EntryPoint(ctx), meta.Name)
	}
}

func forbiddenGuardResponse(status int) *http.Response {
	return &http.Response{
		StatusCode: status,
		Request:    &http.Request{URL: &url.URL{Path: "/api/v4/projects/42/deployments"}},
	}
}

func TestFeatureGuardOnlyIgnores403(t *testing.T) {
	g := newFeatureGuard(newFeatureTestCtx(nil, nil), FeatureEnvironments)

	assert.Nil(t, g.AfterResponse(forbiddenGuardResponse(http.StatusOK)))
	assert.Nil(t, g.AfterResponse(forbiddenGuardResponse(http.StatusUnauthorized)))
	assert.Nil(t, g.AfterResponse(forbiddenGuardResponse(http.StatusNotFound)))
	assert.False(t, g.forbidden.Load())

	assert.Equal(t, api.ErrIgnoreAndContinue, g.AfterResponse(forbiddenGuardResponse(http.StatusForbidden)))
	assert.True(t, g.forbidden.Load())
}

func TestFeatureGuardConcurrentResponses(t *testing.T) {
	g := newFeatureGuard(newFeatureTestCtx(nil, nil), FeatureBuilds)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			status := http.StatusOK
			if i%8 == 0 {
				status = http.StatusForbidden
			}
			_ = g.AfterResponse(forbiddenGuardResponse(status))
		}(i)
	}
	wg.Wait()
	assert.True(t, g.forbidden.Load())
}

func TestFeatureGuardFinish(t *testing.T) {
	args := func(ctx plugin.SubTaskContext) *api.RawDataSubTaskArgs {
		a, _ := CreateRawDataSubTaskArgs(ctx, RAW_DEPLOYMENT)
		return a
	}

	t.Run("no 403 keeps collector state", func(t *testing.T) {
		db := mockdal.NewDal(t) // fails the test on any unexpected call
		ctx := newFeatureTestCtx(nil, db)
		g := newFeatureGuard(ctx, FeatureEnvironments)
		assert.Nil(t, g.Finish(nil, args(ctx)))
	})

	t.Run("collector error is returned untouched", func(t *testing.T) {
		db := mockdal.NewDal(t)
		ctx := newFeatureTestCtx(nil, db)
		g := newFeatureGuard(ctx, FeatureEnvironments)
		g.forbidden.Store(true)
		boom := errors.Default.New("boom")
		assert.Equal(t, boom, g.Finish(boom, args(ctx)))
	})

	t.Run("403 drops collector state so the next run is a full sync", func(t *testing.T) {
		db := mockdal.NewDal(t)
		db.On("Delete", mock.AnythingOfType("*models.CollectorLatestState"), mock.Anything).
			Run(func(a mock.Arguments) {
				where := a.Get(1).([]dal.Clause)[0]
				assert.Equal(t, "raw_data_table = ? AND raw_data_params = ?", where.Data.(dal.DalClause).Expr)
				params := where.Data.(dal.DalClause).Params
				assert.Equal(t, "_raw_"+RAW_DEPLOYMENT, params[0])
				assert.Equal(t, `{"ConnectionId":1,"ProjectId":42}`, params[1])
			}).
			Return(nil).Once()
		ctx := newFeatureTestCtx(nil, db)
		g := newFeatureGuard(ctx, FeatureEnvironments)
		assert.Equal(t, api.ErrIgnoreAndContinue, g.AfterResponse(forbiddenGuardResponse(http.StatusForbidden)))
		assert.Nil(t, g.Finish(nil, args(ctx)))
	})
}

