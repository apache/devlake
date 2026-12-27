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

package runner

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSqlOperation(t *testing.T) {
	for in, want := range map[string]string{
		"SELECT * FROM t":                  "select",
		"  insert INTO t VALUES (1)":       "insert",
		"UPDATE t SET a = 1":               "update",
		"DELETE FROM t":                    "delete",
		"WITH x AS (SELECT 1) SELECT 1":    "with",
		"select(1)":                        "select",
		"VACUUM t":                         "other",
		"":                                 "other",
		"\nCREATE TABLE t (id int)":        "create",
		"SELECT 'user-controlled' FROM t2": "select",
	} {
		assert.Equal(t, want, sqlOperation(in), in)
	}
	assert.Equal(t, "postgresql", dbSystemName("postgres"))
	assert.Equal(t, "mysql", dbSystemName("mysql"))
}
