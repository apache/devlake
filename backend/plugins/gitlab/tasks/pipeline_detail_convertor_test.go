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

func TestPipelineStatusRule(t *testing.T) {
	// https://docs.gitlab.com/api/pipelines/
	cases := map[string]string{
		"success":              devops.STATUS_DONE,
		"failed":               devops.STATUS_DONE,
		"canceled":             devops.STATUS_DONE,
		"canceling":            devops.STATUS_IN_PROGRESS,
		"running":              devops.STATUS_IN_PROGRESS,
		"pending":              devops.STATUS_IN_PROGRESS,
		"preparing":            devops.STATUS_IN_PROGRESS,
		"waiting_for_resource": devops.STATUS_IN_PROGRESS,
		"waiting_for_callback": devops.STATUS_IN_PROGRESS,
		"created":              devops.STATUS_OTHER,
		"manual":               devops.STATUS_OTHER,
		"scheduled":            devops.STATUS_OTHER,
		"skipped":              devops.STATUS_OTHER,
	}
	for status, want := range cases {
		assert.Equal(t, want, devops.GetStatus(pipelineStatusRule, status), status)
	}
}
