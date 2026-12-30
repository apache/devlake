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
	"github.com/apache/devlake/plugins/bitbucket/models"
	"github.com/stretchr/testify/assert"
)

func TestDeploymentOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		status, result string
		wantOutcome    string
		wantResult     string
	}{
		"completed, collected before results were": {models.COMPLETED, "", models.COMPLETED, devops.RESULT_SUCCESS},
		"completed and failed":                     {models.COMPLETED, models.FAILED, models.FAILED, devops.RESULT_FAILURE},
		"completed and successful":                 {models.COMPLETED, models.SUCCESSFUL, models.SUCCESSFUL, devops.RESULT_SUCCESS},
		"still running":                            {models.IN_PROGRESS, "", models.IN_PROGRESS, devops.RESULT_DEFAULT},
	} {
		t.Run(name, func(t *testing.T) {
			outcome := deploymentOutcome(&models.BitbucketDeployment{Status: tc.status, Result: tc.result})
			assert.Equal(t, tc.wantOutcome, outcome)
			assert.Equal(t, tc.wantResult, devops.GetResult(deploymentResultRule, outcome))
		})
	}
}
