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
	// EndOfDiffstat marks diffstatEnd, the row saved after the last file
	EndOfDiffstat bool `json:"end_of_diffstat"`
}

func ExtractApiPullRequestDiffstats(taskCtx plugin.SubTaskContext) errors.Error {
	data := taskCtx.GetData().(*BitbucketTaskData)
	db := taskCtx.GetDal()
	connectionId := data.Options.ConnectionId
	repoId := data.Options.FullName
	replacedPrs := map[int]bool{}
	var newestCollection map[int]diffstatCollection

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
			// The raw table keeps every collection of a PR: only its newest complete one counts, and it replaces every file
			// row. Without a complete one the PR keeps the file rows it had.
			collection, ok := newestCollection[pull.BitbucketId]
			if !ok || !collection.contains(row.CreatedAt) {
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

// diffstatCollection is when the first and the last page of one collection of a PR were saved.
type diffstatCollection struct {
	first, last time.Time
}

func (c diffstatCollection) contains(t time.Time) bool {
	return !t.Before(c.first) && !t.After(c.last)
}

// newestDiffstatCollections returns, per PR, the newest complete collection in the extractor's window: from its first page
// (a request without a page parameter) to the page saved with diffstatEnd. Every row of one response gets the same
// created_at (gorm stamps one time per insert). A PR whose collections all stopped between two pages is absent.
func newestDiffstatCollections(db dal.Dal, extractor *api.StatefulApiExtractor[ApiPrDiffstatEntry]) (map[int]diffstatCollection, errors.Error) {
	if !db.HasTable(extractor.GetRawDataTable()) {
		return nil, nil
	}
	clauses := []dal.Clause{
		dal.Select("url, input, data, created_at"),
		dal.From(extractor.GetRawDataTable()),
		dal.Where("params = ?", extractor.GetRawDataParams()),
		dal.Where("created_at < ?", extractor.GetUntil()),
		dal.Orderby("id"),
	}
	if since := extractor.GetSince(); extractor.IsIncremental() && since != nil {
		clauses = append(clauses, dal.Where("created_at >= ?", since))
	}
	cursor, err := db.Cursor(clauses...)
	if err != nil {
		return nil, err
	}
	defer cursor.Close()

	started := map[int]time.Time{}
	complete := map[int]diffstatCollection{}
	for cursor.Next() {
		row := &api.RawData{}
		if err := db.Fetch(cursor, row); err != nil {
			return nil, err
		}
		pull := &BitbucketInput{}
		if err := json.Unmarshal(row.Input, pull); err != nil {
			return nil, errors.Convert(err)
		}
		entry := &ApiPrDiffstatEntry{}
		if err := json.Unmarshal(row.Data, entry); err != nil {
			return nil, errors.Convert(err)
		}
		if u, err := url.Parse(row.Url); err == nil && u.Query().Get("page") == "" {
			started[pull.BitbucketId] = row.CreatedAt
		}
		if first, ok := started[pull.BitbucketId]; ok && entry.EndOfDiffstat {
			complete[pull.BitbucketId] = diffstatCollection{first: first, last: row.CreatedAt}
			delete(started, pull.BitbucketId)
		}
	}
	return complete, errors.Convert(cursor.Err())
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
