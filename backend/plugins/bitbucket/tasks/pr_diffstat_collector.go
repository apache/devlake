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
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"

	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/log"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
)

const RAW_PULL_REQUEST_DIFFSTATS_TABLE = "bitbucket_api_pull_request_diffstats"

var CollectApiPrDiffstatsMeta = plugin.SubTaskMeta{
	Name:             "Collect PR Diffstats",
	EntryPoint:       CollectApiPullRequestDiffstats,
	EnabledByDefault: true,
	Description:      "Collect the per-file diffstat of open and merged pull requests from Bitbucket api",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_REVIEW},
}

func CollectApiPullRequestDiffstats(taskCtx plugin.SubTaskContext) errors.Error {
	rawDataSubTaskArgs, data := CreateRawDataSubTaskArgs(taskCtx, RAW_PULL_REQUEST_DIFFSTATS_TABLE)
	collectorWithState, err := helper.NewStatefulApiCollector(*rawDataSubTaskArgs)
	if err != nil {
		return err
	}

	iterator, err := GetOpenAndMergedPullRequestsIterator(taskCtx, collectorWithState)
	if err != nil {
		return err
	}
	defer iterator.Close()

	err = collectorWithState.InitCollector(helper.ApiCollectorArgs{
		ApiClient:             data.ApiClient,
		PageSize:              100,
		Input:                 iterator,
		UrlTemplate:           "repositories/{{ .Params.FullName }}/pullrequests/{{ .Input.BitbucketId }}/diffstat",
		GetNextPageCustomData: GetNextPageCustomData,
		Query: func(reqData *helper.RequestData) (url.Values, errors.Error) {
			query := url.Values{}
			query.Set("pagelen", fmt.Sprintf("%v", reqData.Pager.Size))
			query.Set("fields", "values.lines_added,values.lines_removed,values.status,values.new.path,values.old.path,next")
			if reqData.CustomData != nil {
				query.Set("page", reqData.CustomData.(string))
			}
			return query, nil
		},
		ResponseParser: parseDiffstatPage,
		AfterResponse:  skipUnreadableDiffstat(taskCtx.GetLogger()),
	})
	if err != nil {
		return err
	}

	return collectorWithState.Execute()
}

// diffstatEnd is saved with the entries of the last page. A collection without it stopped between two pages, and its file
// list must not be read as the whole one.
var diffstatEnd = json.RawMessage(`{"end_of_diffstat":true}`)

func parseDiffstatPage(res *http.Response) ([]json.RawMessage, errors.Error) {
	var page struct {
		Values []json.RawMessage `json:"values"`
		Next   string            `json:"next"`
	}
	if err := decodeResponse(res, &page); err != nil {
		return nil, err
	}
	if page.Next == "" {
		return append(page.Values, diffstatEnd), nil
	}
	return page.Values, nil
}

// statusDiffTooLarge is Bitbucket's answer when it cannot compute a diff in time, which happens again on every retry.
const statusDiffTooLarge = 555

// maxRefusalsWithoutDiffstat 403s with no diffstat served yet means the token cannot read the repository: fail loudly.
const maxRefusalsWithoutDiffstat = 10

// skipUnreadableDiffstat skips a PR whose diffstat Bitbucket will not serve, so one PR cannot fail the whole collection;
// the PR keeps the file rows it had. Only a first page is skipped: a later page failing would leave a partial file list.
func skipUnreadableDiffstat(logger log.Logger) func(res *http.Response) errors.Error {
	var refused, served atomic.Int64
	return func(res *http.Response) errors.Error {
		switch res.StatusCode {
		case http.StatusUnauthorized:
			return ignoreHTTPStatus404(res)
		case http.StatusNotFound, http.StatusGone, http.StatusForbidden, statusDiffTooLarge:
		default:
			if res.StatusCode < http.StatusMultipleChoices {
				served.Add(1)
			}
			return nil
		}
		if res.Request.URL.Query().Get("page") != "" {
			return errors.HttpStatus(res.StatusCode).New(fmt.Sprintf("diffstat %s failed on a later page (HTTP %d); its file list would be incomplete", res.Request.URL.Path, res.StatusCode))
		}
		if res.StatusCode == http.StatusForbidden && refused.Add(1) >= maxRefusalsWithoutDiffstat && served.Load() == 0 {
			return errors.HttpStatus(res.StatusCode).New(fmt.Sprintf("diffstat refused %d times and never served (HTTP 403): check the connection can read the repository", refused.Load()))
		}
		logger.Warn(nil, "skipping diffstat %s: HTTP %d", res.Request.URL.Path, res.StatusCode)
		return helper.ErrIgnoreAndContinue
	}
}
