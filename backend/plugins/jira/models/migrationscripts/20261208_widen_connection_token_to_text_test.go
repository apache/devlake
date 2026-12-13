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

package migrationscripts

import (
	"testing"

	"github.com/apache/devlake/core/context"
	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
)

type jiraColumnTypeCall struct {
	tableName  string
	columnName string
	columnType string
}

type jiraColumnTypeRecordingDal struct {
	dal.Dal
	calls []jiraColumnTypeCall
}

func (d *jiraColumnTypeRecordingDal) ModifyColumnType(tableName, columnName, columnType string) errors.Error {
	d.calls = append(d.calls, jiraColumnTypeCall{tableName, columnName, columnType})
	return nil
}

type jiraColumnTypeBasicRes struct {
	context.BasicRes
	database dal.Dal
}

func (r *jiraColumnTypeBasicRes) GetDal() dal.Dal {
	return r.database
}

func TestWidenConnectionTokenToText(t *testing.T) {
	database := new(jiraColumnTypeRecordingDal)
	script := new(widenConnectionTokenToText)

	if err := script.Up(&jiraColumnTypeBasicRes{database: database}); err != nil {
		t.Fatalf("migration failed: %v", err)
	}

	want := []jiraColumnTypeCall{{"_tool_jira_connections", "token", "text"}}
	if len(database.calls) != len(want) || database.calls[0] != want[0] {
		t.Fatalf("ModifyColumnType calls = %#v, want %#v", database.calls, want)
	}
	if script.Version() != 20261208120000 {
		t.Fatalf("Version() = %d, want 20261208120000", script.Version())
	}
	if script.Name() != "widen _tool_jira_connections.token to text" {
		t.Fatalf("Name() = %q, want %q", script.Name(), "widen _tool_jira_connections.token to text")
	}

	for _, registeredScript := range All() {
		if registeredScript.Version() == script.Version() {
			return
		}
	}
	t.Fatalf("migration version %d is not registered", script.Version())
}
