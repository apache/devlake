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

	"github.com/apache/devlake/core/errors"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
)

const (
	// results of a build (hudson.model.Result):
	// https://javadoc.jenkins.io/hudson/model/Result.html
	SUCCESS   = "SUCCESS"
	FAILURE   = "FAILURE"
	ABORTED   = "ABORTED"
	NOT_BUILT = "NOT_BUILT"
	UNSTABLE  = "UNSTABLE"

	// statuses of a stage returned by the Pipeline Stage View API (wfapi)
	FAILED               = "FAILED"
	NOT_EXECUTED         = "NOT_EXECUTED"
	IN_PROGRESS          = "IN_PROGRESS"
	PAUSED_PENDING_INPUT = "PAUSED_PENDING_INPUT"

	WORKFLOW_MULTI_BRANCH_PROJECT = "org.jenkinsci.plugins.workflow.multibranch.WorkflowMultiBranchProject"
	WORKFLOW_JOB                  = "org.jenkinsci.plugins.workflow.job.WorkflowJob"
)

func ignoreHTTPStatus404(res *http.Response) errors.Error {
	if res.StatusCode == http.StatusUnauthorized {
		return errors.Unauthorized.New("authentication failed, please check your AccessToken")
	}
	if res.StatusCode == http.StatusNotFound {
		return helper.ErrIgnoreAndContinue
	}
	return nil
}
