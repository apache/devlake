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

	"github.com/stretchr/testify/assert"
)

func TestDiffstatFilePath(t *testing.T) {
	long := strings.Repeat("é", maxPrFilePathLength+20)
	cases := []struct {
		name  string
		entry ApiPrDiffstatEntry
		want  string
	}{
		{"modified", ApiPrDiffstatEntry{Old: &ApiPrDiffstatPath{"a.go"}, New: &ApiPrDiffstatPath{"a.go"}}, "a.go"},
		{"renamed uses the new path", ApiPrDiffstatEntry{Old: &ApiPrDiffstatPath{"old.go"}, New: &ApiPrDiffstatPath{"new.go"}}, "new.go"},
		{"added", ApiPrDiffstatEntry{New: &ApiPrDiffstatPath{"added.go"}}, "added.go"},
		{"removed falls back to the old path", ApiPrDiffstatEntry{Old: &ApiPrDiffstatPath{"gone.go"}}, "gone.go"},
		{"no path", ApiPrDiffstatEntry{}, ""},
		{"too long is cut by characters", ApiPrDiffstatEntry{New: &ApiPrDiffstatPath{long}}, strings.Repeat("é", maxPrFilePathLength)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, diffstatFilePath(&c.entry))
		})
	}
}
