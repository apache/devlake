/*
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
*/

package benchmark

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// fakeJira is a deterministic, in-memory Jira Server (REST API v2) that serves exactly the endpoints the jira plugin
// calls for one board. Issues carry embedded comments, worklogs and changelogs below the thresholds at which the
// plugin fetches them separately, so a pipeline makes one search request per 100 issues plus one remote link
// request per issue.
type fakeJira struct {
	boardId  uint64
	filterId string

	mu      sync.RWMutex
	issues  []*fakeIssue // ordered by created
	sprints []fakeSprint

	requests  atomic.Int64
	unhandled sync.Map // path -> count, for diagnosing plugin changes
}

type fakeIssue struct {
	id       uint64
	key      string
	created  time.Time
	updated  time.Time
	revision int // bumped by touch(), changes status, adds a worklog/comment/changelog entry
}

type fakeSprint struct {
	id       uint64
	start    time.Time
	end      time.Time
	complete time.Time
}

const (
	fakeProjectKey   = "BEN"
	fakeProjectId    = 10000
	fakeUserCount    = 50
	fakeIssuesPerDay = 20
	fakeSprintDays   = 14
	jiraTimeLayout   = "2006-01-02T15:04:05.000-0700"
	jqlTimeLayout    = "2006/01/02 15:04"
	searchPageMaxLen = 100
)

func newFakeJira(boardId uint64, issueCount int) *fakeJira {
	f := &fakeJira{boardId: boardId, filterId: "4242"}
	// history ends a day ago, so that run 1 does not count as "updated since run 1"
	end := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Minute)
	days := (issueCount + fakeIssuesPerDay - 1) / fakeIssuesPerDay
	begin := end.Add(-time.Duration(days) * 24 * time.Hour)
	for i := 0; i < issueCount; i++ {
		created := begin.Add(time.Duration(i) * 24 * time.Hour / fakeIssuesPerDay)
		f.issues = append(f.issues, &fakeIssue{
			id:      uint64(100000 + i),
			key:     fmt.Sprintf("%s-%d", fakeProjectKey, i+1),
			created: created,
			updated: created.Add(3 * time.Hour),
		})
	}
	for s := 0; begin.Add(time.Duration(s*fakeSprintDays) * 24 * time.Hour).Before(end); s++ {
		start := begin.Add(time.Duration(s*fakeSprintDays) * 24 * time.Hour)
		f.sprints = append(f.sprints, fakeSprint{
			id:       uint64(500 + s),
			start:    start,
			end:      start.Add(fakeSprintDays * 24 * time.Hour),
			complete: start.Add(fakeSprintDays * 24 * time.Hour),
		})
	}
	return f
}

// touch simulates activity between two pipeline runs: n existing issues (spread over the history) change and
// added new issues are created.
func (f *fakeJira) touch(n, added int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now().UTC().Truncate(time.Second)
	if n > 0 {
		step := len(f.issues) / n
		if step == 0 {
			step = 1
		}
		for i := 0; i < len(f.issues) && n > 0; i += step {
			f.issues[i].updated = now
			f.issues[i].revision++
			n--
		}
	}
	next := len(f.issues)
	for i := 0; i < added; i++ {
		f.issues = append(f.issues, &fakeIssue{
			id:      uint64(100000 + next + i),
			key:     fmt.Sprintf("%s-%d", fakeProjectKey, next+i+1),
			created: now,
			updated: now,
		})
	}
}

func (f *fakeJira) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	path := strings.TrimPrefix(r.URL.Path, "/rest/")
	var body any
	switch {
	case path == "api/2/serverInfo":
		body = map[string]any{"baseUrl": "http://" + r.Host, "version": "9.12.0", "versionNumbers": []int{9, 12, 0},
			"deploymentType": "Server", "buildNumber": 912000, "serverTitle": "fake"}
	case path == "api/2/user" && r.URL.Query().Get("username") != "":
		body = f.user(0, true)
	case path == "api/2/user":
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Query().Get("key"), "user"))
		body = f.user(n, true)
	case path == "agile/1.0/board":
		body = map[string]any{"maxResults": 50, "startAt": 0, "total": 1, "isLast": true, "values": []any{f.board(r)}}
	case path == fmt.Sprintf("agile/1.0/board/%d", f.boardId):
		body = f.board(r)
	case path == fmt.Sprintf("agile/1.0/board/%d/configuration", f.boardId):
		body = map[string]any{"id": f.boardId, "name": "Benchmark board", "type": "scrum",
			"filter": map[string]any{"id": f.filterId}, "subQuery": map[string]any{"query": ""}}
	case path == "api/2/filter/"+f.filterId:
		body = map[string]any{"id": f.filterId, "name": "Benchmark filter", "jql": "project = " + fakeProjectKey + " ORDER BY Rank ASC"}
	case path == "api/2/field":
		body = []any{
			map[string]any{"id": "summary", "key": "summary", "name": "Summary", "custom": false, "schema": map[string]any{"type": "string", "system": "summary"}},
			map[string]any{"id": "customfield_10020", "key": "customfield_10020", "name": "Sprint", "custom": true,
				"schema": map[string]any{"type": "array", "items": "string", "custom": "com.pyxis.greenhopper.jira:gh-sprint", "customId": 10020}},
		}
	case path == "api/2/status":
		body = []any{f.status(1), f.status(2), f.status(3)}
	case path == "api/2/project":
		body = []any{f.project(r)}
	case path == "api/2/issuetype":
		body = []any{f.issueType("Story", 1), f.issueType("Bug", 2)}
	case path == "api/2/search":
		body = f.search(r)
	case path == fmt.Sprintf("agile/1.0/board/%d/sprint", f.boardId):
		body = f.sprintPage(r)
	case path == "greenhopper/1.0/rapid/charts/sprintreport":
		body = map[string]any{"contents": map[string]any{"completedIssues": []any{}, "issuesNotCompletedInCurrentSprint": []any{},
			"puntedIssues": []any{}, "issuesCompletedInAnotherSprint": []any{}}}
	case strings.HasPrefix(path, "api/2/issue/") && strings.HasSuffix(path, "/remotelink"):
		id, _ := strconv.ParseUint(strings.Split(path, "/")[3], 10, 64)
		body = []any{map[string]any{"id": id, "self": fmt.Sprintf("http://%s/rest/api/2/issue/%d/remotelink/%d", r.Host, id, id),
			"globalId": fmt.Sprintf("system=http://scm/commit/%d", id), "relationship": "mentioned in",
			"object": map[string]any{"url": fmt.Sprintf("http://scm.example/group/repo/-/commit/%040d", id), "title": "commit"}}}
	default:
		v, _ := f.unhandled.LoadOrStore(r.Method+" "+path, new(atomic.Int64))
		v.(*atomic.Int64).Add(1)
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func (f *fakeJira) unhandledRequests() []string {
	var out []string
	f.unhandled.Range(func(k, v any) bool {
		out = append(out, fmt.Sprintf("%s (%d)", k, v.(*atomic.Int64).Load()))
		return true
	})
	sort.Strings(out)
	return out
}

var updatedSinceJql = regexp.MustCompile(`updated >= '([0-9/: ]+)'`)

// search implements api/2/search for the board filter, optionally restricted with "updated >= 'yyyy/MM/dd HH:mm'".
// Epic lookups ("issue in (...)") find nothing: the fake board has no epics.
func (f *fakeJira) search(r *http.Request) any {
	q := r.URL.Query()
	jql := q.Get("jql")
	startAt, _ := strconv.Atoi(q.Get("startAt"))
	maxResults, _ := strconv.Atoi(q.Get("maxResults"))
	if maxResults <= 0 || maxResults > searchPageMaxLen {
		maxResults = searchPageMaxLen
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	var matching []*fakeIssue
	if !strings.HasPrefix(jql, "issue in") {
		var since time.Time
		if m := updatedSinceJql.FindStringSubmatch(jql); m != nil {
			since, _ = time.ParseInLocation(jqlTimeLayout, m[1], time.UTC)
		}
		for _, issue := range f.issues {
			if !issue.updated.Before(since) {
				matching = append(matching, issue)
			}
		}
	}
	page := []any{}
	for i := startAt; i < len(matching) && i < startAt+maxResults; i++ {
		page = append(page, f.issueJson(r, matching[i]))
	}
	return map[string]any{"expand": "names,schema", "startAt": startAt, "maxResults": maxResults, "total": len(matching), "issues": page}
}

func (f *fakeJira) issueJson(r *http.Request, issue *fakeIssue) map[string]any {
	n := int(issue.id - 100000)
	base := "http://" + r.Host + "/rest/api/2/"
	statusId := 1 + (n+issue.revision)%3
	issueType := f.issueType("Story", 1)
	if n%4 == 0 {
		issueType = f.issueType("Bug", 2)
	}
	assignee := f.user(n%fakeUserCount, false)
	reporter := f.user((n+7)%fakeUserCount, false)

	entries := 2 + issue.revision
	var worklogs, comments, histories []any
	for e := 0; e < entries; e++ {
		at := issue.created.Add(time.Duration(e+1) * time.Hour)
		if e >= 2 {
			at = issue.updated
		}
		id := fmt.Sprintf("%d%02d", issue.id, e)
		worklogs = append(worklogs, map[string]any{"self": base + "issue/" + strconv.FormatUint(issue.id, 10) + "/worklog/" + id,
			"author": f.user((n+e)%fakeUserCount, false), "updateAuthor": f.user((n+e)%fakeUserCount, false), "comment": "work",
			"created": at.Format(jiraTimeLayout), "updated": at.Format(jiraTimeLayout), "started": at.Format(jiraTimeLayout),
			"timeSpent": "1h", "timeSpentSeconds": 3600, "id": id, "issueId": strconv.FormatUint(issue.id, 10)})
		comments = append(comments, map[string]any{"self": base + "issue/" + strconv.FormatUint(issue.id, 10) + "/comment/" + id,
			"id": id, "author": f.user((n+e+1)%fakeUserCount, false), "body": "comment " + id,
			"updateAuthor": f.user((n+e+1)%fakeUserCount, false), "created": at.Format(jiraTimeLayout), "updated": at.Format(jiraTimeLayout)})
		histories = append(histories, map[string]any{"id": id, "author": f.user((n+e)%fakeUserCount, false), "created": at.Format(jiraTimeLayout),
			"items": []any{map[string]any{"field": "status", "fieldtype": "jira", "fieldId": "status",
				"from": strconv.Itoa(1 + (e % 3)), "fromString": statusName(1 + (e % 3)),
				"to": strconv.Itoa(1 + ((e + 1) % 3)), "toString": statusName(1 + ((e + 1) % 3))}}})
	}
	var links []any
	if n > 0 {
		links = append(links, map[string]any{"id": strconv.Itoa(n), "type": map[string]any{"id": "10000", "name": "Blocks", "inward": "is blocked by", "outward": "blocks"},
			"outwardIssue": map[string]any{"id": strconv.FormatUint(issue.id-1, 10), "key": fmt.Sprintf("%s-%d", fakeProjectKey, n)}})
	}
	var sprintField []any
	if s := f.sprintAt(issue.created); s != nil {
		sprintField = append(sprintField, fmt.Sprintf("com.atlassian.greenhopper.service.sprint.Sprint@1[id=%d,rapidViewId=%d,state=CLOSED,name=Sprint %d,startDate=%s,endDate=%s,completeDate=%s,sequence=%d]",
			s.id, f.boardId, s.id, s.start.Format(time.RFC3339), s.end.Format(time.RFC3339), s.complete.Format(time.RFC3339), s.id))
	}
	var resolutionDate any
	if statusId == 3 {
		resolutionDate = issue.updated.Format(jiraTimeLayout)
	}
	return map[string]any{
		"expand": "operations,changelog",
		"id":     strconv.FormatUint(issue.id, 10),
		"self":   base + "issue/" + strconv.FormatUint(issue.id, 10),
		"key":    issue.key,
		"fields": map[string]any{
			"summary":           "Synthetic issue " + issue.key,
			"issuetype":         issueType,
			"project":           f.project(r),
			"status":            f.status(statusId),
			"priority":          map[string]any{"id": "3", "name": "Medium"},
			"labels":            []string{"benchmark", fmt.Sprintf("team-%d", n%5)},
			"issuelinks":        links,
			"assignee":          assignee,
			"reporter":          reporter,
			"creator":           reporter,
			"created":           issue.created.Format(jiraTimeLayout),
			"updated":           issue.updated.Format(jiraTimeLayout),
			"resolutiondate":    resolutionDate,
			"description":       "Synthetic issue generated by the pipeline benchmark",
			"customfield_10020": sprintField,
			"subtasks":          []any{},
			"components":        []any{},
			"fixVersions":       []any{},
			"worklog":           map[string]any{"startAt": 0, "maxResults": 20, "total": len(worklogs), "worklogs": worklogs},
			"comment":           map[string]any{"startAt": 0, "maxResults": 100, "total": len(comments), "comments": comments},
		},
		"changelog": map[string]any{"startAt": 0, "maxResults": len(histories), "total": len(histories), "histories": histories},
	}
}

func (f *fakeJira) sprintAt(t time.Time) *fakeSprint {
	for i := range f.sprints {
		if !t.Before(f.sprints[i].start) && t.Before(f.sprints[i].end) {
			return &f.sprints[i]
		}
	}
	return nil
}

func (f *fakeJira) sprintPage(r *http.Request) any {
	startAt, _ := strconv.Atoi(r.URL.Query().Get("startAt"))
	maxResults, _ := strconv.Atoi(r.URL.Query().Get("maxResults"))
	if maxResults <= 0 || maxResults > 50 {
		maxResults = 50
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	values := []any{}
	for i := startAt; i < len(f.sprints) && i < startAt+maxResults; i++ {
		s := f.sprints[i]
		values = append(values, map[string]any{"id": s.id, "self": fmt.Sprintf("http://%s/rest/agile/1.0/sprint/%d", r.Host, s.id),
			"state": "closed", "name": fmt.Sprintf("Sprint %d", s.id), "startDate": s.start.Format(time.RFC3339),
			"endDate": s.end.Format(time.RFC3339), "completeDate": s.complete.Format(time.RFC3339), "originBoardId": f.boardId})
	}
	return map[string]any{"maxResults": maxResults, "startAt": startAt, "total": len(f.sprints),
		"isLast": startAt+maxResults >= len(f.sprints), "values": values}
}

func (f *fakeJira) board(r *http.Request) map[string]any {
	return map[string]any{"id": f.boardId, "self": fmt.Sprintf("http://%s/rest/agile/1.0/board/%d", r.Host, f.boardId),
		"name": "Benchmark board", "type": "scrum",
		"location": map[string]any{"projectId": fakeProjectId, "projectKey": fakeProjectKey, "name": "Benchmark"}}
}

func (f *fakeJira) project(r *http.Request) map[string]any {
	return map[string]any{"self": fmt.Sprintf("http://%s/rest/api/2/project/%d", r.Host, fakeProjectId),
		"id": strconv.Itoa(fakeProjectId), "key": fakeProjectKey, "name": "Benchmark", "projectTypeKey": "software"}
}

func (f *fakeJira) user(n int, withTimeZone bool) map[string]any {
	u := map[string]any{"self": fmt.Sprintf("http://jira/rest/api/2/user?key=user%d", n), "key": fmt.Sprintf("user%d", n),
		"name": fmt.Sprintf("user%d", n), "emailAddress": fmt.Sprintf("user%d@example.com", n),
		"displayName": fmt.Sprintf("User %d", n), "active": true}
	if withTimeZone {
		u["timeZone"] = "UTC"
	}
	return u
}

func (f *fakeJira) status(id int) map[string]any {
	categories := map[int][3]any{1: {2, "new", "To Do"}, 2: {4, "indeterminate", "In Progress"}, 3: {3, "done", "Done"}}
	c := categories[id]
	return map[string]any{"self": fmt.Sprintf("http://jira/rest/api/2/status/%d", id), "id": strconv.Itoa(id), "name": statusName(id),
		"statusCategory": map[string]any{"id": c[0], "key": c[1], "name": c[2]}}
}

func statusName(id int) string {
	return map[int]string{1: "To Do", 2: "In Progress", 3: "Done"}[id]
}

func (f *fakeJira) issueType(name string, id int) map[string]any {
	return map[string]any{"self": fmt.Sprintf("http://jira/rest/api/2/issuetype/%d", id), "id": strconv.Itoa(id), "name": name,
		"subtask": false, "hierarchyLevel": 0}
}
