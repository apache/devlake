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

func TestStageFinishedDate(t *testing.T) {
	// 2024-01-01T00:00:00.250Z, plus 1.5s
	start := int64(1704067200250)
	duration := int64(1500)

	for _, status := range []string{SUCCESS, FAILED, ABORTED, UNSTABLE} {
		finished := stageFinishedDate(status, start, duration)
		if assert.NotNil(t, finished, status) {
			assert.Equal(t, time.UnixMilli(start+duration), *finished, status)
		}
	}

	// a stage that is still running has no finish time yet
	for _, status := range []string{"IN_PROGRESS", "PAUSED_PENDING_INPUT"} {
		assert.Nil(t, stageFinishedDate(status, start, duration), status)
	}
}
