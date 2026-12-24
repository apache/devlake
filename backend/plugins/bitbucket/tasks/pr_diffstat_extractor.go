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
	"encoding/json"
	"net/url"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
	"github.com/apache/devlake/plugins/bitbucket/models"
)

var ExtractApiPrDiffstatsMeta = plugin.SubTaskMeta{
	Name:             "Extract PR Diffstats",
	EntryPoint:       ExtractApiPullRequestDiffstats,
	EnabledByDefault: true,
	Description:      "Extract raw PR diffstats into tool layer table _tool_bitbucket_pull_request_files",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
}

const maxPrFilePathLength = 500

type ApiPrDiffstatPath struct {
	Path string `json:"path"`
}

type ApiPrDiffstatEntry struct {
	LinesAdded   int                `json:"lines_added"`
	LinesRemoved int                `json:"lines_removed"`
	Status       string             `json:"status"`
	Old          *ApiPrDiffstatPath `json:"old"`
	New          *ApiPrDiffstatPath `json:"new"`
}

func ExtractApiPullRequestDiffstats(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*BitbucketTaskData)
	db := taskCtx.GetDal()
	connectionId := data.Options.ConnectionId
	repoId := data.Options.FullName
	replacedPrs := map[int]bool{}
	var newestCollection map[int]time.Time

	extractor, err := api.NewStatefulApiExtractor(&api.StatefulApiExtractorArgs[ApiPrDiffstatEntry]{
		SubtaskCommonArgs: &api.SubtaskCommonArgs{
			SubTaskContext: taskCtx,
			Table:          RAW_PULL_REQUEST_DIFFSTATS_TABLE,
			Params: BitbucketApiParams{
				ConnectionId: connectionId,
				FullName:     repoId,
			},
		},
		Extract: func(entry *ApiPrDiffstatEntry, row *api.RawData) ([]any, errors.Error) {
			pull := &BitbucketInput{}
			if err := errors.Convert(json.Unmarshal(row.Input, pull)); err != nil {
				return nil, err
			}
			// The raw table keeps earlier collections of a PR: only its newest one counts, and it replaces every file row.
			if row.CreatedAt.Before(newestCollection[pull.BitbucketId]) {
				return nil, nil
			}
			if !replacedPrs[pull.BitbucketId] {
				err := db.Delete(
					&models.BitbucketPrFile{},
					dal.Where("connection_id = ? AND repo_id = ? AND pull_request_id = ?", connectionId, repoId, pull.BitbucketId),
				)
				if err != nil {
					return nil, err
				}
				replacedPrs[pull.BitbucketId] = true
			}
			filePath := diffstatFilePath(entry)
			if filePath == "" {
				return nil, nil
			}
			return []any{&models.BitbucketPrFile{
				ConnectionId:  connectionId,
				RepoId:        repoId,
				PullRequestId: pull.BitbucketId,
				FilePath:      filePath,
				LinesAdded:    entry.LinesAdded,
				LinesRemoved:  entry.LinesRemoved,
				Status:        entry.Status,
			}}, nil
		},
	})
	if err != nil {
		return err
	}
	newestCollection, err = newestDiffstatCollections(db, extractor)
	if err != nil {
		return err
	}

	return extractor.Execute()
}

// newestDiffstatCollections returns, per PR, when the newest collection in the extractor's window saved its first page
// (a request without a page parameter). Every row of one response gets the same created_at (gorm stamps one time per
// insert), and later pages are saved after it, so rows before that time belong to older collections.
func newestDiffstatCollections(db dal.Dal, extractor *api.StatefulApiExtractor[ApiPrDiffstatEntry]) (map[int]time.Time, errors.Error) {
	if !db.HasTable(extractor.GetRawDataTable()) {
		return nil, nil
	}
	clauses := []dal.Clause{
		dal.Select("url, input, created_at"),
		dal.From(extractor.GetRawDataTable()),
		dal.Where("params = ?", extractor.GetRawDataParams()),
		dal.Where("created_at < ?", extractor.GetUntil()),
	}
	if since := extractor.GetSince(); extractor.IsIncremental() && since != nil {
		clauses = append(clauses, dal.Where("created_at >= ?", since))
	}
	var rows []*api.RawData
	if err := db.All(&rows, clauses...); err != nil {
		return nil, err
	}
	firstPages := map[int]time.Time{}
	for _, row := range rows {
		u, err := url.Parse(row.Url)
		if err != nil || u.Query().Get("page") != "" {
			continue
		}
		pull := &BitbucketInput{}
		if err := json.Unmarshal(row.Input, pull); err != nil {
			return nil, errors.Convert(err)
		}
		if row.CreatedAt.After(firstPages[pull.BitbucketId]) {
			firstPages[pull.BitbucketId] = row.CreatedAt
		}
	}
	return firstPages, nil
}

func diffstatFilePath(entry *ApiPrDiffstatEntry) string {
	path := ""
	if entry.New != nil && entry.New.Path != "" {
		path = entry.New.Path
	} else if entry.Old != nil {
		path = entry.Old.Path
	}
	if runes := []rune(path); len(runes) > maxPrFilePathLength {
		path = string(runes[:maxPrFilePathLength])
	}
	return path
}
