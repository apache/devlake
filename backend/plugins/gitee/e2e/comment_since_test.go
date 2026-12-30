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
	"time"

	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/gitee/impl"
	"github.com/apache/devlake/plugins/gitee/models"
	"github.com/apache/devlake/plugins/gitee/tasks"
	"github.com/stretchr/testify/require"
)

// The incremental "since" of the comment collector must come from the
// connection's own comments: connection 2 stores the same issue and pull
// request ids with newer comments, which must not be picked for connection 1.
func TestGiteeLatestCommentUpdatedAtPerConnection(t *testing.T) {
	var gitee impl.Gitee
	dataflowTester := e2ehelper.NewDataFlowTester(t, "gitee", gitee)

	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_issues.csv", &models.GiteeIssue{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_issue_comments.csv", &models.GiteeIssueComment{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_requests.csv", &models.GiteePullRequest{})
	dataflowTester.ImportCsvIntoTabler("./raw_tables/_tool_gitee_pull_request_comments.csv", &models.GiteePullRequestComment{})

	since, err := tasks.LatestCommentUpdatedAt(dataflowTester.Dal, 1, 8000001)
	require.NoError(t, err)
	require.NotNil(t, since)
	require.True(t, since.Equal(time.Date(2023, 3, 4, 9, 0, 0, 0, time.UTC)), "since is %s", since)

	since, err = tasks.LatestCommentUpdatedAt(dataflowTester.Dal, 2, 8000001)
	require.NoError(t, err)
	require.NotNil(t, since)
	require.True(t, since.Equal(time.Date(2023, 3, 5, 9, 0, 0, 0, time.UTC)), "since is %s", since)

	since, err = tasks.LatestCommentUpdatedAt(dataflowTester.Dal, 3, 8000001)
	require.NoError(t, err)
	require.Nil(t, since)
}
