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
# GitHub Copilot Plugin

This plugin collects GitHub Copilot usage, seat and AI credit data for a GitHub
organization, an enterprise, or both, and feeds four Grafana dashboards.

## What it collects

Each run calls these GitHub REST endpoints. `{org}` and `{enterprise}` come from
the connection.

| Subtask | Endpoint | Runs when |
| --- | --- | --- |
| `collectOrgMetrics` | `GET /orgs/{org}/copilot/metrics/reports/organization-1-day` | the connection has an organization |
| `collectEnterpriseMetrics` | `GET /enterprises/{enterprise}/copilot/metrics/reports/enterprise-1-day` | the connection has an enterprise |
| `collectUserMetrics` | `GET /{enterprises/{enterprise} or orgs/{org}}/copilot/metrics/reports/users-1-day` | always (enterprise wins if both are set) |
| `collectUserTeams` | `GET /{enterprises/{enterprise} or orgs/{org}}/copilot/metrics/reports/user-teams-1-day` | always (enterprise wins if both are set) |
| `collectCopilotSeatAssignments` | `GET /{enterprises/{enterprise} or orgs/{org}}/copilot/billing/seats` | always (enterprise wins if both are set) |
| `collectAiCreditUsage` | `GET /{enterprises/{enterprise} or organizations/{org}}/settings/billing/ai_credit/usage` | always (enterprise wins if both are set) |

The `*-1-day` report endpoints return download links rather than data. The
collector downloads each linked file and stores it in a `_raw_copilot_*` table;
the matching `extract*` subtasks parse it into `_tool_copilot_*` tables.

### Time window

- Reports are requested one day at a time, up to yesterday (UTC).
- The first run goes back up to 365 days, the limit of the GitHub report API.
- Incremental runs rewind at least 2 days, and daily metrics at least 4 days, so
  days whose report GitHub had not generated yet are retried.
- A 404 or 204 for a day is treated as "no report" and skipped. GitHub returns
  these when the report is not ready yet, or when fewer than 5 users were active
  that day.

Source: `tasks/report_download_helper.go`.

### Tool-layer tables

- Daily aggregates: `_tool_copilot_enterprise_daily_metrics` (organization reports are written here too, keyed by scope), `_tool_copilot_user_daily_metrics`
- Breakdowns: `_tool_copilot_metrics_by_{ide,feature,language_feature,language_model,model_feature}` and the `_tool_copilot_user_metrics_by_*` equivalents
- Seats and teams: `_tool_copilot_seats`, `_tool_copilot_user_teams`
- Billing: `_tool_copilot_{org,enterprise,user}_ai_credit_usage`
- Legacy, no longer written: `_tool_copilot_org_daily_metrics` and `_tool_copilot_org_language_metrics` hold data from the retired `/copilot/metrics` API. The DORA correlation dashboard still reads `_tool_copilot_org_daily_metrics` as a fallback.

The plugin writes no domain-layer tables; dashboards query the tool layer.

## Setup

### Prerequisites

- GitHub Copilot Business or Enterprise on the organization or enterprise.
- The **Copilot usage metrics** policy enabled. Without it the report endpoints
  return errors.
- A token that can read the endpoints above. With a classic personal access token,
  GitHub documents `read:org` for the organization reports and
  `manage_billing:copilot` or `read:enterprise` for the enterprise reports. See
  [GitHub's Copilot usage metrics API docs](https://docs.github.com/en/rest/copilot/copilot-usage-metrics)
  for fine-grained and GitHub App permissions.

### 1) Create a connection

In Config UI: **Data Integrations → Add Connection → GitHub Copilot**, or
`POST /plugins/gh-copilot/connections`:

| Field | Required | Notes |
| --- | --- | --- |
| `name` | yes | |
| `endpoint` | no | Defaults to `https://api.github.com` |
| `token` | yes | Stored encrypted. Omit it on `PATCH` to keep the stored value. |
| `organization` | one of these two | Organization slug |
| `enterprise` | one of these two | Enterprise slug |
| `rateLimitPerHour` | no | Must be 0 or more |

**Test Connection** (`POST /plugins/gh-copilot/test`) calls the billing summary
endpoint for the organization, or the seats endpoint for the enterprise.

### 2) Add a scope

A connection exposes one scope. Its id is the organization slug, the enterprise
slug, or `enterprise/organization` when both are set. Browse it with
`GET /plugins/gh-copilot/connections/{id}/remote-scopes`.

A scope config can carry `implementationDate` (the Copilot rollout date) and
`baselinePeriodDays` (default 90) for before/after comparisons in the dashboards.

### 3) Collect

Add the scope to a project in Config UI, or run a pipeline directly:

```json
[
  [
    {
      "plugin": "gh-copilot",
      "options": {
        "connectionId": 1,
        "scopeId": "octodemo"
      }
    }
  ]
]
```

Run it daily: GitHub publishes each day's report the following day.

## Dashboards

The dashboards exist in both `grafana/dashboards/mysql/` and
`grafana/dashboards/postgresql/`:

| File | Title |
| --- | --- |
| `github-copilot-adoption.json` | GitHub Copilot Adoption |
| `github-copilot-adoption-by-team.json` | GitHub Copilot Adoption by Team |
| `github-copilot-adoption-by-team-and-user.json` | GitHub Copilot Adoption by Team and User |
| `github-copilot-dora-correlation.json` | GitHub Copilot + DORA Correlation |

See `grafana/dashboards/mysql/GithubCopilotREADME.md` for panel details.

## Errors

- **403 Forbidden**: the token lacks the scope for that endpoint, or the usage
  metrics policy is disabled.
- **404 Not Found** at test time: wrong organization or enterprise slug, or no
  Copilot on it. During collection a 404 or 204 for a single day is skipped (see above).
- **422 Unprocessable Entity**: Copilot metrics are disabled in the organization's settings.
- **429 Too Many Requests**: the client waits for `Retry-After` and retries.
