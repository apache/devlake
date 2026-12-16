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
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models/domainlayer"
	"github.com/apache/devlake/core/models/domainlayer/crossdomain"
	"github.com/apache/devlake/core/models/domainlayer/devops"
	"github.com/apache/devlake/core/models/domainlayer/ticket"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/pluginhelper/api"
)

var ConnectIncidentToDeploymentMeta = plugin.SubTaskMeta{
	Name:             "ConnectIncidentToDeployment",
	EntryPoint:       ConnectIncidentToDeployment,
	EnabledByDefault: true,
	Description:      "Connect incident issue to deployment",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CICD},
}

type simpleCicdDeploymentCommit struct {
	Id           string
	FinishedDate *time.Time
}

// productionDeployment is one successful production deployment commit of the project.
type productionDeployment struct {
	Id           string
	FinishedDate time.Time
	ScopeId      string
}

// productionDeploymentIndex answers "which was the latest successful production deployment that finished
// before time t", project-wide or for the CI/CD scope an incident names, without a database round trip
// per incident. Every slice is sorted by FinishedDate ascending.
type productionDeploymentIndex struct {
	db          dal.Dal
	projectName string
	all         []*productionDeployment
	// byScope maps the lower-cased name and id of each CI/CD scope of the project to its deployments.
	// It is only built when the first incident with a component shows up.
	byScope map[string][]*productionDeployment
}

// ConnectIncidentToDeployment will generate data to crossdomain.ProjectIncidentDeploymentRelationship.
func ConnectIncidentToDeployment(taskCtx plugin.SubTaskContext) errors.Error {
	db := taskCtx.GetDal()
	data := taskCtx.GetData().(*DoraTaskData)
	logger := taskCtx.GetLogger()
	// Clear previous results from the project
	err := db.Exec("DELETE FROM project_incident_deployment_relationships WHERE project_name = ?", data.Options.ProjectName)
	if err != nil {
		return errors.Default.Wrap(err, "error deleting previous project_incident_deployment_relationships")
	}
	logger.Info("delete previous project_incident_deployment_relationships")

	// Load the project's production deployments once instead of querying them for every incident:
	// with tens of thousands of incidents the per-incident query dominated the whole DORA pipeline.
	deployments, err := loadProductionDeployments(db, data.Options.ProjectName)
	if err != nil {
		return err
	}
	logger.Info("loaded %d production deployment commits", len(deployments.all))

	// select all issues belongs to the board
	clauses := []dal.Clause{
		dal.From(`incidents i`),
		dal.Join(`left join project_mapping pm on pm.row_id = i.scope_id and pm.table = i.table`),
		dal.Where("pm.project_name = ?", data.Options.ProjectName),
	}

	cursor, err := db.Cursor(clauses...)
	if err != nil {
		logger.Error(err, "db.cursor error")
		return err
	}
	defer cursor.Close()
	logger.Info("start enricher")
	enricher, err := api.NewDataConverter(api.DataConverterArgs{
		RawDataSubTaskArgs: api.RawDataSubTaskArgs{
			Ctx: taskCtx,
			Params: DoraApiParams{
				ProjectName: data.Options.ProjectName,
			},
			Table: "incidents",
		},
		InputRowType: reflect.TypeOf(ticket.Incident{}),
		Input:        cursor,
		Convert: func(inputRow interface{}) ([]interface{}, errors.Error) {
			incident := inputRow.(*ticket.Incident)
			projectIssueMetric := &crossdomain.ProjectIncidentDeploymentRelationship{
				DomainEntity: domainlayer.DomainEntity{
					Id: incident.Id,
				},
				ProjectName: data.Options.ProjectName,
			}
			logger.Debug("get incident: %+v", incident.Id)
			scdc, err := deployments.findIncidentDeployment(incident)
			if err != nil {
				return nil, err
			}
			if scdc == nil {
				logger.Warn(nil, "deployment commit not found for incident %s", incident.Id)
				return nil, nil
			}
			projectIssueMetric.DeploymentId = scdc.Id
			return []interface{}{projectIssueMetric}, nil
		},
	})
	if err != nil {
		return err
	}

	return enricher.Execute()
}

// loadProductionDeployments loads every successful production deployment commit of the project's CI/CD scopes.
func loadProductionDeployments(db dal.Dal, projectName string) (*productionDeploymentIndex, errors.Error) {
	cursor, err := db.Cursor(
		dal.Select("cdc.cicd_deployment_id, cdc.finished_date, cdc.cicd_scope_id"),
		dal.From("cicd_deployment_commits cdc"),
		dal.Join("JOIN project_mapping pm ON cdc.cicd_scope_id = pm.row_id AND pm.table = 'cicd_scopes'"),
		dal.Where(
			"pm.project_name = ? AND cdc.result = ? AND cdc.environment = ? AND cdc.finished_date IS NOT NULL",
			projectName, devops.RESULT_SUCCESS, devops.PRODUCTION,
		),
	)
	if err != nil {
		return nil, errors.Default.Wrap(err, "error loading production deployment commits")
	}
	defer cursor.Close()
	index := &productionDeploymentIndex{db: db, projectName: projectName}
	for cursor.Next() {
		d := &productionDeployment{}
		if err := errors.Convert(cursor.Scan(&d.Id, &d.FinishedDate, &d.ScopeId)); err != nil {
			return nil, errors.Default.Wrap(err, "error reading production deployment commit")
		}
		index.all = append(index.all, d)
	}
	if err := errors.Convert(cursor.Err()); err != nil {
		return nil, errors.Default.Wrap(err, "error loading production deployment commits")
	}
	sortByFinishedDate(index.all)
	return index, nil
}

// scopeDeployments returns the deployments of the project's CI/CD scope whose name or id equals component
// (already lower-cased), loading the scope names on first use.
func (idx *productionDeploymentIndex) scopeDeployments(component string) ([]*productionDeployment, errors.Error) {
	if idx.byScope == nil {
		cursor, err := idx.db.Cursor(
			dal.Select("cs.id, cs.name"),
			dal.From("cicd_scopes cs"),
			dal.Join("JOIN project_mapping pm ON cs.id = pm.row_id AND pm.table = 'cicd_scopes'"),
			dal.Where("pm.project_name = ?", idx.projectName),
		)
		if err != nil {
			return nil, errors.Default.Wrap(err, "error loading cicd scopes")
		}
		defer cursor.Close()
		keysByScopeId := make(map[string][]string)
		for cursor.Next() {
			var id string
			var name *string
			if err := errors.Convert(cursor.Scan(&id, &name)); err != nil {
				return nil, errors.Default.Wrap(err, "error reading cicd scope")
			}
			keys := []string{strings.ToLower(id)}
			if name != nil && strings.ToLower(*name) != keys[0] {
				keys = append(keys, strings.ToLower(*name))
			}
			keysByScopeId[id] = keys
		}
		if err := errors.Convert(cursor.Err()); err != nil {
			return nil, errors.Default.Wrap(err, "error loading cicd scopes")
		}
		// idx.all is sorted, so every list built from it in order is sorted as well
		idx.byScope = make(map[string][]*productionDeployment)
		for _, d := range idx.all {
			for _, key := range keysByScopeId[d.ScopeId] {
				idx.byScope[key] = append(idx.byScope[key], d)
			}
		}
	}
	return idx.byScope[component], nil
}

func sortByFinishedDate(list []*productionDeployment) {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].FinishedDate.Equal(list[j].FinishedDate) {
			return list[i].FinishedDate.Before(list[j].FinishedDate)
		}
		return list[i].Id < list[j].Id
	})
}

// latestBefore returns the deployment in list (sorted by FinishedDate) that finished last, strictly before t.
func latestBefore(list []*productionDeployment, t time.Time) *simpleCicdDeploymentCommit {
	// first position whose FinishedDate is not before t
	i := sort.Search(len(list), func(i int) bool { return !list[i].FinishedDate.Before(t) })
	if i == 0 {
		return nil
	}
	d := list[i-1]
	finished := d.FinishedDate
	return &simpleCicdDeploymentCommit{Id: d.Id, FinishedDate: &finished}
}

// findIncidentDeployment returns the latest successful production deployment of the project that finished before
// the incident started. When the incident names a component that matches a CI/CD scope of the project (its name,
// such as "owner/repo", or its id, case-insensitive), only that scope's deployments are considered, so the incident
// is tied to the release of the repository that caused it rather than to whichever repository deployed last. If the
// component matches no scope, or that scope has no earlier production deployment, the project-wide lookup is used.
func (idx *productionDeploymentIndex) findIncidentDeployment(incident *ticket.Incident) (*simpleCicdDeploymentCommit, errors.Error) {
	if incident.CreatedDate == nil {
		return nil, nil
	}
	component := strings.ToLower(strings.TrimSpace(incident.Component))
	if component != "" {
		list, err := idx.scopeDeployments(component)
		if err != nil {
			return nil, err
		}
		if scdc := latestBefore(list, *incident.CreatedDate); scdc != nil {
			return scdc, nil
		}
	}
	return latestBefore(idx.all, *incident.CreatedDate), nil
}
