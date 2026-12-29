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
	"testing"

	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/refdiff/models"
	"github.com/stretchr/testify/assert"
)

func TestScopeToRepo(t *testing.T) {
	for name, tc := range map[string]struct {
		options     map[string]interface{}
		wantProject string
	}{
		"the task of a repository keeps out of the project": {
			options: map[string]interface{}{"repoId": "github:GithubRepo:1:1", "tagsLimit": 10, "projectName": "p1"},
		},
		"the project task of dora stays one": {
			options:     map[string]interface{}{"projectName": "p1"},
			wantProject: "p1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var op models.RefdiffOptions
			assert.Nil(t, helper.Decode(tc.options, &op, nil))
			scopeToRepo(&op)
			assert.Equal(t, tc.wantProject, op.ProjectName)
		})
	}
}
