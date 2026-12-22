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

package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/config"
	"github.com/apache/devlake/core/migration"
	coremodels "github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/core/runner"
	"github.com/apache/devlake/helpers/e2ehelper"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/apache/devlake/plugins/cursor/models"
	"github.com/apache/devlake/plugins/cursor/models/migrationscripts"
	"github.com/apache/devlake/plugins/cursor/tasks"
	"github.com/stretchr/testify/require"
)

func TestCursorUsageEventConversationIDUpgrade(t *testing.T) {
	const wideningVersion = 20261222120000
	db := e2ehelper.NewIsolatedMigrationDb(t, "cursor_usage_event_upgrade")
	res := runner.CreateBasicRes(config.GetConfig(), logruslog.Global, db)
	scripts := migrationscripts.All()
	var previous []plugin.MigrationScript
	for _, script := range scripts {
		if script.Version() < wideningVersion {
			previous = append(previous, script)
		}
	}

	migrator, err := migration.NewMigrator(res)
	require.NoError(t, err)
	migrator.Register(previous, "cursor")
	require.NoError(t, migrator.Execute())
	require.NoError(t, db.AutoMigrate(&coremodels.SubtaskState{}))

	existing := models.CursorUsageEvent{
		ConnectionId:   1,
		ScopeId:        "team",
		EventId:        "existing",
		EventTime:      time.Unix(1783645200, 0).UTC(),
		ConversationId: "existing-conversation",
	}
	require.NoError(t, db.Create(&existing).Error)
	require.True(t, db.Migrator().HasIndex(&existing, "ConversationId"))
	columns, err2 := db.Migrator().ColumnTypes(&existing)
	require.NoError(t, err2)
	var oldLength int64
	for _, column := range columns {
		if column.Name() == "conversation_id" {
			oldLength, _ = column.Length()
			break
		}
	}
	require.EqualValues(t, 64, oldLength)

	migrator, err = migration.NewMigrator(res)
	require.NoError(t, err)
	migrator.Register(scripts, "cursor")
	require.True(t, migrator.HasPendingScripts())
	require.NoError(t, migrator.Execute())

	var stored models.CursorUsageEvent
	require.NoError(t, db.Where("event_id = ?", existing.EventId).Take(&stored).Error)
	require.Equal(t, existing.ConversationId, stored.ConversationId)
	require.True(t, db.Migrator().HasIndex(&existing, "ConversationId"))

	longID := strings.Repeat("x", 91)
	raw := helper.RawData{
		Params:    `{"ConnectionId":1,"ScopeId":"team","Endpoint":"https://api.cursor.com"}`,
		Data:      []byte(fmt.Sprintf(`{"timestamp":"1783645200000","userEmail":"user@example.com","conversationId":%q}`, longID)),
		CreatedAt: time.Now().UTC().Add(-time.Minute),
	}
	require.NoError(t, db.Table("_raw_cursor_usage_events").Create(&raw).Error)
	taskData := &tasks.CursorTaskData{
		Options: &tasks.CursorOptions{ConnectionId: 1, ScopeId: "team"},
		Connection: &models.CursorConnection{
			CursorConn: models.CursorConn{RestConnection: helper.RestConnection{Endpoint: models.DefaultEndpoint}},
		},
	}
	subtask := contextimpl.NewStandaloneSubTaskContext(
		context.Background(), res, tasks.ExtractUsageEventsMeta.Name, taskData, "cursor", &coremodels.SyncPolicy{},
	)
	require.NoError(t, tasks.ExtractUsageEvents(subtask))

	var extracted models.CursorUsageEvent
	require.NoError(t, db.Where("_raw_data_id = ?", raw.ID).Take(&extracted).Error)
	require.Equal(t, longID, extracted.ConversationId)
}
