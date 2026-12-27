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


package tasks

import (
	"testing"
	"time"

	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/stretchr/testify/assert"
)

func TestProductionDeploymentIndexFindIncidentDeployment(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC) }
	ptr := func(t time.Time) *time.Time { return &t }
	idx := &productionDeploymentIndex{all: []*productionDeployment{
		{Id: "d3", FinishedDate: at(3), ScopeId: "a"},
		{Id: "d1", FinishedDate: at(1), ScopeId: "a"},
		{Id: "d5", FinishedDate: at(5), ScopeId: "b"},
	}}
	sortByFinishedDate(idx.all)
	// scope names are pre-loaded here, so scopeDeployments never touches the database
	idx.byScope = map[string][]*productionDeployment{
		"a": {idx.all[0], idx.all[1]}, "owner/repo-a": {idx.all[0], idx.all[1]},
		"b": {idx.all[2]}, "owner/repo-b": {idx.all[2]},
	}

	cases := []struct {
		name      string
		created   *time.Time
		component string
		want      string
	}{
		{"no created date", nil, "", ""},
		{"before every deployment", ptr(at(1)), "", ""},
		{"strictly before: equal finish time is not a match", ptr(at(3)), "", "d1"},
		{"latest project-wide", ptr(at(6)), "", "d5"},
		{"component restricts to its scope", ptr(at(6)), " Owner/Repo-A ", "d3"},
		{"component matched by scope id", ptr(at(6)), "A", "d3"},
		{"scope without earlier deployment falls back to project-wide", ptr(at(2)), "owner/repo-b", "d1"},
		{"unknown component falls back to project-wide", ptr(at(4)), "nope", "d3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := idx.findIncidentDeployment(&ticket.Incident{CreatedDate: c.created, Component: c.component})
			assert.Nil(t, err)
			if c.want == "" {
				assert.Nil(t, got)
				return
			}
			if assert.NotNil(t, got) {
				assert.Equal(t, c.want, got.Id)
			}
		})
	}
}
