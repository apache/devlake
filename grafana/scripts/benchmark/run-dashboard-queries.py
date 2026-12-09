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

"""Run every rawSql target of the PostgreSQL Grafana dashboards against a DevLake
database, expanding Grafana macros and variables roughly the way Grafana does
with the dashboard defaults ("All" for multi-value variables, the dashboard's
default time range), and report the best wall time of each query.

The JSON output also holds an md5 digest of each result set, so two runs (for
example before and after a query rewrite) can be compared for equal results.

usage: run-dashboard-queries.py DSN DASHBOARD_DIR OUT.json [--project NAME]
         [--only a.json,b.json] [--timeout SECONDS] [--repeat N] [--now YYYY-MM-DD]
needs: pip install psycopg2-binary
"""
import argparse, json, glob, os, re, sys, time, datetime as dt
import psycopg2

ap = argparse.ArgumentParser()
ap.add_argument('dsn'); ap.add_argument('dir'); ap.add_argument('out')
ap.add_argument('--project', default='proj_0')
ap.add_argument('--only', default='')
ap.add_argument('--timeout', type=int, default=120)
ap.add_argument('--repeat', type=int, default=2)
ap.add_argument('--now', default='', help='pin "now" for reproducible time ranges')
a = ap.parse_args()

conn = psycopg2.connect(a.dsn); conn.autocommit = True
cur = conn.cursor()
cur.execute(f"SET statement_timeout = '{a.timeout}s'")
NOW = (dt.datetime.fromisoformat(a.now).replace(tzinfo=dt.timezone.utc) if a.now
       else dt.datetime.now(dt.timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0))

def parse_rel(s):
    if s == 'now': return NOW
    m = re.match(r'now-(\d+)([smhdwMy])(?:/\w)?$', s)
    if not m: return NOW - dt.timedelta(days=180)
    n, u = int(m.group(1)), m.group(2)
    days = {'s': 1/86400, 'm': 1/1440, 'h': 1/24, 'd': 1, 'w': 7, 'M': 30, 'y': 365}[u]
    return NOW - dt.timedelta(days=n*days)

def q(v): return "'" + str(v).replace("'", "''") + "'"

def fmt(vals, f, multi):
    if f in ('csv', 'raw', 'text'): return ','.join(map(str, vals))
    if f in ('singlequote', 'sqlstring'): return ','.join(q(v) for v in vals)
    if f == 'pipe': return '|'.join(map(str, vals))
    # default formatting for SQL datasources
    return ','.join(q(v) for v in vals) if multi or len(vals) != 1 else str(vals[0])

def expand(sql, vars_, frm, to):
    sql = re.sub(r'\$__timeFilter\(([^)]*)\)', lambda m: f"{m.group(1)} BETWEEN '{frm.isoformat()}' AND '{to.isoformat()}'", sql)
    sql = sql.replace('$__timeFrom()', f"'{frm.isoformat()}'").replace('$__timeTo()', f"'{to.isoformat()}'")
    sql = sql.replace('${__from}', str(int(frm.timestamp()*1000))).replace('${__to}', str(int(to.timestamp()*1000)))
    sql = sql.replace('$__from', str(int(frm.timestamp()*1000))).replace('$__to', str(int(to.timestamp()*1000)))
    sql = re.sub(r'\$__timeGroupAlias\(([^,]+),[^)]*\)', r"date_trunc('day', \1) AS time", sql)
    sql = re.sub(r'\$__timeGroup\(([^,]+),[^)]*\)', r"date_trunc('day', \1)", sql)
    def rep(m):
        name, f = m.group(1) or m.group(3), m.group(2)
        if name not in vars_: return m.group(0)
        vals, multi = vars_[name]
        return fmt(vals, f, multi)
    return re.sub(r'\$\{(\w+)(?::(\w+))?\}|\$(\w+)', rep, sql)

def resolve_vars(d, frm, to):
    vars_ = {}
    for v in d.get('templating', {}).get('list', []):
        name, typ = v['name'], v.get('type')
        multi = bool(v.get('multi'))
        cur_val = v.get('current', {}).get('value')
        if name == 'project':
            vars_[name] = ([a.project], multi); continue
        if typ in ('custom', 'textbox', 'constant', 'interval'):
            val = cur_val if cur_val not in (None, '') else v.get('query', '')
            vars_[name] = (val if isinstance(val, list) else [val], multi); continue
        if typ != 'query': continue
        wants_all = cur_val in ('$__all', ['$__all']) or (v.get('includeAll') and not cur_val)
        if wants_all and v.get('allValue') is not None and v.get('allValue') != '$__all':
            vars_[name] = ([v['allValue']], False); continue
        qry = v.get('query'); qry = qry.get('query') if isinstance(qry, dict) else qry
        vals = []
        try:
            cur.execute(expand(qry, vars_, frm, to))
            vals = [str(r[0]) for r in cur.fetchall() if r[0] is not None]
        except Exception as e:
            pass
        rx = v.get('regex')
        if rx:
            rxs = rx.strip('/')
            out = []
            for x in vals:
                mm = re.search(rxs.replace('(?<', '(?P<'), x)
                if mm:
                    gd = mm.groupdict()
                    out.append(gd.get('value') or (mm.group(1) if mm.groups() else x))
            vals = out
        if not wants_all:
            if cur_val not in (None, '', [], ['']):
                vals = cur_val if isinstance(cur_val, list) else [cur_val]
            else:
                vals = vals[:1]
        vars_[name] = (vals or [''], multi or wants_all)
    return vars_

def panels(d):
    for p in d.get('panels', []):
        yield p
        for c in p.get('panels', []): yield c

results = []
files = sorted(glob.glob(os.path.join(a.dir, '*.json')))
only = set(x for x in a.only.split(',') if x)
for f in files:
    base = os.path.basename(f)
    if only and base not in only: continue
    d = json.load(open(f))
    t = d.get('time', {})
    frm, to = parse_rel(t.get('from', 'now-6M')), parse_rel(t.get('to', 'now'))
    vars_ = resolve_vars(d, frm, to)
    for p in panels(d):
        for tg in p.get('targets', []) or []:
            sql = tg.get('rawSql')
            if not sql: continue
            sql = expand(sql, vars_, frm, to)
            best, err, rows, digest = None, None, None, None
            for i in range(a.repeat):
                t0 = time.perf_counter()
                try:
                    cur.execute(sql); data = cur.fetchall(); rows = len(data); digest = __import__('hashlib').md5(repr(sorted(map(repr, data))).encode()).hexdigest()
                except Exception as e:
                    err = str(e).splitlines()[0]; conn.rollback() if not conn.autocommit else None
                    break
                el = time.perf_counter() - t0
                best = el if best is None else min(best, el)
            results.append(dict(dashboard=base, panel=p.get('title'), refId=tg.get('refId'), ms=None if best is None else round(best*1000, 1), rows=rows, digest=digest, error=err, sql=sql))
            print(f"{base:45.45} {str(p.get('title'))[:45]:45} {'ERR '+err[:60] if err else f'{best*1000:10.1f} ms'}", flush=True)
json.dump(results, open(a.out, 'w'), indent=1)
