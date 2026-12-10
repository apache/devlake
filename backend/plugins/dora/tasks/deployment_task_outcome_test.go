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
	"slices"
	"testing"
	"time"

	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/stretchr/testify/assert"
)

func at(minute int) *time.Time {
	t := time.Date(2024, 2, 26, 10, minute, 0, 0, time.UTC)
	return &t
}

func task(name, env, result string, started, finished *time.Time) deploymentTask {
	return deploymentTask{
		Id: name + ":" + result, Name: name, PipelineId: "p1",
		Environment: env, Result: result, StartedDate: started, FinishedDate: finished,
	}
}

func TestDeriveDeploymentOutcome(t *testing.T) {
	seconds := func(value float64) *float64 { return &value }
	laterCreated := task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(0), at(2))
	laterCreated.CreatedDate = *at(10)
	earlierCreated := task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9))
	earlierCreated.CreatedDate = *at(0)
	tiedFailure := task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(0), at(2))
	tiedFailure.Id = "b"
	tiedSuccess := task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2))
	tiedSuccess.Id = "a"
	unnamedSuccess := task("", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2))
	unnamedSuccess.Id = "a"
	unnamedFailure := task("", devops.PRODUCTION, devops.RESULT_FAILURE, at(5), at(9))
	unnamedFailure.Id = "b"
	derivedStart := task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, nil, at(5))
	derivedStart.DurationSec = 180
	derivedWorkerStart := task("deploy-worker", devops.PRODUCTION, devops.RESULT_FAILURE, nil, at(9))
	derivedWorkerStart.DurationSec = 540
	tests := []struct {
		name          string
		tasks         []deploymentTask
		noEnvironment bool
		want          *deploymentOutcome
	}{
		{name: "no deployment tasks keeps pipeline values"},
		{
			name: "failed deployment task in a passing pipeline",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(0), at(5)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(5), DurationSec: seconds(300),
			},
		},
		{
			name: "successful retry replaces failed attempt",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(0), at(2)),
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_SUCCESS, StartedDate: at(5), FinishedDate: at(9), DurationSec: seconds(240),
			},
		},
		{
			name: "failed retry replaces successful attempt",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(5), FinishedDate: at(9), DurationSec: seconds(240),
			},
		},
		{
			name: "repeated success uses only the latest attempt dates",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_SUCCESS, StartedDate: at(5), FinishedDate: at(9), DurationSec: seconds(240),
			},
		},
		{
			name: "independent failed job is not hidden by a successful job",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy-worker", devops.PRODUCTION, devops.RESULT_FAILURE, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(9), DurationSec: seconds(540),
			},
		},
		{
			name: "all independent jobs must succeed",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy-worker", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_SUCCESS, StartedDate: at(0), FinishedDate: at(9), DurationSec: seconds(540),
			},
		},
		{
			name: "successful retry does not hide another failed job",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_FAILURE, at(0), at(2)),
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9)),
				task("deploy-worker", devops.PRODUCTION, devops.RESULT_FAILURE, at(10), at(12)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(5), FinishedDate: at(12), DurationSec: seconds(420),
			},
		},
		{
			name: "only tasks of the deployment environment count",
			tasks: []deploymentTask{
				task("deploy", devops.STAGING, devops.RESULT_SUCCESS, at(0), at(3)),
				task("deploy", "", devops.RESULT_SUCCESS, at(5), at(9)),
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, at(10), at(12)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(10), FinishedDate: at(12), DurationSec: seconds(120),
			},
		},
		{
			name: "explicitly different environment keeps pipeline values",
			tasks: []deploymentTask{
				task("deploy", devops.STAGING, devops.RESULT_SUCCESS, at(0), at(3)),
			},
		},
		{
			name: "fallback uses only tasks without an environment",
			tasks: []deploymentTask{
				task("deploy", devops.STAGING, devops.RESULT_SUCCESS, at(0), at(3)),
				task("deploy", "", devops.RESULT_FAILURE, at(5), at(9)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(5), FinishedDate: at(9), DurationSec: seconds(240),
			},
		},
		{
			name: "unclassified task inherits the pipeline environment",
			tasks: []deploymentTask{
				task("deploy", "", devops.RESULT_SUCCESS, at(0), at(3)),
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_SUCCESS, StartedDate: at(0), FinishedDate: at(3), DurationSec: seconds(180),
			},
		},
		{
			name: "same job name in different environments is not a retry",
			tasks: []deploymentTask{
				task("deploy", devops.STAGING, devops.RESULT_FAILURE, at(0), at(3)),
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), at(9)),
			},
			noEnvironment: true,
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(9), DurationSec: seconds(540),
			},
		},
		{
			name: "missing start without duration remains unknown",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, nil, at(3)),
			},
			want: &deploymentOutcome{Result: devops.RESULT_SUCCESS, FinishedDate: at(3)},
		},
		{
			name:  "missing start is derived from finish and duration",
			tasks: []deploymentTask{derivedStart},
			want: &deploymentOutcome{
				Result: devops.RESULT_SUCCESS, StartedDate: at(2), FinishedDate: at(5), DurationSec: seconds(180),
			},
		},
		{
			name: "derived start takes part in the aggregate start",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(2), at(4)),
				derivedWorkerStart,
			},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(9), DurationSec: seconds(540),
			},
		},
		{
			name: "missing finish remains unknown",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), nil),
			},
			want: &deploymentOutcome{Result: devops.RESULT_SUCCESS, StartedDate: at(0)},
		},
		{
			name: "missing dates remain unknown",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, nil, nil),
			},
			want: &deploymentOutcome{Result: devops.RESULT_FAILURE},
		},
		{
			name: "one unknown start makes aggregate start unknown",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy-worker", devops.PRODUCTION, devops.RESULT_SUCCESS, nil, at(9)),
			},
			want: &deploymentOutcome{Result: devops.RESULT_SUCCESS, FinishedDate: at(9)},
		},
		{
			name: "one unknown finish makes aggregate finish unknown",
			tasks: []deploymentTask{
				task("deploy-api", devops.PRODUCTION, devops.RESULT_SUCCESS, at(0), at(2)),
				task("deploy-worker", devops.PRODUCTION, devops.RESULT_SUCCESS, at(5), nil),
			},
			want: &deploymentOutcome{Result: devops.RESULT_SUCCESS, StartedDate: at(0)},
		},
		{
			name:  "attempt creation takes precedence over execution dates",
			tasks: []deploymentTask{earlierCreated, laterCreated},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(2), DurationSec: seconds(120),
			},
		},
		{
			name: "finish orders attempts when creation and start are unknown",
			tasks: []deploymentTask{
				task("deploy", devops.PRODUCTION, devops.RESULT_SUCCESS, nil, at(2)),
				task("deploy", devops.PRODUCTION, devops.RESULT_FAILURE, nil, at(9)),
			},
			want: &deploymentOutcome{Result: devops.RESULT_FAILURE, FinishedDate: at(9)},
		},
		{
			name:  "equal attempt dates use a deterministic id tie breaker",
			tasks: []deploymentTask{tiedSuccess, tiedFailure},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(2), DurationSec: seconds(120),
			},
		},
		{
			name:  "unnamed jobs with distinct ids are not merged",
			tasks: []deploymentTask{unnamedSuccess, unnamedFailure},
			want: &deploymentOutcome{
				Result: devops.RESULT_FAILURE, StartedDate: at(0), FinishedDate: at(9), DurationSec: seconds(540),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			environment := devops.PRODUCTION
			if tt.noEnvironment {
				environment = ""
			}
			assert.Equal(t, tt.want, deriveDeploymentOutcome(tt.tasks, environment))
			reversed := slices.Clone(tt.tasks)
			slices.Reverse(reversed)
			assert.Equal(t, tt.want, deriveDeploymentOutcome(reversed, environment), "task query order must not affect the outcome")
		})
	}
}
