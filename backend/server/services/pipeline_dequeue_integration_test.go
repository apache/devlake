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
	"os"
	"sync"
	"testing"
	"time"

	"github.com/apache/devlake/core/models"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/impls/dalgorm"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// openDequeueTestDatabase connects to a disposable database given by
// DEVLAKE_TEST_MYSQL_DSN or DEVLAKE_TEST_POSTGRES_DSN and points the services
// package at it. The test is skipped when the variable is unset, or when the
// database already holds queued pipelines that the dequeue could pick up.
func openDequeueTestDatabase(t *testing.T, driver string) *gorm.DB {
	t.Helper()
	env := "DEVLAKE_TEST_MYSQL_DSN"
	if driver == "postgres" {
		env = "DEVLAKE_TEST_POSTGRES_DSN"
	}
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skip("set " + env + " to a disposable database")
	}
	var dialect gorm.Dialector = mysql.Open(dsn)
	if driver == "postgres" {
		dialect = postgres.Open(dsn)
	}
	dalgorm.Init("01234567890123456789012345678901")
	database, err := gorm.Open(dialect, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&models.Pipeline{}, &models.DbPipelineLabel{}, &models.Task{}))
	var queued int64
	require.NoError(t, database.Model(&models.Pipeline{}).Where("status IN ?", pendingPipelineStatuses).Count(&queued).Error)
	if queued > 0 {
		t.Skipf("database holds %d queued pipelines; use an empty, disposable database", queued)
	}
	testDB := dalgorm.NewDalgorm(database)
	withProjectTestDatabase(t, testDB)
	previousRes := basicRes
	basicRes = contextimpl.NewDefaultBasicRes(nil, logruslog.Global, testDB)
	t.Cleanup(func() { basicRes = previousRes })
	return database
}

// createDequeueTestPipelines inserts pipelines directly, bypassing
// CreateDbPipeline, and removes them when the test ends.
func createDequeueTestPipelines(t *testing.T, database *gorm.DB, status string, n int, labels ...string) []uint64 {
	t.Helper()
	ids := make([]uint64, 0, n)
	for i := 0; i < n; i++ {
		p := &models.Pipeline{Name: t.Name(), Status: status, TotalTasks: 1}
		require.NoError(t, database.Create(p).Error)
		for _, label := range labels {
			require.NoError(t, database.Create(&models.DbPipelineLabel{PipelineId: p.ID, Name: label}).Error)
		}
		ids = append(ids, p.ID)
	}
	t.Cleanup(func() {
		require.NoError(t, database.Where("pipeline_id IN ?", ids).Delete(&models.DbPipelineLabel{}).Error)
		require.NoError(t, database.Where("id IN ?", ids).Delete(&models.Pipeline{}).Error)
	})
	return ids
}

func TestDequeuePipelineDatabase(t *testing.T) {
	for _, driver := range []string{"mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			t.Run("concurrent dequeues claim every pipeline exactly once", func(t *testing.T) {
				database := openDequeueTestDatabase(t, driver)
				const pipelines, workers = 30, 8
				ids := createDequeueTestPipelines(t, database, models.TASK_CREATED, pipelines)

				var mu sync.Mutex
				claims := map[uint64]int{}
				var wg sync.WaitGroup
				deadline := time.Now().Add(30 * time.Second)
				for w := 0; w < workers; w++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						for time.Now().Before(deadline) {
							p, err := dequeuePipeline([]string{})
							if err != nil {
								continue
							}
							if p == nil {
								return
							}
							mu.Lock()
							claims[p.ID]++
							mu.Unlock()
						}
					}()
				}
				wg.Wait()

				require.Len(t, claims, pipelines)
				for _, id := range ids {
					require.Equal(t, 1, claims[id], "pipeline %d claimed %d times", id, claims[id])
				}
				var running int64
				require.NoError(t, database.Model(&models.Pipeline{}).Where("id IN ? AND status = ?", ids, models.TASK_RUNNING).Count(&running).Error)
				require.EqualValues(t, pipelines, running)
			})

			t.Run("cancelled and running pipelines are not picked", func(t *testing.T) {
				database := openDequeueTestDatabase(t, driver)
				createDequeueTestPipelines(t, database, models.TASK_CANCELLED, 2)
				createDequeueTestPipelines(t, database, models.TASK_RUNNING, 2)
				p, err := dequeuePipeline([]string{})
				require.NoError(t, err)
				require.Nil(t, p)
			})

			t.Run("pipelines with a running parallel label wait", func(t *testing.T) {
				database := openDequeueTestDatabase(t, driver)
				ids := createDequeueTestPipelines(t, database, models.TASK_CREATED, 1, "parallel/gitlab-1")
				p, err := dequeuePipeline([]string{"parallel/gitlab-1"})
				require.NoError(t, err)
				require.Nil(t, p)
				p, err = dequeuePipeline([]string{"parallel/other"})
				require.NoError(t, err)
				require.NotNil(t, p)
				require.Equal(t, ids[0], p.ID)
			})

			t.Run("dequeue does not wait for an open progress update", func(t *testing.T) {
				database := openDequeueTestDatabase(t, driver)
				running := createDequeueTestPipelines(t, database, models.TASK_RUNNING, 1)
				queued := createDequeueTestPipelines(t, database, models.TASK_CREATED, 1)

				// A running task bumps finished_tasks on its pipeline row. Keep
				// that transaction open while the queue is polled.
				progressTx := database.Begin()
				require.NoError(t, progressTx.Error)
				require.NoError(t, progressTx.Model(&models.Pipeline{}).Where("id = ?", running[0]).
					UpdateColumn("finished_tasks", gorm.Expr("finished_tasks + 1")).Error)
				defer progressTx.Rollback()

				type result struct {
					p   *models.Pipeline
					err error
				}
				done := make(chan result, 1)
				go func() {
					p, err := dequeuePipeline([]string{})
					done <- result{p, err}
				}()
				select {
				case r := <-done:
					require.NoError(t, r.err)
					require.NotNil(t, r.p)
					require.Equal(t, queued[0], r.p.ID)
				case <-time.After(5 * time.Second):
					progressTx.Rollback()
					<-done
					t.Fatal("dequeuePipeline blocked behind an open update of another pipeline row")
				}
			})
		})
	}
}
