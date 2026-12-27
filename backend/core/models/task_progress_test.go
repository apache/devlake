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


package models

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTaskProgressDetailNeedsPersist(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	d := &TaskProgressDetail{}
	assert.False(t, d.NeedsPersist(t0, time.Second, true), "no subtask yet")

	d.SubTaskName = "extractIssues"
	d.FinishedRecords = 1
	assert.True(t, d.NeedsPersist(t0, time.Second, false), "first report of a subtask is written at once")
	d.MarkPersisted(t0)

	d.FinishedRecords = 2
	assert.False(t, d.NeedsPersist(t0.Add(500*time.Millisecond), time.Second, false), "throttled within the interval")
	assert.True(t, d.NeedsPersist(t0.Add(500*time.Millisecond), time.Second, true), "forced flush ignores the interval")
	assert.True(t, d.NeedsPersist(t0.Add(time.Second), time.Second, false), "written once the interval passed")
	d.MarkPersisted(t0.Add(time.Second))
	assert.False(t, d.NeedsPersist(t0.Add(time.Hour), time.Second, true), "nothing changed since the last write")

	d.SubTaskName = "convertIssues"
	d.FinishedRecords = 2
	assert.True(t, d.NeedsPersist(t0.Add(time.Second), time.Second, false), "a new subtask is never throttled by the previous one")
}
