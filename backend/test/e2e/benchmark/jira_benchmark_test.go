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

package benchmark

import (
	"fmt"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/config"
	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	jira "github.com/apache/devlake/plugins/jira/impl"
	jiramodels "github.com/apache/devlake/plugins/jira/models"
	"github.com/apache/devlake/test/helper"
	"github.com/stretchr/testify/require"
)

// TestJiraIncrementalPipeline runs the same Jira blueprint twice against a fake Jira server. Between the runs 1% of the
// issues change and 0.5% are added. The test fails when
//
//   - the second run takes more than BENCHMARK_MAX_RATIO (25%) of the first one,
//   - a subtask that took at least BENCHMARK_MIN_SUBTASK_SECONDS (2s) on the first run takes more than that ratio
//     of it on the second run, or
//   - an extractor or converter that is not in knownFullHistory processes more than that ratio of its records again.
//
// The first two catch anything whose cost grows with the total history of a board rather than with what changed,
// including framework code; the last one does not depend on timing and so also catches full-history subtasks that
// are still fast at this scale. It is skipped unless DEVLAKE_PIPELINE_BENCHMARK=1; see README.md.
func TestJiraIncrementalPipeline(t *testing.T) {
	if os.Getenv("DEVLAKE_PIPELINE_BENCHMARK") == "" {
		t.Skip("set DEVLAKE_PIPELINE_BENCHMARK=1 (and E2E_DB_URL) to run the pipeline benchmark")
	}
	issues := envInt(t, "BENCHMARK_JIRA_ISSUES", 20000)
	changed := envInt(t, "BENCHMARK_JIRA_CHANGED", issues/100)
	added := envInt(t, "BENCHMARK_JIRA_ADDED", issues/200)
	maxRatio := envFloat(t, "BENCHMARK_MAX_RATIO", 0.25)
	minSeconds := envFloat(t, "BENCHMARK_MIN_SUBTASK_SECONDS", 2)

	fake := newFakeJira(42, issues)
	jiraServer := httptest.NewServer(fake)
	defer jiraServer.Close()

	client := helper.ConnectLocalServer(t, &helper.LocalClientConfig{
		ServerPort:      8089,
		DbURL:           config.GetConfig().GetString("E2E_DB_URL"),
		CreateServer:    true,
		TruncateDb:      true,
		Plugins:         []plugin.PluginMeta{jira.Jira{}},
		Timeout:         time.Minute,
		PipelineTimeout: 2 * time.Hour,
	})

	connection := client.CreateConnection("jira", jiramodels.JiraConnection{
		BaseConnection: api.BaseConnection{Name: "benchmark"},
		JiraConn: jiramodels.JiraConn{
			RestConnection: api.RestConnection{
				Endpoint:         jiraServer.URL + "/rest/",
				RateLimitPerHour: 720_000, // 200 requests per second
			},
			MultiAuth: api.MultiAuth{AuthMethod: plugin.AUTH_METHOD_BASIC},
			BasicAuth: api.BasicAuth{Username: "benchmark", Password: "benchmark"},
		},
	})
	client.CreateScopes("jira", connection.ID, jiramodels.JiraBoard{
		ConnectionId: connection.ID,
		BoardId:      fake.boardId,
		Name:         "Benchmark board",
		ProjectId:    fakeProjectId,
		Type:         "scrum",
	})
	blueprint := client.CreateBasicBlueprintV2("pipeline-benchmark", &helper.BlueprintV2Config{
		Connection: &models.BlueprintConnection{
			PluginName:   "jira",
			ConnectionId: connection.ID,
			Scopes:       []*models.BlueprintScope{{ScopeId: strconv.FormatUint(fake.boardId, 10)}},
		},
	})

	first := runPipeline(t, client, blueprint.ID)
	requestsFirst := fake.requests.Load()
	fake.touch(changed, added)
	second := runPipeline(t, client, blueprint.ID)
	requestsSecond := fake.requests.Load() - requestsFirst

	report := compareRuns(first, second, maxRatio, minSeconds)
	t.Logf("\nJira board with %d issues, then %d changed and %d added (requests to the fake Jira: %d, then %d)\n%s",
		issues, changed, added, requestsFirst, requestsSecond, report.table)
	if unhandled := fake.unhandledRequests(); len(unhandled) > 0 {
		t.Logf("requests the fake Jira did not handle (404): %s", strings.Join(unhandled, ", "))
	}
	if report.totalRatio > maxRatio {
		t.Errorf("second run took %.1fs, %.0f%% of the first run's %.1fs, more than the allowed %.0f%%",
			report.second.Seconds(), 100*report.totalRatio, report.first.Seconds(), 100*maxRatio)
	}
	for _, slow := range report.slow {
		t.Errorf("subtask %s did not get faster on the second run: %s", slow.name, slow.describe())
	}
	for _, name := range report.order {
		a, z := first.subtasks[name], second.subtasks[name]
		if !reprocessesHistory(a, z, maxRatio) {
			if knownFullHistory[name] && a.records >= minRecords {
				t.Logf("%s no longer re-processes all records (%d, then %d): remove it from knownFullHistory", name, a.records, z.records)
			}
			continue
		}
		if !knownFullHistory[name] {
			t.Errorf("subtask %s re-processed %d of its %d records although only %d issues changed and %d were added: it reads the whole history instead of what changed since the previous run",
				name, z.records, a.records, changed, added)
		}
	}
}

// knownFullHistory lists the jira subtasks that are known to process all records of the board on every run (see
// plugins/full_history_subtasks.txt). They are reported but do not fail the benchmark, until they are made incremental.
var knownFullHistory = map[string]bool{
	"jira/convertIssueLabels":        true,
	"jira/convertWorklogs":           true,
	"jira/convertSprintIssues":       true,
	"jira/convertIssueRelationships": true,
}

// minRecords is the number of records below which a subtask is not checked for re-processing: small inputs such as
// statuses, sprints or users are cheap to re-process and often must be, because their source has no change date.
const minRecords = 1000

// reprocessesHistory tells whether an extractor or converter processed about as many records on the second run as on
// the first one. Collectors are excluded: their progress counts requests or pages, not records.
func reprocessesHistory(first, second subtaskRun, maxRatio float64) bool {
	subtask := first.name[strings.Index(first.name, "/")+1:]
	if strings.HasPrefix(strings.ToLower(subtask), "collect") || first.records < minRecords {
		return false
	}
	return float64(second.records) > maxRatio*float64(first.records)
}

type subtaskRun struct {
	name     string
	duration time.Duration
	records  int
}

type pipelineRun struct {
	duration time.Duration
	subtasks map[string]subtaskRun
	order    []string
}

func runPipeline(t *testing.T, client *helper.DevlakeClient, blueprintId uint64) pipelineRun {
	t.Helper()
	began := time.Now()
	pipeline := client.TriggerBlueprint(blueprintId)
	require.Equal(t, models.TASK_COMPLETED, pipeline.Status, "pipeline %d: %s", pipeline.ID, pipeline.Message)
	run := pipelineRun{duration: time.Since(began), subtasks: map[string]subtaskRun{}}

	var rows []struct {
		Plugin          string
		Name            string
		BeganAt         *time.Time
		FinishedAt      *time.Time
		FinishedRecords int
	}
	require.NoError(t, client.GetDal().All(&rows,
		dal.Select("t.plugin, s.name, s.began_at, s.finished_at, s.finished_records"),
		dal.From("_devlake_subtasks s"),
		dal.Join("JOIN _devlake_tasks t ON t.id = s.task_id"),
		dal.Where("t.pipeline_id = ?", pipeline.ID),
		dal.Orderby("s.id"),
	))
	for _, row := range rows {
		if row.BeganAt == nil || row.FinishedAt == nil {
			continue
		}
		key := row.Plugin + "/" + row.Name
		s := run.subtasks[key]
		if s.name == "" {
			run.order = append(run.order, key)
		}
		s.name = key
		s.duration += row.FinishedAt.Sub(*row.BeganAt)
		s.records += row.FinishedRecords
		run.subtasks[key] = s
	}
	return run
}

type slowSubtask struct {
	name          string
	first, second subtaskRun
}

func (s slowSubtask) describe() string {
	return fmt.Sprintf("%.1fs (%d records) on the first run, %.1fs (%d records) on the second",
		s.first.duration.Seconds(), s.first.records, s.second.duration.Seconds(), s.second.records)
}

type runReport struct {
	first, second time.Duration
	totalRatio    float64
	slow          []slowSubtask
	order         []string
	table         string
}

// compareRuns flags every subtask that took at least minSeconds on the first run and more than maxRatio of that on the
// second run. Shorter subtasks are reported but not judged: their timings are dominated by noise.
func compareRuns(first, second pipelineRun, maxRatio, minSeconds float64) runReport {
	r := runReport{first: first.duration, second: second.duration, totalRatio: second.duration.Seconds() / first.duration.Seconds()}
	var b strings.Builder
	fmt.Fprintf(&b, "%-45s %10s %10s %10s %10s %7s\n", "subtask", "run 1 (s)", "records", "run 2 (s)", "records", "ratio")
	order := append([]string{}, first.order...)
	sort.SliceStable(order, func(i, j int) bool { return first.subtasks[order[i]].duration > first.subtasks[order[j]].duration })
	r.order = order
	for _, name := range order {
		a, z := first.subtasks[name], second.subtasks[name]
		ratio := 0.0
		if a.duration > 0 {
			ratio = z.duration.Seconds() / a.duration.Seconds()
		}
		flag := ""
		if a.duration.Seconds() >= minSeconds && ratio > maxRatio {
			flag = "  <-- not incremental?"
			r.slow = append(r.slow, slowSubtask{name: name, first: a, second: z})
		}
		fmt.Fprintf(&b, "%-45s %10.2f %10d %10.2f %10d %7.2f%s\n", name, a.duration.Seconds(), a.records, z.duration.Seconds(), z.records, ratio, flag)
	}
	fmt.Fprintf(&b, "%-45s %10.2f %10s %10.2f %10s %7.2f\n", "whole pipeline", first.duration.Seconds(), "", second.duration.Seconds(), "", r.totalRatio)
	r.table = b.String()
	return r
}

func envInt(t *testing.T, name string, def int) int {
	if v := os.Getenv(name); v != "" {
		n, err := strconv.Atoi(v)
		require.NoError(t, err, name)
		return n
	}
	return def
}

func envFloat(t *testing.T, name string, def float64) float64 {
	if v := os.Getenv(name); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		require.NoError(t, err, name)
		return f
	}
	return def
}
