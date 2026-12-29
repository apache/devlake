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

import "testing"

func TestWidenCursorUsageEventConversationId(t *testing.T) {
	database := new(cursorConversationIdRecordingDal)
	script := new(widenCursorUsageEventConversationId)

	if err := script.Up(&cursorConversationIdBasicRes{database: database}); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	want := cursorConversationIdColumnCall{"_tool_cursor_usage_events", "conversation_id", "varchar(255)"}
	if len(database.calls) != 1 || database.calls[0] != want {
		t.Fatalf("ModifyColumnType calls = %#v, want [%#v]", database.calls, want)
	}

	for _, registeredScript := range All() {
		if registeredScript.Version() == script.Version() {
			return
		}
	}
	t.Fatalf("migration version %d is not registered", script.Version())
}
