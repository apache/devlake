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
# Observability: metrics and traces

DevLake can export its own operational metrics and traces with
[OpenTelemetry](https://opentelemetry.io/). They answer questions the
`_devlake_*` tables answer poorly or not at all: *Is DevLake throttling itself
or waiting on the data source? Which plugin's API calls fail? Which tables does
the time go to? Is the connection pool exhausted?*

Telemetry is **off by default**. When it is off nothing is exported, no port is
opened, and the instrumentation costs a few nanoseconds per call (SQL
statements are not instrumented at all).

## Enabling it

All settings use the standard OpenTelemetry variable names and can be set as
environment variables or in `.env`.

| Variable | Default | Meaning |
|---|---|---|
| `OTEL_METRICS_EXPORTER` | `none` | Comma separated: `prometheus`, `otlp`, `none`. |
| `OTEL_TRACES_EXPORTER` | `none` | `otlp` or `none`. |
| `OTEL_EXPORTER_PROMETHEUS_HOST` | all interfaces | Address the Prometheus endpoint listens on. |
| `OTEL_EXPORTER_PROMETHEUS_PORT` | `9464` | Port of the Prometheus endpoint, served at `/metrics`. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://localhost:4318` | OTLP/HTTP collector, for example an OpenTelemetry Collector, Grafana Alloy, Tempo, Jaeger. |
| `OTEL_SERVICE_NAME` | `devlake` | `service.name` resource attribute. |
| `OTEL_TRACES_SAMPLER` | `parentbased_traceidratio` | Trace sampler. Set `always_on` to trace every pipeline. |
| `OTEL_TRACES_SAMPLER_ARG` | `0.1` | Share of pipelines (root spans) that are traced, when the sampler is a ratio sampler (also when `OTEL_TRACES_SAMPLER` is set to one without this). |

Every other `OTEL_*` variable supported by the OpenTelemetry Go SDK also works,
for example `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_METRIC_EXPORT_INTERVAL`,
`OTEL_TRACES_SAMPLER`/`OTEL_TRACES_SAMPLER_ARG` and `OTEL_RESOURCE_ATTRIBUTES`.

Three deliberate differences from the OpenTelemetry defaults:

* The exporters default to `none` instead of `otlp`, so upgrading DevLake
  never starts sending data anywhere.
* Traces are sampled: 10% of pipelines by default instead of all of them,
  because one pipeline can issue hundreds of thousands of API requests, each a
  span. A sampled pipeline is traced completely.
* The Prometheus endpoint listens on all interfaces instead of `localhost`,
  because DevLake usually runs in a container where a localhost-only endpoint
  cannot be scraped. It is a separate port from the REST API, is not behind
  DevLake's authentication, and is only reachable from outside if you publish
  that port.

OTLP is exported over `http/protobuf` only; gRPC is not included to keep the
binary small.

Telemetry never stops DevLake: if its setup fails (an unknown exporter name, a
busy Prometheus port, ...) the error is logged and DevLake runs without
telemetry. On SIGTERM or SIGINT the API server stops gracefully, so buffered
metrics and spans are flushed before the process exits.

### Prometheus

```shell
OTEL_METRICS_EXPORTER=prometheus
```

```yaml
# prometheus.yml
scrape_configs:
  - job_name: devlake
    static_configs:
      - targets: ["devlake:9464"]
```

### OTLP (metrics and traces)

```shell
OTEL_METRICS_EXPORTER=otlp
OTEL_TRACES_EXPORTER=otlp
OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318
```

## Metrics

Names below are the OpenTelemetry names. The Prometheus endpoint converts them
the usual way: dots become underscores and the unit is appended, for example
`devlake.task.duration` becomes `devlake_task_duration_seconds_bucket`,
`_sum` and `_count`, and counters get `_total`.

No metric carries connection, scope, project, pipeline or task ids: with
thousands of scopes that would create an unbounded number of series. Those ids
are on the trace spans instead.

### Pipelines, tasks, subtasks

| Metric | Type | Attributes |
|---|---|---|
| `devlake.pipeline.duration` | histogram, s | `devlake.status` |
| `devlake.pipeline.active` | up-down counter | |
| `devlake.task.duration` | histogram, s | `devlake.plugin`, `devlake.status` |
| `devlake.task.active` | up-down counter | `devlake.plugin` |
| `devlake.subtask.duration` | histogram, s | `devlake.plugin`, `devlake.subtask`, `devlake.status` (`completed`, `failed`, `cancelled`) |
| `devlake.subtask.progress` | counter | `devlake.plugin`, `devlake.subtask` |

`devlake.status` of pipelines and tasks is the value stored in the database,
for example `TASK_COMPLETED`, `TASK_FAILED`, `TASK_PARTIAL`, `TASK_CANCELLED`.
`devlake.subtask.progress` is the same counter the UI shows as finished
records; what one unit means depends on the subtask.

### Data source APIs

| Metric | Type | Attributes |
|---|---|---|
| `http.client.request.duration` | histogram, s | `devlake.plugin`, `http.request.method`, `server.address`, `http.response.status_code`, `error.type` |
| `devlake.api.scheduler.wait` | histogram, s | `devlake.plugin` |
| `devlake.api.retries` | counter | `devlake.plugin`, `http.response.status_code` or `error.type` |

`devlake.api.scheduler.wait` is the time a request spent queued in DevLake's
own async API client before it was sent: waiting for a free worker plus waiting
for the rate limiter's next tick. If it is high while
`http.client.request.duration` is low, the pipeline is limited by the
configured rate limit (`rateLimitPerHour` on the connection,
`API_REQUESTS_PER_HOUR`), not by the data source.

Requests made outside a task, for example when testing a connection in the
UI, carry `devlake.plugin="none"`.

### Database

| Metric | Type | Attributes |
|---|---|---|
| `db.client.operation.duration` | histogram, s | `db.system.name`, `db.operation.name`, `error.type` |
| `devlake.db.table.time` | counter, s | `db.system.name`, `db.operation.name`, `db.collection.name` |
| `devlake.db.table.operations` | counter | `db.system.name`, `db.operation.name`, `db.collection.name` |
| `db.client.connection.count` | gauge | `db.system.name`, `db.client.connection.state` (`idle`, `used`) |
| `db.client.connection.max` | gauge | `db.system.name` |
| `devlake.db.connection.waits` | counter | `db.system.name` |
| `devlake.db.connection.wait_time` | counter, s | `db.system.name` |

The per-table view is two counters rather than a histogram on purpose: DevLake
has hundreds of tables, and a histogram per table would multiply the number of
series by about ten. `db.operation.name` is the leading SQL keyword
(`select`, `insert`, ...) or `other`. Raw SQL executed without a model has no
table.

### REST API

| Metric | Type | Attributes |
|---|---|---|
| `http.server.request.duration` | histogram, s | `http.request.method`, `http.route`, `http.response.status_code` |

`http.route` is the route template, for example
`/plugins/:plugin/connections/:connectionId`. Requests that match no route
have no `http.route`.

### Runtime and process

The [Go runtime metrics](https://pkg.go.dev/go.opentelemetry.io/contrib/instrumentation/runtime)
(`go.memory.used`, `go.goroutine.count`, GC, ...) are always exported. The
Prometheus endpoint also exposes the standard `process_*` metrics (CPU, RSS,
open file descriptors).

## Traces

With `OTEL_TRACES_EXPORTER=otlp` every pipeline run is one trace:

```
pipeline                    devlake.pipeline.id, devlake.blueprint.id, devlake.status
└─ task <plugin>            devlake.task.id, devlake.plugin, devlake.status
   ├─ subtask <name>        devlake.subtask, devlake.subtask.progress
   └─ HTTP GET              server.address, url.path, http.response.status_code
```

REST API requests get a server span each and honour incoming W3C
`traceparent` headers.

Limitations, by design or for now:

* Outgoing API calls are children of the task, not of the subtask that issued
  them, because plugins create their API client once per task.
* Query strings are never recorded, some data sources accept credentials
  there. Error messages on spans have the query string, fragment and user info
  of every URL in them removed. No trace context is sent to data sources.
* `url.path` of outgoing API calls is exported as is, and on some data sources
  it contains identifiers such as project, repository or user names. Keep that
  in mind when choosing where traces are sent, or drop the attribute in your
  collector.
* SQL statements get no spans: a single pipeline issues far too many.
* Python plugins are not instrumented.

## Useful queries

```promql
# pipelines running right now
sum(devlake_pipeline_active)

# 95th percentile task duration per plugin, last 24h
histogram_quantile(0.95, sum by (le, devlake_plugin) (rate(devlake_task_duration_seconds_bucket[24h])))

# slowest subtasks on average
topk(10, sum by (devlake_plugin, devlake_subtask) (rate(devlake_subtask_duration_seconds_sum[1h]))
        / sum by (devlake_plugin, devlake_subtask) (rate(devlake_subtask_duration_seconds_count[1h])))

# API request rate and error ratio per plugin
sum by (devlake_plugin) (rate(http_client_request_duration_seconds_count[5m]))
sum by (devlake_plugin) (rate(http_client_request_duration_seconds_count{error_type!=""}[5m]))
  / sum by (devlake_plugin) (rate(http_client_request_duration_seconds_count[5m]))

# are we throttling ourselves? average time queued per request vs time on the wire
sum by (devlake_plugin) (rate(devlake_api_scheduler_wait_seconds_sum[5m])) / sum by (devlake_plugin) (rate(devlake_api_scheduler_wait_seconds_count[5m]))
sum by (devlake_plugin) (rate(http_client_request_duration_seconds_sum[5m])) / sum by (devlake_plugin) (rate(http_client_request_duration_seconds_count[5m]))

# tables that take the most database time
topk(10, sum by (db_collection_name, db_operation_name) (rate(devlake_db_table_time_seconds_total[5m])))

# connection pool saturation
sum(db_client_connection_count{db_client_connection_state="used"}) / max(db_client_connection_max)
```
