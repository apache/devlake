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

"""Test that six "[Last Month]" panels of the Contributor Experience dashboard cover the last calendar month.

usage: test-last-month.py DASHBOARD_DIR DATABASE_CLIENT...
  test-last-month.py grafana/dashboards/mysql mysql -h127.0.0.1 -uroot -padmin
  test-last-month.py grafana/dashboards/postgresql psql "$DB_URL"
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
DASHBOARD = 'contributor-experience.json'
SCHEMA = 'dashboard_test_' + uuid.uuid4().hex
TIME, ID = 'timestamptz' if PG else 'datetime(3)', 'varchar(255)'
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


def panel_sql(title, **variables):
    """The SQL of a panel, taken from the dashboard file, with the Grafana variables filled in."""
    found = [p for p in json.load(open(os.path.join(DIR, DASHBOARD)))['panels'] if p.get('title') == title]
    if len(found) != 1:
        raise SystemExit(f'FAIL: {len(found)} panels are called "{title}"')
    sql = found[0]['targets'][0]['rawSql']
    for name, value in variables.items():
        sql = sql.replace('${%s:csv}' % name, value).replace('${%s}' % name, f"'{value}'")
        sql = sql.replace('${%s:singlequote}' % name, f"'{value}'").replace(f'${name}', value)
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


def run_at(clock, sql):
    """Run a query with the clock fixed at a time, or unchanged with the real clock if clock is None."""
    if clock and PG:  # PostgreSQL cannot fix its clock, so here the two keywords are replaced in the SQL
        sql = sql.replace('CURRENT_DATE', f"DATE '{clock:%F}'").replace('CURRENT_TIMESTAMP', f"TIMESTAMPTZ '{clock}'")
    elif clock:
        sql = f"set timestamp = unix_timestamp('{clock}');\n{sql}"
    return run(sql)


# None is the real clock. The others are the 1st and the last day of a month, January, and March after a short
# and after a leap February.
CLOCKS = [None, dt.datetime(2026, 12, 1, 6), dt.datetime(2026, 12, 31, 6), dt.datetime(2027, 1, 15, 6),
          dt.datetime(2027, 3, 31, 6), dt.datetime(2028, 3, 1, 6)]


def main():
    sql = [f'create table boards(id {ID});', f'create table board_issues(board_id {ID}, issue_id {ID});',
           f'create table issues(id {ID}, url {ID}, title {ID}, status {ID}, created_date {TIME}, lead_time_minutes bigint);',
           f'create table issue_comments(id {ID}, issue_id {ID}, body {ID}, account_id {ID}, created_date {TIME});',
           f'create table accounts(id {ID} primary key, is_bot boolean);',
           f'create table pull_requests(id {ID}, url {ID}, title {ID}, status {ID}, base_repo_id {ID}, '
           f'created_date {TIME}, closed_date {TIME});',
           f'create table pull_request_comments(id {ID}, pull_request_id {ID}, account_id {ID}, created_date {TIME});']
    for number, clock in enumerate(CLOCKS):
        today = clock or dt.datetime.fromisoformat(run('select current_date;')[0][0])
        this_month = today.replace(day=1, hour=0)
        end = this_month - dt.timedelta(seconds=1)
        start = end.replace(day=1, hour=0, minute=0, second=0)
        sql.append(f"insert into boards values('repo{number}');")
        # One issue and one PR per row. The numbers are days after creation. The first and the last row were not
        # created last month and must not count.
        for created, answered, resolved, reviewed, closed, status in (
                (start - dt.timedelta(seconds=1), 50, 50, 50, 50, 'CLOSED'),
                (start, 1, 4, 0.5, 2, 'MERGED'),
                (start.replace(day=15), 2, 5, 1, 4, 'MERGED'),
                (end, 3, 6, 1.5, 12, 'CLOSED'),
                (this_month, 50, 50, 50, 50, 'CLOSED')):
            name = f'row{len(sql)}'
            comment, review, close = (created + dt.timedelta(days=days) for days in (answered, reviewed, closed))
            sql += [f"insert into issues values('{name}', '', '', 'DONE', '{created}', {resolved * 1440});",
                    f"insert into board_issues values('repo{number}', '{name}');",
                    f"insert into issue_comments values('{name}', '{name}', '', '', '{comment}');",
                    f"insert into pull_requests values('{name}', '', '', '{status}', 'repo{number}', '{created}', '{close}');",
                    f"insert into pull_request_comments values('{name}', '{name}', '', '{review}');"]
    run('\n'.join(sql))

    for title, want in (('Time To Initial Issue Response [Last Month]', 2),       # (1 + 2 + 3) / 3
                        ('Issue Resolution Time [Last Month]', 5),                # (4 + 5 + 6) / 3
                        ('Time to Initial PR Review  [Last Month]', 1),           # (0.5 + 1 + 1.5) / 3
                        ('PR Resolution Time [Last Month]', 6),                   # (2 + 4 + 12) / 3
                        ('PR Resolution Rate within SLA [Last Month]', 66.67),    # 2 of 3 within 7 days
                        ('PR Closed W/O Merging Ratio [Last Month]', 33.33)):     # 1 of 3
        for number, clock in enumerate(CLOCKS):
            rows = run_at(clock, panel_sql(title, repo_id=f'repo{number}', prrt_sla='7'))
            check(title, clock or 'today', rows, [[want]])


run(f"create {'schema' if PG else 'database'} {SCHEMA};", inside=False)
try:
    main()
finally:
    run(f"drop {'schema' if PG else 'database'} {SCHEMA} {'cascade' if PG else ''};", inside=False)
print(f'{results.count(True)} of {len(results)} checks passed')
sys.exit(0 if results and all(results) else 1)
