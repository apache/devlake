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

package e2e

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"

	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/models/domainlayer/code"
	"github.com/apache/devlake/helpers/e2ehelper"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/bitbucket/impl"
	"github.com/apache/devlake/plugins/bitbucket/models"
	"github.com/apache/devlake/plugins/bitbucket/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const rawPrDiffstatTable = "_raw_bitbucket_api_pull_request_diffstats"

func prDiffstatTaskData() *tasks.BitbucketTaskData {
	return &tasks.BitbucketTaskData{
		Options: &tasks.BitbucketOptions{
			ConnectionId: 1,
			FullName:     "likyh/likyhphp",
		},
	}
}

func TestPrDiffstatDataFlow(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	taskData := prDiffstatTaskData()

	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_requests.csv", "_raw_bitbucket_api_pull_requests")
	dataflowTester.FlushTabler(&models.BitbucketPullRequest{})
	dataflowTester.FlushTabler(&models.BitbucketAccount{})
	dataflowTester.Subtask(tasks.ExtractApiPullRequestsMeta, taskData)

	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_request_diffstats.csv", rawPrDiffstatTable)
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})
	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, taskData)
	dataflowTester.VerifyTableWithOptions(
		models.BitbucketPrFile{}, e2ehelper.TableOptions{
			CSVRelPath:  "./snapshot_tables/_tool_bitbucket_pull_request_files.csv",
			IgnoreTypes: []interface{}{common.NoPKModel{}},
		},
	)

	// PRs without file rows keep additions and deletions at 0.
	dataflowTester.FlushTabler(&code.PullRequest{})
	dataflowTester.Subtask(tasks.ConvertPullRequestsMeta, taskData)
	dataflowTester.VerifyTable(
		code.PullRequest{},
		"./snapshot_tables/pull_requests_diffstat.csv",
		[]string{"id", "additions", "deletions"},
	)
}

// A PR collected again must lose the file rows that are no longer in its diff,
// even though the raw table still holds the earlier collection.
func TestPrDiffstatExtractorReplacesFilesOfRecollectedPr(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	taskData := prDiffstatTaskData()

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.FlushTabler(&coremodels.CollectorLatestState{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_request_diffstats.csv", rawPrDiffstatTable)
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})

	runSubtaskWithSyncPolicy(t, dataflowTester, tasks.ExtractApiPrDiffstatsMeta, taskData)
	require.Len(t, prFileLines(t, dataflowTester, 10), 4)

	appendRecollectedDiffstatRow(t, dataflowTester, 4, 20, 5) // raw row 4: PR 10, src/App.php

	runSubtaskWithSyncPolicy(t, dataflowTester, tasks.ExtractApiPrDiffstatsMeta, taskData)
	assert.Equal(t, map[string][2]int{"src/App.php": {20, 5}}, prFileLines(t, dataflowTester, 10))
	assert.Equal(t, map[string][2]int{"src/Feature.php": {7, 2}, "src/Renamed.php": {1, 1}}, prFileLines(t, dataflowTester, 1))
}

// A full re-extract reads every collection the raw table holds: a PR counts only the files of its newest one.
func TestPrDiffstatFullExtractUsesNewestCollection(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	taskData := prDiffstatTaskData()

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_request_diffstats.csv", rawPrDiffstatTable)
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})
	appendRecollectedDiffstatRow(t, dataflowTester, 4, 20, 5) // raw row 4: PR 10, src/App.php

	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, taskData)
	assert.Equal(t, map[string][2]int{"src/App.php": {20, 5}}, prFileLines(t, dataflowTester, 10))
	assert.Equal(t, map[string][2]int{"src/Feature.php": {7, 2}, "src/Renamed.php": {1, 1}}, prFileLines(t, dataflowTester, 1))
}

// The newest collection of a PR keeps all of its pages, and an older one is left out even when it is under a minute
// older (a quick manual re-run).
func TestPrDiffstatNewestCollectionKeepsAllItsPages(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	taskData := prDiffstatTaskData()

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_request_diffstats.csv", rawPrDiffstatTable)
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})
	template := &helper.RawData{}
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).First(template, 3).Error) // a PR 10 row
	require.NoError(t, dataflowTester.Db.Exec("DELETE FROM "+rawPrDiffstatTable+" WHERE id >= 3").Error)

	older := time.Now().Add(-time.Hour).Truncate(time.Second)
	newer := older.Add(20 * time.Second)
	addRawDiffstatRow(t, dataflowTester, template, older, "", "src/A.php", 1, 1)
	addRawDiffstatRow(t, dataflowTester, template, older, "", "src/Old.php", 5, 5)
	addRawDiffstatRow(t, dataflowTester, template, older.Add(time.Second), "2", "src/B.php", 2, 2)
	addRawDiffstatEnd(t, dataflowTester, template, older.Add(time.Second), "2")
	addRawDiffstatRow(t, dataflowTester, template, newer, "", "src/A.php", 3, 3)
	addRawDiffstatRow(t, dataflowTester, template, newer, "", "src/New.php", 6, 0)
	addRawDiffstatRow(t, dataflowTester, template, newer.Add(time.Second), "2", "src/C.php", 4, 4)
	addRawDiffstatEnd(t, dataflowTester, template, newer.Add(time.Second), "2")

	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, taskData)
	assert.Equal(t, map[string][2]int{"src/A.php": {3, 3}, "src/New.php": {6, 0}, "src/C.php": {4, 4}}, prFileLines(t, dataflowTester, 10))
}

// A collection that stopped between two pages is not the PR's file list: the last complete one stays.
func TestPrDiffstatIgnoresACollectionThatStoppedBetweenPages(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	taskData := prDiffstatTaskData()

	dataflowTester.FlushTabler(&coremodels.SubtaskState{})
	dataflowTester.ImportCsvIntoRawTable("./raw_tables/_raw_bitbucket_api_pull_request_diffstats.csv", rawPrDiffstatTable)
	dataflowTester.FlushTabler(&models.BitbucketPrFile{})
	template := &helper.RawData{}
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).First(template, 3).Error) // a PR 10 row
	require.NoError(t, dataflowTester.Db.Exec("DELETE FROM "+rawPrDiffstatTable+" WHERE id >= 3").Error)

	complete := time.Now().Add(-time.Hour).Truncate(time.Second)
	addRawDiffstatRow(t, dataflowTester, template, complete, "", "src/A.php", 1, 1)
	addRawDiffstatRow(t, dataflowTester, template, complete.Add(time.Second), "2", "src/B.php", 2, 2)
	addRawDiffstatEnd(t, dataflowTester, template, complete.Add(time.Second), "2")
	addRawDiffstatRow(t, dataflowTester, template, complete.Add(time.Minute), "", "src/A.php", 9, 9)

	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, taskData)
	assert.Equal(t, map[string][2]int{"src/A.php": {1, 1}, "src/B.php": {2, 2}}, prFileLines(t, dataflowTester, 10))
}

// Re-transform on an instance where the diffstat collector never ran has no raw table to read.
func TestPrDiffstatExtractorWithoutRawTable(t *testing.T) {
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	require.NoError(t, dataflowTester.Db.Migrator().DropTable(rawPrDiffstatTable))
	dataflowTester.Subtask(tasks.ExtractApiPrDiffstatsMeta, prDiffstatTaskData())
}

// addRawDiffstatRow saves one file of a diffstat response as the collector would, at the given time and page.
func addRawDiffstatRow(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, template *helper.RawData, at time.Time, page, path string, linesAdded, linesRemoved int) {
	t.Helper()
	addRawDiffstat(t, dataflowTester, template, at, page, map[string]any{
		"lines_added": linesAdded, "lines_removed": linesRemoved, "status": "modified",
		"old": map[string]any{"path": path}, "new": map[string]any{"path": path},
	})
}

// addRawDiffstatEnd saves the row that the collector adds to the last page.
func addRawDiffstatEnd(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, template *helper.RawData, at time.Time, page string) {
	t.Helper()
	addRawDiffstat(t, dataflowTester, template, at, page, map[string]any{"end_of_diffstat": true})
}

func addRawDiffstat(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, template *helper.RawData, at time.Time, page string, entry map[string]any) {
	t.Helper()
	data, err := json.Marshal(entry)
	require.NoError(t, err)
	u, err := url.Parse(template.Url)
	require.NoError(t, err)
	q := u.Query()
	if page != "" {
		q.Set("page", page)
	}
	u.RawQuery = q.Encode()
	var maxId uint64
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).Select("COALESCE(MAX(id), 0)").Row().Scan(&maxId))
	row := &helper.RawData{ID: maxId + 1, Params: template.Params, Data: data, Url: u.String(), Input: template.Input, CreatedAt: at}
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).Create(row).Error)
}

func appendRecollectedDiffstatRow(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, sourceId uint64, linesAdded, linesRemoved int) {
	t.Helper()
	row := &helper.RawData{}
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).First(row, sourceId).Error)
	data := map[string]any{}
	require.NoError(t, json.Unmarshal(row.Data, &data))
	data["lines_added"] = linesAdded
	data["lines_removed"] = linesRemoved
	var err error
	row.Data, err = json.Marshal(data)
	require.NoError(t, err)
	var maxId uint64
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).Select("COALESCE(MAX(id), 0)").Row().Scan(&maxId))
	row.ID = maxId + 1
	row.CreatedAt = time.Now()
	require.NoError(t, dataflowTester.Db.Table(rawPrDiffstatTable).Create(row).Error)
	addRawDiffstatEnd(t, dataflowTester, row, row.CreatedAt, "")
}

func prFileLines(t *testing.T, dataflowTester *e2ehelper.DataFlowTester, pullRequestId int) map[string][2]int {
	t.Helper()
	var files []models.BitbucketPrFile
	require.NoError(t, dataflowTester.Db.Where("connection_id = ? AND repo_id = ? AND pull_request_id = ?", 1, "likyh/likyhphp", pullRequestId).Find(&files).Error)
	lines := make(map[string][2]int, len(files))
	for _, f := range files {
		lines[f.FilePath] = [2]int{f.LinesAdded, f.LinesRemoved}
	}
	return lines
}
