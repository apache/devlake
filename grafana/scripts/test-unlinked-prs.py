#!/usr/bin/env python3
# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Test the two "Unlinked PRs" panels of the Engineering Overview dashboard.

usage: test-unlinked-prs.py DASHBOARD_DIR DATABASE_CLIENT...
  test-unlinked-prs.py grafana/dashboards/mysql mysql -h127.0.0.1 -uroot -padmin
  test-unlinked-prs.py grafana/dashboards/postgresql psql "$DB_URL"
needs: Python 3 and the mysql or psql client ("docker exec -i CONTAINER mysql ..." works too)

The invented data goes into a new database (MySQL) or schema (PostgreSQL) with a random name, which is
dropped at the end. The queries only see that one, never existing DevLake tables. Use a throwaway server
all the same.
"""
import datetime as dt, json, os, re, subprocess, sys, uuid

if len(sys.argv) < 3:
    sys.exit(__doc__)
DIR, *CLIENT = sys.argv[1:]
PG = os.path.basename(os.path.abspath(DIR)) == 'postgresql'
DASHBOARD = 'engineering-overview.json'
SCHEMA = 'dashboard_test_' + uuid.uuid4().hex
TIME, ID = 'timestamptz' if PG else 'datetime(3)', 'varchar(255)'
QUOTED_TABLE = '"table"' if PG else '`table`'
results = []


def run(sql, inside=True):
    """Run SQL in one client session and return the rows. NULL comes back as 'NULL'."""
    if PG:
        setup = "\\set QUIET on\n\\set ON_ERROR_STOP on\n\\pset tuples_only on\n\\pset format unaligned\n" \
                "\\pset fieldsep '\\t'\n\\pset null NULL\nset time zone 'UTC';\n"
        setup += f'set search_path to {SCHEMA};\n' if inside else ''
    else:
        setup = "set time_zone = '+00:00';\n" + (f'use {SCHEMA};\n' if inside else '')
    done = subprocess.run(CLIENT + ([] if PG else ['-N']), input=setup + sql, capture_output=True, text=True)
    if done.returncode:
        raise SystemExit(f'FAIL: {done.stderr}\n{sql[:2000]}')
    return [line.split('\t') for line in done.stdout.splitlines()]


def panel_sql(title, time_range, **variables):
    """The SQL of a panel, taken from the dashboard file, with the Grafana variables filled in."""
    found = [p for p in json.load(open(os.path.join(DIR, DASHBOARD)))['panels'] if p.get('title') == title]
    if len(found) != 1:
        raise SystemExit(f'FAIL: {len(found)} panels are called "{title}"')
    sql = found[0]['targets'][0]['rawSql']
    for name, value in variables.items():
        sql = sql.replace('${%s:csv}' % name, value).replace('${%s}' % name, f"'{value}'")
        sql = sql.replace('${%s:singlequote}' % name, f"'{value}'").replace(f'${name}', value)
    span = [f"TIMESTAMP '{t}'" for t in time_range]
    sql = re.sub(r'\$__timeFilter\((\w+)\)', lambda m: '%s BETWEEN %s AND %s' % (m[1], *span), sql)
    sql = sql.replace('$__timeFrom()', span[0])
    if '$' in sql:
        raise SystemExit(f'FAIL: "{title}" has a variable this test does not know:\n{sql}')
    return sql.rstrip().rstrip(';') + ';'


def check(title, case, got, want):
    """Compare all rows; numbers are rounded to two decimals. No rows at all is a failure too."""
    def tidy(cell):
        return str(round(float(cell), 2)) if re.fullmatch(r'-?\d+(\.\d+)?', str(cell)) else str(cell)
    got, want = [[tidy(c) for c in row] for row in got], [[tidy(c) for c in row] for row in want]
    print(f"{'ok  ' if got == want else 'FAIL'} {title} | {case} | got {got}, want {want}")
    results.append(got == want)


def main():
    sql = [f'create table pull_requests(id {ID}, base_repo_id {ID}, created_date {TIME}, sub_project {ID});',
           f'create table pull_request_issues(pull_request_id {ID}, issue_id {ID});',
           f'create table project_mapping(project_name {ID}, {QUOTED_TABLE} {ID}, row_id {ID});']

    def pr(project, created, issues):
        name = f'pr{len(sql)}'
        sql.append(f"insert into pull_requests values('{name}', 'repo {project}', '{created}', null);")
        sql.extend(f"insert into pull_request_issues values('{name}', 'issue {i}');" for i in range(issues))

    # A 30-day month, the end of a year and February in a leap year
    months = [dt.datetime(2026, 9, 1), dt.datetime(2026, 12, 1), dt.datetime(2028, 2, 1)]
    for month in months:
        mixed, linked = f'mixed {month:%F}', f'linked {month:%F}'
        after = (month + dt.timedelta(days=31)).replace(day=1)
        second = dt.timedelta(seconds=1)
        for project in (mixed, linked):
            sql.append(f"insert into project_mapping values('{project}', 'repos', 'repo {project}');")
        # mixed: 10 PRs in the month. The first and the last are not linked, 8 are linked, one of them to 3 issues.
        pr(mixed, month, 0)
        pr(mixed, after - second, 0)
        for day in range(2, 10):
            pr(mixed, month.replace(day=day), 3 if day == 5 else 1)
        # Not in the month: one PR a second before it, two on the 1st of the next month. None is linked.
        for created in (month - second, after, after.replace(hour=9)):
            pr(mixed, created, 0)
        # linked: 4 PRs, all linked
        for day in range(2, 6):
            pr(linked, month.replace(day=day), 1)
    run('\n'.join(sql))

    panel, chart = 'Unlinked PRs % [in $month]', 'Unlinked PRs Ratio over Month'
    for month in months:
        name, after = f'{month:%F}', (month + dt.timedelta(days=31)).replace(day=1)
        # The chart starts at the first full month of the selected time range
        time_range = (month - dt.timedelta(days=10), after + dt.timedelta(days=20))
        for project, share, points in (
                # 2 of 10 PRs are not linked, and both PRs of the next month
                (f'mixed {name}', 20, [[name, 'All', 20], [f'{after:%F}', 'All', 100]]),
                (f'linked {name}', 0, [[name, 'All', 0]])):
            check(panel, project, run(panel_sql(panel, time_range, project=project, month=name)), [[share]])
            rows = run(panel_sql(chart, time_range, project=project))
            check(chart, project, sorted([time[:10], *rest] for time, *rest in rows), points)
        # A month without PRs has no share
        rows = run(panel_sql(panel, time_range, project=f'mixed {name}', month='2001-01-01'))
        check(panel, f'mixed {name}, month without PRs', rows, [['NULL']])


run(f"create {'schema' if PG else 'database'} {SCHEMA};", inside=False)
try:
    main()
finally:
    run(f"drop {'schema' if PG else 'database'} {SCHEMA} {'cascade' if PG else ''};", inside=False)
print(f'{results.count(True)} of {len(results)} checks passed')
sys.exit(0 if results and all(results) else 1)
