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

"""Test that eight "[in $month]" panels of the Engineering Overview dashboard leave out the 1st of the next month.

usage: test-month-range.py DASHBOARD_DIR DATABASE_CLIENT...
  test-month-range.py grafana/dashboards/mysql mysql -h127.0.0.1 -uroot -padmin
  test-month-range.py grafana/dashboards/postgresql psql "$DB_URL"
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


def main():
    sql = [f'create table project_mapping(project_name {ID}, {QUOTED_TABLE} {ID}, row_id {ID});',
           f'create table pull_requests(id {ID}, base_repo_id {ID}, created_date {TIME}, merged_date {TIME});',
           f'create table boards(id {ID});',
           f'create table board_issues(board_id {ID}, issue_id {ID});',
           f'create table issues(id {ID}, type {ID}, priority {ID}, status {ID}, epic_key {ID}, '
           f'created_date {TIME}, resolution_date {TIME}, lead_time_minutes bigint);',
           f'create table issue_changelogs(issue_id {ID}, field_name {ID}, original_from_value {ID}, original_to_value {ID});',
           f'create table commits(sha {ID}, author_name {ID}, authored_date {TIME});',
           f'create table repo_commits(repo_id {ID}, commit_sha {ID});']

    # A 30-day month, the end of a year and February in a leap year. In all three the 1st, the 2nd, the last day
    # and the 1st of the next month are weekdays, which "Coding Days %" needs.
    months = [dt.datetime(2026, 9, 1), dt.datetime(2026, 12, 1), dt.datetime(2028, 2, 1)]
    for month in months:
        name = f'{month:%F}'
        sql += [f"insert into project_mapping values('{name}', 'repos', 'repo {name}');",
                f"insert into project_mapping values('{name}', 'boards', 'board {name}');",
                f"insert into boards values('board {name}');"]
        # In the month: first, second_day and last. Outside: before, after and after_9h.
        first, second_day = month, month.replace(day=2, hour=10)
        after = (month + dt.timedelta(days=31)).replace(day=1)
        after_9h = after.replace(hour=9)
        before, last = first - dt.timedelta(seconds=1), after - dt.timedelta(seconds=1)
        hours6, days5 = dt.timedelta(hours=6), dt.timedelta(days=5)

        for created, merged in (
                (first, first + hours6), (second_day, second_day + hours6), (last, last + hours6),
                (before, last), (before, after), (after, after + days5), (after_9h, after_9h + days5)):
            sql.append(f"insert into pull_requests values('pr{len(sql)}', 'repo {name}', '{created}', '{merged}');")

        for kind, created, resolved, lead_days, epic, sprint_changed in (
                ('BUG', first, None, 0, '', True), ('BUG', second_day, None, 0, '', False),
                ('BUG', second_day, last, 90, '', False), ('BUG', last, None, 0, '', False),
                ('BUG', after, None, 0, '', True), ('BUG', after_9h, None, 0, '', True),
                ('REQUIREMENT', before, first, 1, 'EPIC-1', False), ('REQUIREMENT', before, second_day, 2, 'EPIC-1', False),
                ('REQUIREMENT', before, last, 3, '', False), ('REQUIREMENT', before, before, 50, '', False),
                ('REQUIREMENT', before, after, 10, '', False), ('REQUIREMENT', before, after_9h, 10, '', False)):
            issue = f'issue{len(sql)}'
            status, resolution = ('DONE', f"'{resolved}'") if resolved else ('TODO', 'null')
            sql += [f"insert into issues values('{issue}', '{kind}', 'High', '{status}', '{epic}', '{created}', "
                    f'{resolution}, {lead_days * 1440});',
                    f"insert into board_issues values('board {name}', '{issue}');"]
            if sprint_changed:
                sql.append(f"insert into issue_changelogs values('{issue}', 'Sprint', 'Sprint 1', 'Sprint 2');")

        for author, authored in (('ann', first), ('ann', second_day), ('ann', last), ('bob', second_day),
                                 ('cy', before), ('cy', after), ('cy', after_9h)):
            sha = f'sha{len(sql)}'
            sql += [f"insert into commits values('{sha}', '{author}', '{authored}');",
                    f"insert into repo_commits values('repo {name}', '{sha}');"]
    run('\n'.join(sql))

    # Expected value in each of the months, and in a month without data
    for title, want, want_empty in (
            ('PRs merged [in $month]', [3], [0]),                    # on the 1st, on the 2nd and in the last second
            ('Mean Time to Merge [in $month]', [0.25], ['NULL']),    # 3 PRs created in the month, 6 hours each
            ('Critical Defects Identified [in $month]', [4], [0]),   # 4 bugs created in the month
            ('Mean Issue Lead Time in Days [Issues Resolved in $month]', [2], ['NULL']),  # (1 + 2 + 3) / 3
            ('Number of Developers [in $month]', [2], [0]),          # ann and bob
            ('On-time Delivery [in $month]', [75], ['NULL']),        # 1 of the 4 bugs changed sprint
            ('Coding Days % [in $month]', [66.67], ['NULL']),        # (3 + 1) author-days / (2 authors * 3 days)
            ('Work Done % [in $month]', [1, 2, 1], [0, 0, 0])):      # bugs, with an epic, without an epic
        for project, month, expected in [(f'{m:%F}', f'{m:%F}', want) for m in months] + [
                (f'{months[0]:%F}', '2001-01-01', want_empty)]:
            rows = run(panel_sql(title, project=project, month=month, priority='High', type='REQUIREMENT'))
            if title.startswith('On-time'):
                rows = [row[1:] for row in rows]  # the first column is the current time
            check(title, month, rows, [expected])


run(f"create {'schema' if PG else 'database'} {SCHEMA};", inside=False)
try:
    main()
finally:
    run(f"drop {'schema' if PG else 'database'} {SCHEMA} {'cascade' if PG else ''};", inside=False)
print(f'{results.count(True)} of {len(results)} checks passed')
sys.exit(0 if results and all(results) else 1)
