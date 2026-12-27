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

	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/stretchr/testify/assert"
)

// TestWorkflowStatusRule covers every workflow status listed for
// https://circleci.com/docs/api/v2/index.html#operation/getWorkflowById
func TestWorkflowStatusRule(t *testing.T) {
	for status, want := range map[string]string{
		"running":      devops.STATUS_IN_PROGRESS,
		"on_hold":      devops.STATUS_IN_PROGRESS,
		"failing":      devops.STATUS_IN_PROGRESS,
		"success":      devops.STATUS_DONE,
		"failed":       devops.STATUS_DONE,
		"error":        devops.STATUS_DONE,
		"canceled":     devops.STATUS_DONE,
		"not_run":      devops.STATUS_DONE,
		"unauthorized": devops.STATUS_OTHER,
	} {
		assert.Equal(t, want, devops.GetStatus(workflowStatusRule, status), status)
	}
}
