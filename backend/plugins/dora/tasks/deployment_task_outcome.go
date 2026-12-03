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
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer/devops"
)

// deploymentTask is a finished cicd_task that was classified as a deployment task.
type deploymentTask struct {
	Id           string
	Name         string
	PipelineId   string
	Environment  string
	Result       string
	DurationSec  float64
	CreatedDate  time.Time
	StartedDate  *time.Time
	FinishedDate *time.Time
}

// deploymentOutcome holds the result and dates of a deployment derived from its deployment tasks.
type deploymentOutcome struct {
	Result       string
	StartedDate  *time.Time
	FinishedDate *time.Time
	DurationSec  *float64
}

// loadDeploymentTasks returns the finished deployment tasks of the pipelines in scope, grouped by pipeline id.
func loadDeploymentTasks(db dal.Dal, data *DoraTaskData) (map[string][]deploymentTask, errors.Error) {
	clauses := []dal.Clause{
		dal.Select("t.id, t.name, t.pipeline_id, t.environment, t.result, t.duration_sec, t.created_date, t.started_date, t.finished_date"),
		dal.From("cicd_tasks t"),
		dal.Join("LEFT JOIN cicd_pipelines p ON (p.id = t.pipeline_id)"),
		dal.Where("t.type = ? AND t.result IN ?", devops.DEPLOYMENT, []string{devops.RESULT_FAILURE, devops.RESULT_SUCCESS}),
	}
	if data.Options.ScopeId != nil {
		clauses = append(clauses, dal.Where("p.cicd_scope_id = ?", data.Options.ScopeId))
	} else {
		clauses = append(clauses,
			dal.Join("LEFT JOIN project_mapping pm ON (pm.table = 'cicd_scopes' AND pm.row_id = p.cicd_scope_id)"),
			dal.Where("pm.project_name = ?", data.Options.ProjectName),
		)
	}
	var tasks []deploymentTask
	if err := db.All(&tasks, clauses...); err != nil {
		return nil, errors.Default.Wrap(err, "error loading deployment tasks")
	}
	tasksByPipeline := make(map[string][]deploymentTask)
	for _, t := range tasks {
		tasksByPipeline[t.PipelineId] = append(tasksByPipeline[t.PipelineId], t)
	}
	return tasksByPipeline, nil
}

// deriveDeploymentOutcome derives the deployment result and dates from the pipeline's deployment tasks
// instead of the pipeline, so that e.g. a failed deployment job in a passing pipeline (GitLab allow_failure)
// counts as a failed deployment, and later non-deployment jobs do not shift the deployment date.
// Prefer tasks in the deployment's environment, falling back only to tasks with no environment.
// The latest attempt of every distinct job must succeed. A missing task start is derived from the task's
// finish and duration; otherwise missing task dates remain unknown.
// Returns nil if no tasks qualify, in which case the pipeline values apply.
func deriveDeploymentOutcome(tasks []deploymentTask, environment string) *deploymentOutcome {
	if environment != "" {
		var inEnvironment, withoutEnvironment []deploymentTask
		for _, t := range tasks {
			if t.Environment == environment {
				inEnvironment = append(inEnvironment, t)
			} else if t.Environment == "" {
				withoutEnvironment = append(withoutEnvironment, t)
			}
		}
		if len(inEnvironment) > 0 {
			tasks = inEnvironment
		} else {
			tasks = withoutEnvironment
		}
	}
	if len(tasks) == 0 {
		return nil
	}

	type jobKey struct {
		name        string
		environment string
		unnamedId   string
	}
	latestAttempts := make(map[jobKey]deploymentTask)
	for _, t := range tasks {
		key := jobKey{name: t.Name, environment: t.Environment}
		if t.Name == "" {
			key.unnamedId = t.Id
		}
		previous, exists := latestAttempts[key]
		date, previousDate := deploymentTaskAttemptDate(t), deploymentTaskAttemptDate(previous)
		if !exists || date.After(previousDate) || (date.Equal(previousDate) && t.Id > previous.Id) {
			latestAttempts[key] = t
		}
	}

	outcome := &deploymentOutcome{Result: devops.RESULT_SUCCESS}
	allStarted, allFinished := true, true
	for _, t := range latestAttempts {
		if t.Result != devops.RESULT_SUCCESS {
			outcome.Result = devops.RESULT_FAILURE
		}
		if t.StartedDate == nil && t.FinishedDate != nil && t.DurationSec > 0 {
			started := t.FinishedDate.Add(-time.Duration(t.DurationSec * float64(time.Second)))
			t.StartedDate = &started
		}
		allStarted = allStarted && t.StartedDate != nil
		allFinished = allFinished && t.FinishedDate != nil
		if t.StartedDate != nil && (outcome.StartedDate == nil || t.StartedDate.Before(*outcome.StartedDate)) {
			outcome.StartedDate = t.StartedDate
		}
		if t.FinishedDate != nil && (outcome.FinishedDate == nil || t.FinishedDate.After(*outcome.FinishedDate)) {
			outcome.FinishedDate = t.FinishedDate
		}
	}
	if !allStarted {
		outcome.StartedDate = nil
	}
	if !allFinished {
		outcome.FinishedDate = nil
	}
	if outcome.StartedDate != nil && outcome.FinishedDate != nil {
		d := outcome.FinishedDate.Sub(*outcome.StartedDate).Seconds()
		outcome.DurationSec = &d
	}
	return outcome
}

func deploymentTaskAttemptDate(t deploymentTask) time.Time {
	if !t.CreatedDate.IsZero() {
		return t.CreatedDate
	}
	if t.StartedDate != nil {
		return *t.StartedDate
	}
	if t.FinishedDate != nil {
		return *t.FinishedDate
	}
	return time.Time{}
}
