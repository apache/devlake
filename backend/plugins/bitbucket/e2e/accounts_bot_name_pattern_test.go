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

	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/helpers/e2ehelper"
	"github.com/apache/devlake/plugins/bitbucket/impl"
	"github.com/apache/devlake/plugins/bitbucket/models"
	"github.com/apache/devlake/plugins/bitbucket/tasks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAccountsBotNamePattern(t *testing.T) {
	const reviewBot, person, otherBot = "bitbucket:BitbucketAccount:1:bot", "bitbucket:BitbucketAccount:1:person", "bitbucket:BitbucketAccount:1:other"
	var plugin impl.Bitbucket
	dataflowTester := e2ehelper.NewDataFlowTester(t, "bitbucket", plugin)
	db := dataflowTester.Dal
	dataflowTester.FlushTabler(&models.BitbucketAccount{})
	for _, account := range []models.BitbucketAccount{
		{ConnectionId: 1, AccountId: "bot", DisplayName: "Review Bot"},
		{ConnectionId: 1, AccountId: "person", DisplayName: "Abbott Reviewer"},
		{ConnectionId: 1, AccountId: "other", UserName: "release-bot"},
		{ConnectionId: 2, AccountId: "elsewhere", DisplayName: "Review Bot"},
	} {
		require.Nil(t, db.Create(&account))
	}

	type scopeConfig struct {
		connectionId uint64
		pattern      string
	}
	convert := func(t *testing.T, scopeConfigs ...scopeConfig) (map[string]bool, error) {
		dataflowTester.FlushTabler(&models.BitbucketScopeConfig{})
		dataflowTester.FlushTabler(&crossdomain.Account{})
		for i, c := range scopeConfigs {
			config := &models.BitbucketScopeConfig{BotNamePattern: c.pattern}
			config.ID, config.ConnectionId, config.Name = uint64(i+1), c.connectionId, string(rune('a'+i))
			require.Nil(t, db.Create(config))
		}
		taskData := &tasks.BitbucketTaskData{Options: &tasks.BitbucketOptions{ConnectionId: 1, FullName: "likyh/likyhphp"}}
		if err := tasks.ConvertAccountsMeta.EntryPoint(dataflowTester.SubtaskContext(taskData)); err != nil {
			return nil, err
		}
		var accounts []crossdomain.Account
		require.Nil(t, db.All(&accounts))
		bots := map[string]bool{}
		for _, a := range accounts {
			bots[a.Id] = a.IsBot
		}
		return bots, nil
	}

	for _, c := range []struct {
		name         string
		scopeConfigs []scopeConfig
		want         map[string]bool
	}{
		{"no scope config", nil, map[string]bool{reviewBot: false, person: false, otherBot: false}},
		{"empty pattern", []scopeConfig{{1, ""}}, map[string]bool{reviewBot: false, person: false, otherBot: false}},
		{"display name", []scopeConfig{{1, `(?i)^review bot$`}}, map[string]bool{reviewBot: true, person: false, otherBot: false}},
		{"user name", []scopeConfig{{1, `-bot$`}}, map[string]bool{reviewBot: false, person: false, otherBot: true}},
		{"any scope config of the connection", []scopeConfig{{1, `^Review Bot$`}, {1, ""}, {1, `-bot$`}}, map[string]bool{reviewBot: true, person: false, otherBot: true}},
		{"not a scope config of another connection", []scopeConfig{{2, `(?i)bot`}}, map[string]bool{reviewBot: false, person: false, otherBot: false}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := convert(t, c.scopeConfigs...)
			require.Nil(t, err)
			assert.Equal(t, c.want, got, "accounts of connection 1 only, with their is_bot")
		})
	}

	t.Run("invalid pattern", func(t *testing.T) {
		_, err := convert(t, scopeConfig{1, `(`})
		assert.ErrorContains(t, err, "botNamePattern")
	})
}
