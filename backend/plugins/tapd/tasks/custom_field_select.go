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
	"regexp"
	"strings"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
)

var tapdCustomFieldColumnPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func tapdCustomFieldColumns(db dal.Dal, table dal.Tabler) (map[string]string, errors.Error) {
	columns, err := db.GetColumns(table, nil)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(columns))
	for _, column := range columns {
		names[strings.ToLower(column.Name())] = column.Name()
	}
	return names, nil
}

// The ID alias is supplied by the enricher, never by the TAPD API.
func tapdCustomFieldSelect(field, idAlias string, columns map[string]string) (dal.Clause, errors.Error) {
	if !tapdCustomFieldColumnPattern.MatchString(field) {
		return dal.Clause{}, errors.BadInput.New("invalid TAPD custom field column")
	}
	column, ok := columns[strings.ToLower(field)]
	if !ok {
		return dal.Clause{}, errors.BadInput.New("unknown TAPD custom field column")
	}
	return dal.Select("connection_id, workspace_id, id as "+idAlias+", ? as custom_value",
		dal.ClauseColumn{Name: column}), nil
}
