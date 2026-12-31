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

	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/common"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
)

const RAW_HOTSPOTS_TABLE = "sonarqube_api_hotspots"

var _ plugin.SubTaskEntryPoint = CollectHotspots

func CollectHotspots(taskCtx plugin.SubTaskContext) errors.Error {
	logger := taskCtx.GetLogger()
	logger.Info("collect hotspots")

	rawDataSubTaskArgs, data := CreateRawDataSubTaskArgs(taskCtx, RAW_HOTSPOTS_TABLE)

	collector, err := helper.NewApiCollector(helper.ApiCollectorArgs{
		RawDataSubTaskArgs: *rawDataSubTaskArgs,
		ApiClient:          data.ApiClient,
		PageSize:           100,
		Incremental:        false,
		UrlTemplate:        "hotspots/search",
		Query: func(reqData *helper.RequestData) (url.Values, errors.Error) {
			return hotspotsQuery(data.IsCloud, data.Options.ProjectKey, reqData.Pager.Page, reqData.Pager.Size), nil
		},
		ResponseParser: func(res *http.Response) ([]json.RawMessage, errors.Error) {
			var resData struct {
				Data []json.RawMessage `json:"hotspots"`
			}
			err := helper.UnmarshalResponse(res, &resData)

			// check if sonar report updated during collecting
			var issue struct {
				UpdateDate *common.Iso8601Time `json:"updateDate"`
			}
			for _, v := range resData.Data {
				err = errors.Convert(json.Unmarshal(v, &issue))
				if err != nil {
					return nil, err
				}
				if issue.UpdateDate.ToTime().After(data.TaskStartTime) {
					return nil, errors.Default.New(fmt.Sprintf(`Your data is affected by the latest analysis\n
						Please recollect this project: %s`, data.Options.ProjectKey))
				}
			}

			return resData.Data, err
		},
	})
	if err != nil {
		return err
	}
	return collector.Execute()
}

// hotspotsQuery builds the api/hotspots/search query. SonarQube Server
// renamed the projectKey parameter to project (deprecated since 10.2 and
// removed in recent Server releases), while SonarCloud still uses
// projectKey, so the parameter name depends on the connection type.
func hotspotsQuery(isCloud bool, projectKey string, page int, size int) url.Values {
	query := url.Values{}
	// no time range
	if isCloud {
		query.Set("projectKey", projectKey)
	} else {
		query.Set("project", projectKey)
	}
	query.Set("p", fmt.Sprintf("%v", page))
	query.Set("ps", fmt.Sprintf("%v", size))
	return query
}

var CollectHotspotsMeta = plugin.SubTaskMeta{
	Name:             "CollectHotspots",
	EntryPoint:       CollectHotspots,
	EnabledByDefault: true,
	Description:      "Collect Hotspots data from Sonarqube api",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE_QUALITY},
}
