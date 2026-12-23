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

package impl

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Task options are stored as JSON, so numbers arrive as float64.
func taskOptions(t *testing.T, raw string) map[string]interface{} {
	var options map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(raw), &options))
	return options
}

func TestTaskScopeKey(t *testing.T) {
	key, err := GitExtractor{}.TaskScopeKey(taskOptions(t, `{"repoId": "gitlab:GitlabProject:1:4321", "url": "https://example.com/g/r.git", "connectionId": 1}`))
	require.NoError(t, err)
	require.Equal(t, "gitlab:GitlabProject:1:4321", key)

	key, err = GitExtractor{}.TaskScopeKey(taskOptions(t, `{"url": "https://example.com/g/r.git"}`))
	require.NoError(t, err)
	require.Empty(t, key)
}
