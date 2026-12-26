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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestMissingCommits(t *testing.T) {
	missing := &missingCommits{}
	for _, sha := range []string{"a", "a", "b", "c", "d", "e", "f"} {
		missing.add(sha)
	}
	assert.Equal(t, 7, missing.count, "every deployment counts")
	assert.Equal(t, []string{"a", "b", "c", "d", "e"}, missing.examples, "each commit once, and 5 at most")
}

func TestDeploymentHistoryLost(t *testing.T) {
	day := func(ago int) time.Time { return time.Now().AddDate(0, 0, -ago) }
	deployment := func(sha string, ago int, collected int) *DeploymentCommit {
		return &DeploymentCommit{Id: sha, CommitSha: sha, CicdScopeId: "scope", RepoUrl: "repo", CreatedDate: day(ago), Collected: collected}
	}
	gone, recent := deployment("gone", 30, 0), deployment("recent", 3, 0)
	older, newer := deployment("older", 40, 1), deployment("newer", 1, 1)
	rollback := deployment("older", 20, 1)
	rollback.Id = "rollback"
	otherRepo := deployment("other", 1, 1)
	otherRepo.RepoUrl = "repo2"
	started := deployment("started", 1, 0)
	startedDate := day(30)
	started.StartedDate = &startedDate

	all := newDeploymentHistory([]*DeploymentCommit{older, gone, recent, newer})
	assert.True(t, all.lost(gone), "a commit deployed later is cloned")
	assert.True(t, all.lost(started), "the start of the deployment counts")
	assert.False(t, all.lost(recent), "it may still come")
	assert.False(t, all.lost(older), "it is there")
	assert.False(t, all.lost(nil), "an unknown deployment proves nothing")
	assert.False(t, newDeploymentHistory([]*DeploymentCommit{gone}).lost(gone), "the repo may not be cloned yet")
	assert.False(t, newDeploymentHistory([]*DeploymentCommit{older, gone, rollback}).lost(gone), "a rollback says nothing about later commits")
	assert.False(t, newDeploymentHistory([]*DeploymentCommit{older, gone, otherRepo}).lost(gone), "nor does another repo")
}
