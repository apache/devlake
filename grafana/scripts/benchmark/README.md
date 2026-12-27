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
# Dashboard query benchmark (PostgreSQL)

Tools to find slow or broken panels in `grafana/dashboards/postgresql` before
users with large data sets do.

1. Create an empty PostgreSQL database and let DevLake migrate it (start the
   server once with `DB_URL` pointing at it).
2. Fill it with synthetic data at the scale of a large organisation. **This
   truncates domain tables; use a throwaway database.**

   ```sh
   psql "$DB_URL" -v ON_ERROR_STOP=1 -f synthetic-data-postgresql.sql
   ```
3. Run every panel query and write timings, errors and result digests:

   ```sh
   pip install psycopg2-binary
   ./run-dashboard-queries.py "$DB_URL" ../../dashboards/postgresql before.json --timeout 60 --now 2026-12-09
   ```

   `--project proj_0` (the default) is the largest synthetic project. Use
   `--only DORA.json,Jira.json` to run selected dashboards.
4. After changing queries, run again into `after.json` and compare: a changed
   query whose `digest` differs returns different rows.

Variable expansion is an approximation of Grafana's, so a few panels fail only
in this harness (for example when a variable has no values because a plugin
has no data). Check an error by hand before treating it as a dashboard bug.
