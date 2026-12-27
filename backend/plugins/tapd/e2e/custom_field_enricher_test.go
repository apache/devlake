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
	"testing"

	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/tapd/impl"
	"github.com/apache/devlake/plugins/tapd/models"
	"github.com/apache/devlake/plugins/tapd/tasks"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/schema"
)

func TestTapdCustomFieldEnrichers(t *testing.T) {
	tester := e2ehelper.NewDataFlowTester(t, "tapd", impl.Tapd{})
	taskData := &tasks.TapdTaskData{
		Options: &tasks.TapdOptions{ConnectionId: 1, WorkspaceId: 991},
	}
	tests := []struct {
		name      string
		source    schema.Tabler
		metadata  schema.Tabler
		values    schema.Tabler
		enricher  plugin.SubTaskMeta
		sourceRow func() interface{}
		fieldRow  func(id uint64, field, name string) interface{}
	}{
		{
			name:     "task",
			source:   &models.TapdTask{},
			metadata: &models.TapdTaskCustomFields{},
			values:   &models.TapdTaskCustomFieldValue{},
			enricher: tasks.EnrichTaskCustomFieldMeta,
			sourceRow: func() interface{} {
				return &models.TapdTask{
					ConnectionId: 1, WorkspaceId: 991, Id: 100,
					Status: "open", CustomFieldOne: "alpha",
				}
			},
			fieldRow: func(id uint64, field, name string) interface{} {
				return &models.TapdTaskCustomFields{
					ConnectionId: 1, WorkspaceId: 991, Id: id,
					CustomField: field, Name: name,
				}
			},
		},
		{
			name:     "bug",
			source:   &models.TapdBug{},
			metadata: &models.TapdBugCustomFields{},
			values:   &models.TapdBugCustomFieldValue{},
			enricher: tasks.EnrichBugCustomFieldMeta,
			sourceRow: func() interface{} {
				return &models.TapdBug{
					ConnectionId: 1, WorkspaceId: 991, Id: 100,
					Status: "open", CustomFieldOne: "alpha",
				}
			},
			fieldRow: func(id uint64, field, name string) interface{} {
				return &models.TapdBugCustomFields{
					ConnectionId: 1, WorkspaceId: 991, Id: id,
					CustomField: field, Name: name,
				}
			},
		},
		{
			name:     "story",
			source:   &models.TapdStory{},
			metadata: &models.TapdStoryCustomFields{},
			values:   &models.TapdStoryCustomFieldValue{},
			enricher: tasks.EnrichStoryCustomFieldMeta,
			sourceRow: func() interface{} {
				return &models.TapdStory{
					ConnectionId: 1, WorkspaceId: 991, Id: 100,
					Status: "open", CustomFieldOne: "alpha",
				}
			},
			fieldRow: func(id uint64, field, name string) interface{} {
				return &models.TapdStoryCustomFields{
					ConnectionId: 1, WorkspaceId: 991, Id: id,
					CustomField: field, Name: name,
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tester.FlushTabler(tt.source)
			tester.FlushTabler(tt.metadata)
			tester.FlushTabler(tt.values)
			require.NoError(t, tester.Db.Create(tt.sourceRow()).Error)
			require.NoError(t, tester.Db.Create(tt.fieldRow(1, "status", "Status")).Error)
			require.NoError(t, tester.Db.Create(tt.fieldRow(2, "custom_field_one", "Owner's label")).Error)

			tester.Subtask(tt.enricher, taskData)

			var rows []struct {
				CustomField string
				Name        string
				CustomValue string
			}
			err := tester.Db.Table(tt.values.TableName()).
				Where("connection_id = ? and workspace_id = ?", 1, 991).
				Order("custom_field").
				Find(&rows).Error
			require.NoError(t, err)
			require.Equal(t, []struct {
				CustomField string
				Name        string
				CustomValue string
			}{
				{CustomField: "custom_field_one", Name: "Owner's label", CustomValue: "alpha"},
				{CustomField: "status", Name: "Status", CustomValue: "open"},
			}, rows)

			t.Run("invalid field", func(t *testing.T) {
				tester.FlushTabler(tt.metadata)
				tester.FlushTabler(tt.values)
				require.NoError(t, tester.Db.Create(tt.fieldRow(4, "status", "Status")).Error)
				require.NoError(t, tester.Db.Create(tt.fieldRow(3, "status, custom_field_one", "Invalid")).Error)
				require.NoError(t, tester.Db.Create(tt.fieldRow(5, "custom_plan_field_1", "Unknown")).Error)
				tester.Subtask(tt.enricher, taskData)

				var rows []struct {
					CustomField string
					CustomValue string
				}
				require.NoError(t, tester.Db.Table(tt.values.TableName()).Find(&rows).Error)
				require.Equal(t, []struct {
					CustomField string
					CustomValue string
				}{{CustomField: "status", CustomValue: "open"}}, rows)
			})

			t.Run("case-insensitive field", func(t *testing.T) {
				tester.FlushTabler(tt.metadata)
				tester.FlushTabler(tt.values)
				require.NoError(t, tester.Db.Create(tt.fieldRow(6, "STATUS", "Uppercase status")).Error)
				tester.Subtask(tt.enricher, taskData)

				var rows []struct {
					CustomField string
					Name        string
					CustomValue string
				}
				require.NoError(t, tester.Db.Table(tt.values.TableName()).Find(&rows).Error)
				require.Equal(t, []struct {
					CustomField string
					Name        string
					CustomValue string
				}{{CustomField: "STATUS", Name: "Uppercase status", CustomValue: "open"}}, rows)
			})
		})
	}
}
