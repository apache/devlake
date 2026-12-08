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

func TestConvertStageStatus(t *testing.T) {
	cases := map[string]string{
		"SUCCESS":              devops.STATUS_DONE,
		"FAILED":               devops.STATUS_DONE,
		"ABORTED":              devops.STATUS_DONE,
		"UNSTABLE":             devops.STATUS_DONE,
		"NOT_EXECUTED":         devops.STATUS_DONE,
		"IN_PROGRESS":          devops.STATUS_IN_PROGRESS,
		"PAUSED_PENDING_INPUT": devops.STATUS_IN_PROGRESS,
		"":                     devops.STATUS_OTHER,
	}
	for status, expected := range cases {
		assert.Equal(t, expected, convertStageStatus(status), "stage status %q", status)
	}
}
