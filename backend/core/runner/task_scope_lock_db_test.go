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

package runner

import (
	gocontext "context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/impls/dalgorm"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// These tests need a real, disposable database: they create and empty the
// task and task scope lock tables. Unset DSNs skip them.
func forEachTaskLockTestDatabase(t *testing.T, run func(t *testing.T, db dal.Dal)) {
	for _, driver := range []string{"mysql", "postgres"} {
		t.Run(driver, func(t *testing.T) {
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
			require.NoError(t, database.AutoMigrate(&models.Task{}, &models.TaskScopeLock{}))
			for _, table := range []interface{}{&models.Task{}, &models.TaskScopeLock{}} {
				require.NoError(t, database.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(table).Error)
			}
			previous := taskScopeLockPollInterval
			taskScopeLockPollInterval = 20 * time.Millisecond
			t.Cleanup(func() { taskScopeLockPollInterval = previous })
			run(t, dalgorm.NewDalgorm(database))
		})
	}
}

func runningTask(t *testing.T, db dal.Dal, pipelineId uint64) *models.Task {
	task := &models.Task{Plugin: "jira", Status: models.TASK_RUNNING, PipelineId: pipelineId}
	require.NoError(t, db.Create(task))
	return task
}

func TestTaskScopeLockDatabase(t *testing.T) {
	forEachTaskLockTestDatabase(t, func(t *testing.T, db dal.Dal) {
		logger := logruslog.Global
		ctx := gocontext.Background()

		t.Run("a second task waits until the first releases the scope", func(t *testing.T) {
			first, second := runningTask(t, db, 1), runningTask(t, db, 2)
			release, err := acquireTaskScopeLock(ctx, db, logger, first, "jira:1:10")
			require.NoError(t, err)

			acquired := make(chan func(), 1)
			go func() {
				r, e := acquireTaskScopeLock(ctx, db, logger, second, "jira:1:10")
				if e != nil {
					t.Error(e)
				}
				acquired <- r
			}()
			select {
			case <-acquired:
				t.Fatal("second task acquired a scope that is still held")
			case <-time.After(200 * time.Millisecond):
			}
			release()
			select {
			case r := <-acquired:
				r()
			case <-time.After(5 * time.Second):
				t.Fatal("second task did not acquire the released scope")
			}
		})

		t.Run("different scopes do not wait for each other", func(t *testing.T) {
			first, second := runningTask(t, db, 1), runningTask(t, db, 2)
			r1, err := acquireTaskScopeLock(ctx, db, logger, first, "jira:1:20")
			require.NoError(t, err)
			defer r1()
			done := make(chan struct{})
			go func() {
				r2, e := acquireTaskScopeLock(ctx, db, logger, second, "jira:1:21")
				if e != nil {
					t.Error(e)
				} else {
					r2()
				}
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("a different scope was blocked")
			}
		})

		t.Run("a lock held by a task that is no longer running is taken over", func(t *testing.T) {
			crashed, next := runningTask(t, db, 1), runningTask(t, db, 2)
			_, err := acquireTaskScopeLock(ctx, db, logger, crashed, "gitlab:1:30")
			require.NoError(t, err)
			// e.g. the server restarted and marked the task as failed
			require.NoError(t, db.UpdateColumn(crashed, "status", models.TASK_FAILED))

			r, err := acquireTaskScopeLock(ctx, db, logger, next, "gitlab:1:30")
			require.NoError(t, err)
			holder := &models.TaskScopeLock{}
			require.NoError(t, db.First(holder, dal.Where("lock_key = ?", "gitlab:1:30")))
			require.Equal(t, next.ID, holder.TaskId)
			r()
		})

		t.Run("a resumed task reclaims its own lock", func(t *testing.T) {
			task := runningTask(t, db, 1)
			_, err := acquireTaskScopeLock(ctx, db, logger, task, "gitlab:1:40")
			require.NoError(t, err)
			r, err := acquireTaskScopeLock(ctx, db, logger, task, "gitlab:1:40")
			require.NoError(t, err)
			r()
			count, err := db.Count(dal.From(&models.TaskScopeLock{}), dal.Where("lock_key = ?", "gitlab:1:40"))
			require.NoError(t, err)
			require.Zero(t, count)
		})

		t.Run("waiting stops when the task is cancelled", func(t *testing.T) {
			first, second := runningTask(t, db, 1), runningTask(t, db, 2)
			r1, err := acquireTaskScopeLock(ctx, db, logger, first, "jira:1:50")
			require.NoError(t, err)
			defer r1()
			cancelCtx, cancel := gocontext.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			_, err = acquireTaskScopeLock(cancelCtx, db, logger, second, "jira:1:50")
			require.Error(t, err)
		})

		t.Run("many tasks on one scope run one at a time", func(t *testing.T) {
			var active, maxActive, finished int32
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				task := runningTask(t, db, uint64(100+i))
				wg.Add(1)
				go func() {
					defer wg.Done()
					r, e := acquireTaskScopeLock(ctx, db, logger, task, "gitextractor:repo-60")
					if e != nil {
						t.Error(e)
						return
					}
					n := atomic.AddInt32(&active, 1)
					for {
						m := atomic.LoadInt32(&maxActive)
						if n <= m || atomic.CompareAndSwapInt32(&maxActive, m, n) {
							break
						}
					}
					time.Sleep(10 * time.Millisecond)
					atomic.AddInt32(&active, -1)
					atomic.AddInt32(&finished, 1)
					r()
				}()
			}
			wg.Wait()
			require.EqualValues(t, 8, finished)
			require.EqualValues(t, 1, maxActive)
		})
	})
}
