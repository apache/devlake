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
	"reflect"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/circleci/models"
)

var ConvertJobsMeta = plugin.SubTaskMeta{
	Name:             "convertJobs",
	EntryPoint:       ConvertJobs,
	EnabledByDefault: true,
	Description:      "convert circleci project",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CICD},
}

func ConvertJobs(taskCtx plugin.SubTaskContext) errors.Error {
	rawDataSubTaskArgs, data := CreateRawDataSubTaskArgs(taskCtx, RAW_JOB_TABLE)
	db := taskCtx.GetDal()
	clauses := []dal.Clause{
		dal.From(&models.CircleciJob{}),
		dal.Where("connection_id = ? AND project_slug = ?", data.Options.ConnectionId, data.Options.ProjectSlug),
	}

	cursor, err := db.Cursor(clauses...)
	if err != nil {
		return err
	}
	defer cursor.Close()
	converter, err := helper.NewDataConverter(helper.DataConverterArgs{
		RawDataSubTaskArgs: *rawDataSubTaskArgs,
		InputRowType:       reflect.TypeOf(models.CircleciJob{}),
		Input:              cursor,
		Convert: func(inputRow interface{}) ([]interface{}, errors.Error) {
			return []interface{}{
				convertJob(inputRow.(*models.CircleciJob), data),
			}, nil
		},
	})

	if err != nil {
		return err
	}

	return converter.Execute()
}

// convertJob maps a tool-layer job to a domain cicd_task. The cicd_scope_id is
// generated from the project slug, the same key ConvertProjects and the
// blueprint use for the cicd_scopes row and project_mapping.
func convertJob(job *models.CircleciJob, data *CircleciTaskData) *devops.CICDTask {
	createdAt := time.Now()
	if job.CreatedDate != nil {
		createdAt = job.CreatedDate.ToTime()
	}
	task := &devops.CICDTask{
		DomainEntity: domainlayer.DomainEntity{
			Id: getJobIdGen().Generate(data.Options.ConnectionId, job.WorkflowId, job.Id),
		},
		CicdScopeId: getProjectIdGen().Generate(data.Options.ConnectionId, job.ProjectSlug),
		Name:        job.Name,
		PipelineId:  getWorkflowIdGen().Generate(data.Options.ConnectionId, job.WorkflowId),
		TaskDatesInfo: devops.TaskDatesInfo{
			CreatedDate:  createdAt,
			QueuedDate:   job.QueuedAt.ToNullableTime(),
			StartedDate:  job.StartedAt.ToNullableTime(),
			FinishedDate: job.StoppedAt.ToNullableTime(),
		},
		DurationSec: float64(job.Duration),
		// reference: https://circleci.com/docs/api/v2/index.html#operation/getJobDetails
		Status: devops.GetStatus(&devops.StatusRule{
			Done:    []string{"canceled", "failed", "failing", "success", "not_run", "error", "infrastructure_fail", "timedout", "terminated-unknown"}, // on_hold,blocked
			Default: devops.STATUS_OTHER,
		}, job.Status),
		OriginalStatus: job.Status,
		Result:         devops.GetResult(jobResultRule, job.Status),
		Type:           data.RegexEnricher.ReturnNameIfMatched(devops.DEPLOYMENT, job.Name),
		Environment:    data.RegexEnricher.ReturnNameIfOmittedOrMatched(devops.PRODUCTION, job.Name),
	}
	if task.DurationSec == 0 {
		task.DurationSec = job.DurationSec
	}
	return task
}

// jobResultRule maps the job statuses of
// https://circleci.com/docs/api/v2/index.html#operation/listWorkflowJobs
// An infrastructure_fail, timedout, terminated-unknown or canceled job finished
// without succeeding, so it is a failure; the GitHub and GitLab plugins map
// canceled jobs to FAILURE as well. A not_run job never ran and, like an
// unfinished job, keeps the default result.
var jobResultRule = &devops.ResultRule{
	Success: []string{"success"},
	Failure: []string{"failed", "failing", "error", "infrastructure_fail", "timedout", "terminated-unknown", "canceled"},
	Default: devops.RESULT_DEFAULT,
}
