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

"""Test the "Issue Response Rate within SLA [Last Month]" panel of the Contributor Experience dashboard, and that
comments by bots are not answers in this panel, "Time To Initial Issue Response" and "Time to Initial PR Review".

usage: test-issue-response-rate.py DASHBOARD_DIR DATABASE_CLIENT...
  test-issue-response-rate.py grafana/dashboards/mysql mysql -h127.0.0.1 -uroot -padmin
  test-issue-response-rate.py grafana/dashboards/postgresql psql "$DB_URL"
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
        values = [value] if isinstance(value, str) else value
        csv, quoted = ','.join(values), ','.join(f"'{v}'" for v in values)
        sql = sql.replace('${%s:csv}' % name, csv).replace('${%s}' % name, quoted)
        sql = sql.replace('${%s:singlequote}' % name, quoted).replace(f'${name}', csv)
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
    title = 'Issue Response Rate within SLA [Last Month]'
    issue_days, pr_days = 'Time To Initial Issue Response [Last Month]', 'Time to Initial PR Review  [Last Month]'
    sql = [f'create table boards(id {ID});', f'create table board_issues(board_id {ID}, issue_id {ID});',
           f'create table issues(id {ID}, url {ID}, title {ID}, created_date {TIME});',
           f'create table issue_comments(id {ID}, issue_id {ID}, body {ID}, account_id {ID}, created_date {TIME});',
           f'create table pull_requests(id {ID}, url {ID}, title {ID}, base_repo_id {ID}, created_date {TIME});',
           f'create table pull_request_comments(id {ID}, pull_request_id {ID}, account_id {ID}, created_date {TIME});',
           f'create table accounts(id {ID} primary key, is_bot boolean default false);',
           "insert into accounts values('person', false), ('bot', true), ('flag is NULL', null);"]

    def issue(board, created, *comments):
        """An issue and a PR with the same comments, each given as hours after creation or as (hours, account)."""
        name = f'issue{len(sql)}'
        sql.extend([f"insert into issues values('{name}', '', '', '{created}');",
                    f"insert into board_issues values('{board}', '{name}');",
                    f"insert into pull_requests values('{name}', '', '', '{board}', '{created}');"])
        for comment in comments:
            hours, account = comment if isinstance(comment, tuple) else (comment, 'person')
            account, date = f"'{account}'" if account else 'null', created + dt.timedelta(hours=hours)
            sql.extend([f"insert into issue_comments values('comment{len(sql)}', '{name}', '', {account}, '{date}');",
                        f"insert into pull_request_comments values('comment{len(sql)}', '{name}', {account}, '{date}');"])
        return name

    # Every case is one repo: its issues with their comments, the rate within 24 hours, and the average days until
    # the first answer. Hours are 12 = 0.5 days, 36 = 1.5 days, 48 = 2 days, 240 = 10 days.
    minute = 1 / 60
    bot_cases = [
        ('bot after a minute, person after 10 days', [[(minute, 'bot'), 240]], 0, 10),
        ('bot and person in time', [[(minute, 'bot'), 12]], 100, 0.5),
        ('person, then bot', [[12, (24, 'bot')]], 100, 0.5),
        ('person only', [[12]], 100, 0.5),
        ('bot only', [[(minute, 'bot')]], 0, 'NULL'),
        ('no answer', [[]], 0, 'NULL'),
        # The first item has no answer, so it is missed, but it must not lower the average to 1 day
        ('one bot only, one person after 2 days', [[(minute, 'bot')], [48]], 0, 2),
        ('account without a row', [[(12, 'unknown')]], 100, 0.5),
        ('is_bot is NULL', [[(12, 'flag is NULL')]], 100, 0.5),
        ('comment without an account', [[(12, None)]], 100, 0.5),
        ('bot and person in the same second, person after 36 hours', [[(12, 'bot'), 12], [36]], 50, 1)]

    cases, answer_cases = [], []
    for number, clock in enumerate(CLOCKS):
        today = clock or dt.datetime.fromisoformat(run('select current_date;')[0][0])
        this_month = today.replace(day=1, hour=0)
        end = this_month - dt.timedelta(seconds=1)
        start = end.replace(day=1, hour=0, minute=0, second=0)
        boards = [f'{name}{number}' for name in ('mixed', 'late', 'tie', 'empty', 'undecided')]
        mixed, late, tie, empty, undecided = boards
        sql.extend(f"insert into boards values('{board}');" for board in boards)

        # 10 issues: 3 answered in time, 1 answered after exactly 24 hours, 6 never answered
        issue(mixed, start, 23.9)
        issue(mixed, start.replace(day=10), 1, 50)
        issue(mixed, end, 1)
        issue(mixed, start.replace(day=15), 24)
        for day in range(3, 9):
            issue(mixed, start.replace(day=day))
        # Not created last month, so these must not count
        for board in (mixed, empty):
            issue(board, start - dt.timedelta(seconds=1), 1)
            issue(board, this_month, 1)
        # One never answered, one answered late
        issue(late, start.replace(day=5))
        issue(late, start.replace(day=6), 30)
        # Two first comments in the same second are one answer; the other issue is answered late
        issue(tie, start.replace(day=10), 1, 1)
        issue(tie, start.replace(day=11), 30)

        cases += [(clock, '3 of 10 in time', mixed, '24', 30),
                  (clock, 'SLA not over yet for the 6 unanswered', mixed, '1000000', 100),
                  (clock, 'none in time', late, '24', 0),
                  (clock, 'two comments in the same second', tie, '24', 50),
                  (clock, 'no issues last month', empty, '24', 'NULL')]
        if clock and clock.day == 1:
            # At 06:00 on the 1st: 1 answered in time, 2 open for 25 and for exactly 24 hours, 1 open for 18 hours.
            # The last one is still inside the SLA and left out: 1 of 3.
            issue(undecided, end.replace(hour=4), 1)
            for hour in (5, 6, 12):
                issue(undecided, end.replace(hour=hour, minute=0, second=0))
            cases.append((clock, 'one issue still inside the SLA', undecided, '24', 33.33))
            # 1 answered in time, 1 open for 25 hours, 1 open for 18 hours with a comment by a bot. That one is still
            # inside the SLA and left out: 1 of 2.
            board = f'undecided-bot{number}'
            sql.append(f"insert into boards values('{board}');")
            issue(board, end.replace(hour=4), 1)
            issue(board, end.replace(hour=5, minute=0, second=0))
            issue(board, end.replace(hour=12, minute=0, second=0), (minute, 'bot'))
            cases.append((clock, 'bot answered, still inside the SLA', board, '24', 50))

        for case, (name, issues, rate, days) in enumerate(bot_cases):
            board = f'bot{number}-{case}'
            sql.append(f"insert into boards values('{board}');")
            for comments in issues:
                issue(board, start.replace(day=10), *comments)
            cases.append((clock, name, board, '24', rate))
            answer_cases += [(issue_days, clock, name, board, days), (pr_days, clock, name, board, days)]

        # One issue on two boards counts once: it is missed, the other one is answered in time.
        board, second = f'two-boards{number}', f'second-board{number}'
        sql.extend(f"insert into boards values('{name}');" for name in (board, second))
        shared = issue(board, start.replace(day=10), (minute, 'bot'), 240)
        sql.append(f"insert into board_issues values('{second}', '{shared}');")
        issue(board, start.replace(day=11), 12)
        cases.append((clock, 'one issue on two selected boards', [board, second], '24', 50))
    run('\n'.join(sql))

    for clock, case, board, sla, want in cases:
        check(title, f"{case}, {clock or 'today'}", run_at(clock, panel_sql(title, repo_id=board, iir_sla=sla)), [[want]])
    for title, clock, case, board, want in answer_cases:
        check(title, f"{case}, {clock or 'today'}", run_at(clock, panel_sql(title, repo_id=board)), [[want]])


run(f"create {'schema' if PG else 'database'} {SCHEMA};", inside=False)
try:
    main()
finally:
    run(f"drop {'schema' if PG else 'database'} {SCHEMA} {'cascade' if PG else ''};", inside=False)
print(f'{results.count(True)} of {len(results)} checks passed')
sys.exit(0 if results and all(results) else 1)
