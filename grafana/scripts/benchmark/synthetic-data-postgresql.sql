-- Licensed to the Apache Software Foundation (ASF) under one or more
-- contributor license agreements.  See the NOTICE file distributed with
-- this work for additional information regarding copyright ownership.
-- The ASF licenses this file to You under the Apache License, Version 2.0
-- (the "License"); you may not use this file except in compliance with
-- the License.  You may obtain a copy of the License at
--
--     http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing, software
-- distributed under the License is distributed on an "AS IS" BASIS,
-- WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
-- See the License for the specific language governing permissions and
-- limitations under the License.

-- Synthetic DevLake domain-layer data at "large org" scale:
-- 7000 GitLab projects, 1000 Jira boards, 40 DevLake projects (proj_0 is the
-- largest), 2M issues, 1.5M merge requests, 3M commits, 2M pipelines, 6M jobs,
-- 200k deployments, 30k incidents. Takes about 5 minutes and 15 GB of disk.
--
-- WARNING: this TRUNCATEs DevLake domain tables. Only run it against a
-- throwaway database that DevLake has migrated, never against real data:
--   psql "$DB_URL" -v ON_ERROR_STOP=1 -f synthetic-data-postgresql.sql
SET synchronous_commit = off;
SELECT setseed(0.42);
TRUNCATE project_mapping, repos, cicd_scopes, boards, issues, board_issues, issue_changelogs, sprints, sprint_issues,
  pull_requests, commits, repo_commits, pull_request_commits, pull_request_comments, cicd_pipelines, cicd_tasks,
  cicd_deployments, cicd_deployment_commits, incidents, project_pr_metrics, project_incident_deployment_relationships,
  accounts, issue_assignees, pull_request_issues, issue_worklogs, cicd_pipeline_commits;

-- projects are uneven: project i gets weight ~ 1/(i+1)
CREATE TEMP TABLE proj AS SELECT 'proj_'||i AS name, i FROM generate_series(0,39) i;

INSERT INTO repos(id,name,url,created_date)
SELECT 'gitlab:GitlabProject:1:'||r, 'group/repo'||r, 'https://gitlab.example.com/group/repo'||r, now()-interval '5 years'
FROM generate_series(1,7000) r;
INSERT INTO cicd_scopes(id,name,url) SELECT id,name,url FROM repos;
INSERT INTO project_mapping(project_name,"table",row_id)
SELECT 'proj_'||(floor(power(random(),2)*40))::int, t, 'gitlab:GitlabProject:1:'||r
FROM generate_series(1,7000) r CROSS JOIN (VALUES ('repos'),('cicd_scopes')) v(t);
-- make repos & cicd_scopes map to the same project
UPDATE project_mapping pm SET project_name = x.project_name FROM project_mapping x
 WHERE pm."table"='cicd_scopes' AND x."table"='repos' AND x.row_id=pm.row_id;

INSERT INTO boards(id,name,url,type) SELECT 'jira:JiraBoard:1:'||b, 'Board '||b, 'https://jira.example.com/b/'||b, 'scrum' FROM generate_series(1,1000) b;
INSERT INTO project_mapping(project_name,"table",row_id)
SELECT 'proj_'||(floor(power(random(),2)*40))::int, 'boards', 'jira:JiraBoard:1:'||b FROM generate_series(1,1000) b;

INSERT INTO accounts(id,full_name,user_name,email) SELECT 'gitlab:GitlabAccount:1:'||a,'User '||a,'user'||a,'user'||a||'@example.com' FROM generate_series(1,20000) a;

-- 2M issues, ~2000 per board
INSERT INTO issues(id,url,issue_key,title,type,original_type,status,original_status,created_date,resolution_date,updated_date,priority,assignee_id,assignee_name,creator_id,story_point,lead_time_minutes,original_project,is_subtask)
SELECT 'jira:JiraIssue:1:'||i, 'https://jira.example.com/i/'||i, 'K-'||i, 'Issue '||i,
  (ARRAY['BUG','REQUIREMENT','REQUIREMENT','TASK','INCIDENT','EPIC'])[1+floor(random()*6)::int],
  'Story',
  s, s,
  cd, CASE WHEN s='DONE' THEN cd + random()*interval '60 days' END, cd + interval '61 days',
  (ARRAY['High','Medium','Low'])[1+floor(random()*3)::int],
  'jira:JiraAccount:1:'||floor(random()*20000)::int, 'User', 'jira:JiraAccount:1:'||floor(random()*20000)::int,
  floor(random()*8), floor(random()*80000), 'P'||(i%1000), random()<0.2
FROM (SELECT i, now() - random()*interval '3 years' AS cd,
             (ARRAY['DONE','DONE','DONE','IN_PROGRESS','TODO'])[1+floor(random()*5)::int] AS s
      FROM generate_series(1,2000000) i) x;
INSERT INTO board_issues(board_id,issue_id) SELECT 'jira:JiraBoard:1:'||(1+i%1000), 'jira:JiraIssue:1:'||i FROM generate_series(1,2000000) i;
INSERT INTO board_issues(board_id,issue_id) SELECT 'jira:JiraBoard:1:'||(1+(i*7)%1000), 'jira:JiraIssue:1:'||i FROM generate_series(1,2000000,10) i ON CONFLICT DO NOTHING;
INSERT INTO issue_assignees(issue_id,assignee_id,assignee_name) SELECT id,assignee_id,'User' FROM issues;

INSERT INTO issue_changelogs(id,issue_id,author_id,field_id,field_name,from_value,to_value,original_from_value,original_to_value,created_date)
SELECT 'jira:JiraIssueChangelogItem:1:'||i||':'||k, 'jira:JiraIssue:1:'||i, 'u', 'status', 'status',
  (ARRAY['TODO','IN_PROGRESS','IN_PROGRESS'])[k], (ARRAY['IN_PROGRESS','DONE','DONE'])[k], 'a','b',
  now() - random()*interval '3 years'
FROM generate_series(1,2000000) i, generate_series(1,2) k;

INSERT INTO sprints(id,name,status,started_date,ended_date,completed_date,original_board_id)
SELECT 'jira:JiraSprint:1:'||(b*100+s), 'S'||s, CASE WHEN s=50 THEN 'ACTIVE' ELSE 'CLOSED' END,
  now()-((51-s)*interval '14 days'), now()-((50-s)*interval '14 days'), now()-((50-s)*interval '14 days'), 'jira:JiraBoard:1:'||b
FROM generate_series(1,1000) b, generate_series(1,50) s;
INSERT INTO sprint_issues(sprint_id,issue_id) SELECT 'jira:JiraSprint:1:'||((1+i%1000)*100 + 1+ (i/1000)%50), 'jira:JiraIssue:1:'||i FROM generate_series(1,2000000) i;

-- 1.5M merge requests over 7000 repos
INSERT INTO pull_requests(id,base_repo_id,head_repo_id,status,original_status,title,url,author_id,author_name,pull_request_key,created_date,merged_date,closed_date,merge_commit_sha,base_ref,head_ref,additions,deletions,type,is_draft)
SELECT 'gitlab:GitlabMergeRequest:1:'||p, 'gitlab:GitlabProject:1:'||(1+p%7000), 'gitlab:GitlabProject:1:'||(1+p%7000),
  st, st, 'MR '||p, 'u', 'gitlab:GitlabAccount:1:'||floor(random()*20000)::int, 'User', p, cd,
  CASE WHEN st='MERGED' THEN cd+random()*interval '10 days' END,
  CASE WHEN st<>'OPEN' THEN cd+random()*interval '10 days' END,
  md5('m'||p), 'main', 'feat/'||p, floor(random()*500), floor(random()*200), '', false
FROM (SELECT p, now()-random()*interval '3 years' cd, (ARRAY['MERGED','MERGED','MERGED','CLOSED','OPEN'])[1+floor(random()*5)::int] st
      FROM generate_series(1,1500000) p) x;

-- 3M commits
INSERT INTO commits(sha,additions,deletions,message,author_name,author_email,authored_date,author_id,committer_name,committer_email,committed_date,committer_id)
SELECT md5('c'||c), floor(random()*300), floor(random()*100), 'msg', 'User', 'user'||(c%20000)||'@example.com', d, 'user'||(c%20000)||'@example.com','User','x',d,'x'
FROM (SELECT c, now()-random()*interval '3 years' d FROM generate_series(1,3000000) c) x;
INSERT INTO repo_commits(repo_id,commit_sha) SELECT 'gitlab:GitlabProject:1:'||(1+((c+1)/2)%7000), md5('c'||c) FROM generate_series(1,3000000) c;
-- 2 commits per MR; commit c belongs to MR (c+1)/2
INSERT INTO pull_request_commits(commit_sha,pull_request_id,commit_author_name,commit_authored_date)
SELECT md5('c'||c), 'gitlab:GitlabMergeRequest:1:'||((c+1)/2), 'User', now()-random()*interval '3 years' FROM generate_series(1,3000000) c;
INSERT INTO pull_request_comments(id,body,account_id,created_date,pull_request_id,type)
SELECT 'gitlab:GitlabMrNote:1:'||n, 'lgtm', 'gitlab:GitlabAccount:1:'||(n%20000), now()-random()*interval '3 years', 'gitlab:GitlabMergeRequest:1:'||(1+n%1500000), 'NORMAL'
FROM generate_series(1,3000000) n;

-- 2M pipelines, 3 jobs each = 6M tasks
INSERT INTO cicd_pipelines(id,name,result,status,original_status,original_result,type,environment,created_date,started_date,finished_date,duration_sec,queued_duration_sec,cicd_scope_id,is_child)
SELECT 'gitlab:GitlabPipeline:1:'||p, 'pipe', res, 'DONE','success','success',
  CASE WHEN p%10=0 THEN 'DEPLOYMENT' ELSE 'BUILD' END, CASE WHEN p%10=0 THEN 'PRODUCTION' ELSE '' END,
  d, d, d+interval '10 min', 600, 10, 'gitlab:GitlabProject:1:'||(1+p%7000), false
FROM (SELECT p, now()-random()*interval '3 years' d, CASE WHEN random()<0.85 THEN 'SUCCESS' ELSE 'FAILURE' END res FROM generate_series(1,2000000) p) x;
INSERT INTO cicd_tasks(id,name,pipeline_id,result,status,type,environment,created_date,started_date,finished_date,duration_sec,cicd_scope_id)
SELECT 'gitlab:GitlabJob:1:'||(p*3+k), 'job'||k, id, result, status, type, environment, created_date, started_date, finished_date, 200, cicd_scope_id
FROM (SELECT p, id, result, status, type, environment, created_date, started_date, finished_date, cicd_scope_id
      FROM cicd_pipelines, LATERAL (SELECT split_part(id,':',4)::int p) q) x, generate_series(0,2) k;
INSERT INTO cicd_pipeline_commits(pipeline_id,commit_sha,branch,repo_id,repo_url)
SELECT 'gitlab:GitlabPipeline:1:'||p, md5('c'||(1+(p*3)%3000000)), 'main', 'gitlab:GitlabProject:1:'||(1+p%7000), 'u' FROM generate_series(1,2000000) p;

-- deployments = pipelines with type DEPLOYMENT (200k)
INSERT INTO cicd_deployments(id,cicd_scope_id,name,result,status,environment,original_environment,created_date,started_date,finished_date,duration_sec)
SELECT id,cicd_scope_id,name,result,status,environment,environment,created_date,started_date,finished_date,duration_sec FROM cicd_pipelines WHERE type='DEPLOYMENT';
INSERT INTO cicd_deployment_commits(id,cicd_scope_id,cicd_deployment_id,name,result,status,environment,created_date,started_date,finished_date,commit_sha,ref_name,repo_id,repo_url,prev_success_deployment_commit_id,duration_sec,subtask_name)
SELECT d.id, d.cicd_scope_id, d.id, d.name, d.result, d.status, d.environment, d.created_date, d.started_date, d.finished_date,
  pc.commit_sha, 'main', d.cicd_scope_id, 'u', NULL, d.duration_sec, 'Convert Pipelines'
FROM cicd_deployments d JOIN cicd_pipeline_commits pc ON pc.pipeline_id = d.id;

INSERT INTO incidents(id,url,incident_key,title,status,original_status,created_date,resolution_date,updated_date,lead_time_minutes,"table",scope_id,priority,severity)
SELECT 'webhook:1:'||n, 'u', 'INC-'||n, 'Incident '||n, 'DONE','DONE', d, d+random()*interval '2 days', d, 100,
  'cicd_scopes', 'gitlab:GitlabProject:1:'||(1+n%7000), 'P1','S1'
FROM (SELECT n, now()-random()*interval '3 years' d FROM generate_series(1,30000) n) x;
INSERT INTO project_incident_deployment_relationships(id,project_name,deployment_id)
SELECT i.id, pm.project_name, (SELECT id FROM cicd_deployments LIMIT 1) FROM incidents i JOIN project_mapping pm ON pm.row_id=i.scope_id AND pm."table"='cicd_scopes';

INSERT INTO project_pr_metrics(id,project_name,first_commit_sha,pr_coding_time,pr_pickup_time,pr_review_time,deployment_commit_id,pr_deploy_time,pr_cycle_time,first_commit_authored_date,pr_created_date,pr_merged_date,pr_deployed_date)
SELECT pr.id, pm.project_name, md5('c'||(split_part(pr.id,':',4)::int*2)), 100, 200, 300, NULL, 400, 1000, pr.created_date - interval '1 day', pr.created_date, pr.merged_date, pr.merged_date + interval '1 day'
FROM pull_requests pr JOIN project_mapping pm ON pm.row_id = pr.base_repo_id AND pm."table"='repos';

INSERT INTO pull_request_issues(pull_request_id,issue_id,pull_request_key,issue_key)
SELECT 'gitlab:GitlabMergeRequest:1:'||p, 'jira:JiraIssue:1:'||(1+p%2000000), p, 'K' FROM generate_series(1,1500000,3) p;

VACUUM ANALYZE;
