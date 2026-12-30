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

package migrationscripts

import (
	plugin "github.com/apache/devlake/core/plugin"
)

// All return all the migration scripts
func All() []plugin.MigrationScript {
	return []plugin.MigrationScript{
		new(addInitTables20220803),
		new(addPipeline20220914),
		new(addPrCommits20221008),
		new(addDeployment20221013),
		new(addRepoIdAndCommitShaField20221014),
		new(addScope20230206),
		new(addPipelineStep20230215),
		new(addConnectionIdToTransformationRule),
		new(addTypeEnvToPipelineAndStep),
		new(addRepoIdField20230411),
		new(addRepoIdToPr),
		new(addBitbucketCommitAuthorInfo),
		new(renameTr2ScopeConfig),
		new(addRawParamTableForScope),
		new(addBuildNumberToPipelines),
		new(reCreatBitBucketPipelineSteps),
		new(addMergedByToPr),
		new(changeIssueComponentType),
		new(addApiTokenAuth),
		new(addPrReviewerTable),
		new(addEnvNamePattern),
		new(addResultToDeployments),
	}
}
