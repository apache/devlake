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
	"strings"
	"testing"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/plugins/tapd/models"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestTapdCustomFieldSelect(t *testing.T) {
	columns := map[string]string{"status": "status", "owner": "owner"}
	for _, idAlias := range []string{"task_id", "bug_id", "story_id"} {
		t.Run(idAlias, func(t *testing.T) {
			selected, err := tapdCustomFieldSelect("status", idAlias, columns)
			require.NoError(t, err)
			require.Equal(t, dal.SelectClause, selected.Type)
			expr := selected.Data.(dal.DalClause)
			require.Equal(t, "connection_id, workspace_id, id as "+idAlias+", ? as custom_value", expr.Expr)
			require.Equal(t, []interface{}{dal.ClauseColumn{Name: "status"}}, expr.Params)
		})
	}

	selected, err := tapdCustomFieldSelect("STATUS", "task_id", columns)
	require.NoError(t, err)
	require.Equal(t, []interface{}{dal.ClauseColumn{Name: "status"}}, selected.Data.(dal.DalClause).Params)

	for _, field := range []string{
		"", "missing", "owner.name", "owner`", "owner as custom_value",
		"owner, (SELECT 1)", "owner' as name", "owner/*comment*/",
	} {
		t.Run(field, func(t *testing.T) {
			_, err := tapdCustomFieldSelect(field, "task_id", columns)
			require.Error(t, err)
		})
	}
}

func TestTapdCustomFieldSelectQuotesIdentifier(t *testing.T) {
	tests := []struct {
		name     string
		dialect  gorm.Dialector
		expected string
	}{
		{
			name: "mysql",
			dialect: mysql.New(mysql.Config{
				DSN:                       "user:password@tcp(localhost:3306)/lake",
				SkipInitializeWithVersion: true,
			}),
			expected: "`owner` as custom_value",
		},
		{
			name:     "postgres",
			dialect:  postgres.Open("host=localhost user=postgres dbname=lake"),
			expected: `"owner" as custom_value`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := gorm.Open(tt.dialect, &gorm.Config{DryRun: true, DisableAutomaticPing: true})
			require.NoError(t, err)

			selected, err := tapdCustomFieldSelect("owner", "task_id", map[string]string{"owner": "owner"})
			require.NoError(t, err)
			expr := selected.Data.(dal.DalClause)
			var values []models.TapdTaskCustomFieldValue
			query := db.Model(&models.TapdTask{}).
				Select(expr.Expr, clause.Column{Name: expr.Params[0].(dal.ClauseColumn).Name}).
				Where("connection_id = ? and workspace_id = ?", 1, 1).
				Find(&values)
			require.NoError(t, query.Error)
			require.Contains(t, query.Statement.SQL.String(), tt.expected)
			require.NotContains(t, query.Statement.SQL.String(), "'owner'")
			require.True(t, strings.HasPrefix(query.Statement.SQL.String(), "SELECT "))
		})
	}
}
