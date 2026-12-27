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

"""Test that the 17 "[Previous Week]" panels of the Weekly Community Retro dashboard cover Monday to Sunday.

usage: test-previous-week.py DASHBOARD_DIR DATABASE_CLIENT...
  test-previous-week.py grafana/dashboards/mysql mysql -h127.0.0.1 -uroot -padmin
  test-previous-week.py grafana/dashboards/postgresql psql "$DB_URL"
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
DASHBOARD = 'weekly-community-retro.json'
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


def panel_sql(panel, **variables):
    """The title and the SQL of a panel, taken from the dashboard file, with the Grafana variables filled in."""
    found = [p for p in json.load(open(os.path.join(DIR, DASHBOARD)))['panels'] if p.get('id') == panel]
    if len(found) != 1:
        raise SystemExit(f'FAIL: {len(found)} panels have the id {panel}')
    title = f"{found[0]['title']} (panel {panel})"
    sql = found[0]['targets'][0]['rawSql']
    for name, value in variables.items():
        sql = sql.replace('${%s:csv}' % name, value).replace('${%s}' % name, f"'{value}'")
        sql = sql.replace('${%s:singlequote}' % name, f"'{value}'").replace(f'${name}', value)
    if '$' in sql:
        raise SystemExit(f'FAIL: "{title}" has a variable this test does not know:\n{sql}')
    return title, sql.rstrip().rstrip(';') + ';'


def check(title, case, got, want):
    """Compare all rows; numbers are rounded to two decimals."""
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


# None is the real clock. The others are a Monday after a week with a leap day, a Tuesday after a week across New Year,
# a Wednesday and the last hour of a Sunday.
CLOCKS = [None, dt.datetime(2028, 3, 6, 6), dt.datetime(2027, 1, 5, 6), dt.datetime(2026, 12, 23, 6),
          dt.datetime(2026, 12, 27, 23)]


def main():
    sql = [f'create table boards(id {ID});', f'create table board_issues(board_id {ID}, issue_id {ID});',
           f'create table accounts(id {ID}, organization {ID});',
           f'create table issues(id {ID}, issue_key {ID}, url {ID}, title {ID}, type {ID}, status {ID}, '
           f'creator_id {ID}, creator_name {ID}, created_date {TIME});',
           f'create table issue_comments(id {ID}, issue_id {ID}, body {ID}, created_date {TIME});',
           f'create table pull_requests(id {ID}, pull_request_key {ID}, url {ID}, title {ID}, status {ID}, '
           f'base_repo_id {ID}, author_id {ID}, author_name {ID}, created_date {TIME}, merged_date {TIME});']
    for number, clock in enumerate(CLOCKS):
        today = clock or dt.datetime.fromisoformat(run('select current_date;')[0][0])
        monday = today.replace(hour=0) - dt.timedelta(days=today.weekday())
        first, last = monday - dt.timedelta(days=7), monday - dt.timedelta(seconds=1)
        before, middle, noon = first - dt.timedelta(seconds=1), first + dt.timedelta(days=2.5), monday.replace(hour=12)
        sql += [f"insert into boards values('repo{number}');",
                f"insert into accounts values('Dev{number}', 'our org');"]
        # One issue and one PR per row, both by the same person. The numbers are the days until the first comment and
        # until the merge, None is never. Dev belongs to our org, the others are the community. The rows before the
        # week and those of this Monday must not count, but Ann's first row means that she is not new in the week.
        for name, created, commented, merged in (
                ('Ann', before, None, None), ('Hal', before, 50, 50),
                ('Bob', first, 1, 1), ('Fay', first, None, None), ('Ann', middle, 2, 3), ('Dev', middle, 1, 1),
                ('Kim', middle, 6, 3), ('Gus', last, 3, 5), ('Cy', last, None, None),
                ('Dora', monday, 50, 50), ('Eve', monday, None, None), ('Jon', noon, None, None)):
            row, person = f'row{len(sql)}', f'{name}{number}'
            merge = f"'{created + dt.timedelta(days=merged)}'" if merged else 'null'
            sql += [f"insert into issues values('{row}', '{person}', '', '', 'BUG', '', '{person}', '{person}', "
                    f"'{created}');",
                    f"insert into board_issues values('repo{number}', '{row}');",
                    f"insert into pull_requests values('{row}', '{person}', '', '', '', 'repo{number}', '{person}', "
                    f"'{person}', '{created}', {merge});"]
            if commented:
                comment = created + dt.timedelta(days=commented)
                sql.append(f"insert into issue_comments values('{row}', '{row}', '', '{comment}');")
    run('\n'.join(sql))

    # Panel id (two panels have the same title), expected value or names, and the value for a repo without data
    for panel, want, want_empty in (
            (6, 7, 0),                                          # new issues
            (22, 6, 0),                                         # the same without Dev
            (23, 0.86, 'NULL'),                                 # 6 / 7
            (45, ['Bob', 'Cy', 'Dev', 'Fay', 'Gus', 'Kim'], []),  # first issue ever
            (24, 0.67, 'NULL'),                                 # 4 of the 6 community issues have a comment
            (25, ['Cy', 'Fay'], []),                            # no comment
            (26, 3, 'NULL'),                                    # (1 + 2 + 6 + 3) / 4 days
            (28, ['Ann', 'Bob', 'Gus', 'Kim'], []),             # commented
            (31, 7, 0),                                         # new PRs
            (34, 6, 0),                                         # the same without Dev
            (35, 0.86, 'NULL'),                                 # 6 / 7
            (36, 4, 0),                                         # merged community PRs
            (39, 3, 'NULL'),                                    # (1 + 3 + 3 + 5) / 4 days
            (46, ['Bob', 'Dev', 'Gus', 'Kim'], []),             # merged and first PR ever
            (37, 0.67, 'NULL'),                                 # 4 / 6
            (51, ['Cy', 'Fay'], []),                            # not merged
            (33, ['Ann', 'Bob', 'Gus', 'Kim'], [])):            # merged, by author
        for number, clock in [*enumerate(CLOCKS), ('empty', None)]:
            title, query = panel_sql(panel, repo_id=f'repo{number}', issue_type='BUG', org='our org')
            rows, expected = run_at(clock, query), want_empty if number == 'empty' else want
            if isinstance(expected, list):  # a list of people: compare the names, which are in the first column
                rows, expected = sorted(row[:1] for row in rows), [[f'{name}{number}'] for name in expected]
            else:
                expected = [[expected]]
            check(title, 'repo without data' if number == 'empty' else clock or 'today', rows, expected)


run(f"create {'schema' if PG else 'database'} {SCHEMA};", inside=False)
try:
    main()
finally:
    run(f"drop {'schema' if PG else 'database'} {SCHEMA} {'cascade' if PG else ''};", inside=False)
print(f'{results.count(True)} of {len(results)} checks passed')
sys.exit(0 if results and all(results) else 1)
