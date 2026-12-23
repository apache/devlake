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

package services

import (
	"testing"

	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/models/common"
	mockdal "github.com/apache/devlake/mocks/core/dal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestFillPipelinesProjectName(t *testing.T) {
	testDB := mockdal.NewDal(t)
	// A single query must serve every pipeline on the page, even when several share a blueprint.
	testDB.On("All", mock.AnythingOfType("*[]models.Blueprint"), mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			dst := args.Get(0).(*[]models.Blueprint)
			*dst = []models.Blueprint{
				{Model: common.Model{ID: 1}, ProjectName: "project-a"},
				{Model: common.Model{ID: 2}, ProjectName: "project-b"},
			}
		}).
		Return(nil).Once()

	pipelines := []*models.Pipeline{
		{Model: common.Model{ID: 10}, BlueprintId: 1},
		{Model: common.Model{ID: 11}, BlueprintId: 2},
		{Model: common.Model{ID: 12}, BlueprintId: 1},
		{Model: common.Model{ID: 13}, BlueprintId: 0},  // created via POST /pipelines
		{Model: common.Model{ID: 14}, BlueprintId: 99}, // blueprint deleted since
	}
	assert.Nil(t, fillPipelinesProjectNameWith(testDB, pipelines))
	assert.Equal(t, "project-a", pipelines[0].ProjectName)
	assert.Equal(t, "project-b", pipelines[1].ProjectName)
	assert.Equal(t, "project-a", pipelines[2].ProjectName)
	assert.Equal(t, "", pipelines[3].ProjectName)
	assert.Equal(t, "", pipelines[4].ProjectName)
}

func TestFillPipelinesProjectNameWithoutBlueprints(t *testing.T) {
	testDB := mockdal.NewDal(t) // fails the test if any query is issued
	pipelines := []*models.Pipeline{{Model: common.Model{ID: 1}}}
	assert.Nil(t, fillPipelinesProjectNameWith(testDB, pipelines))
	assert.Nil(t, fillPipelinesProjectNameWith(testDB, nil))
}
