<!--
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
-->
# Pipeline benchmark

A blueprint that is re-run every day should take time proportional to what
changed since its previous run, not to the whole history of its scopes. When a
subtask re-reads all raw or tool layer rows on every run, or the framework does
per-record work that does not scale (such as a synchronous database write per
record), a pipeline that took minutes on a young installation takes hours or
days a few years later, and nothing in the unit or e2e tests notices.

`TestJiraIncrementalPipeline` checks this end to end. It starts DevLake in
process with the `jira` plugin, points a connection at a fake Jira Server
(`fake_jira_test.go`, deterministic, in memory) with one board of
`BENCHMARK_JIRA_ISSUES` issues (default 20,000, each with comments, worklogs,
a changelog, a remote link, labels, a link to another issue and a sprint),
and triggers the blueprint. Then 1% of the issues change, 0.5% are added, and
the blueprint runs again. The test fails when

* the second run takes more than `BENCHMARK_MAX_RATIO` (default 0.25) of the
  first one,
* a subtask that took at least `BENCHMARK_MIN_SUBTASK_SECONDS` (default 2) on
  the first run takes more than that ratio of it on the second run, or
* an extractor or converter processes more than that ratio of its records
  again, unless it is listed in `knownFullHistory`. This check does not depend
  on timing, so it also catches full-history subtasks that are still fast at
  this scale.

It prints a table of every subtask with its duration and records on both runs.

## Running it

It is skipped unless `DEVLAKE_PIPELINE_BENCHMARK` is set, and needs an empty
database (all tables are truncated).

```shell
cd backend
TZ=UTC DISABLED_REMOTE_PLUGINS=true DEVLAKE_PIPELINE_BENCHMARK=1 \
E2E_DB_URL="postgres://merico:merico@localhost:5432/lake?sslmode=disable" \
go test -count=1 -timeout 40m -v -run TestJiraIncrementalPipeline ./test/e2e/benchmark/
```

| Variable | Default | Meaning |
|---|---|---|
| `BENCHMARK_JIRA_ISSUES` | 20000 | Issues on the board before the first run. |
| `BENCHMARK_JIRA_CHANGED` | 1% of the issues | Issues updated between the runs. |
| `BENCHMARK_JIRA_ADDED` | 0.5% of the issues | Issues created between the runs. |
| `BENCHMARK_MAX_RATIO` | 0.25 | Allowed second run / first run ratio. |
| `BENCHMARK_MIN_SUBTASK_SECONDS` | 2 | Subtasks faster than this on the first run are not timed. |

The connection is limited to 200 requests per second, so the first run spends
about 100 seconds collecting one remote link per issue.

The GitHub workflow `pipeline-benchmark` runs it on PostgreSQL for pull
requests that touch the framework or the `jira` plugin, and on demand.

## Reference numbers

20,000 issues on PostgreSQL 16, 4 CPUs:

| Build | First run | Second run | Ratio |
|---|---|---|---|
| main as of December 2026 | 310 s | 304 s | 0.98 (fails) |
| with incremental Jira extractors and throttled progress writes | 182 s | 8 s | 0.04 |

On the first build the second run re-processed 20,000 to 40,000 records in
`convertIssueLabels`, `convertWorklogs`, `extractRemotelinks`,
`convertSprintIssues` and `convertIssueRelationships`, each taking 2 to 2.4
times as long as on the first run.
