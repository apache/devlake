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

import "testing"

func TestHotspotsQueryProjectParameter(t *testing.T) {
	// SonarQube Server removed the deprecated projectKey parameter.
	server := hotspotsQuery(false, "my-project", 2, 100)
	if got := server.Get("project"); got != "my-project" {
		t.Errorf("server query project = %q, want %q", got, "my-project")
	}
	if server.Has("projectKey") {
		t.Errorf("server query must not set projectKey: %v", server)
	}
	if server.Get("p") != "2" || server.Get("ps") != "100" {
		t.Errorf("server query paging = %v, want p=2 ps=100", server)
	}

	// SonarCloud still expects projectKey.
	cloud := hotspotsQuery(true, "my-project", 1, 100)
	if got := cloud.Get("projectKey"); got != "my-project" {
		t.Errorf("cloud query projectKey = %q, want %q", got, "my-project")
	}
	if cloud.Has("project") {
		t.Errorf("cloud query must not set project: %v", cloud)
	}
}
