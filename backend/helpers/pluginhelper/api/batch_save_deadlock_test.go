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

package api

import (
	"fmt"
	"math/rand"
	"os"
	"reflect"
	"sync"
	"testing"

	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/impls/dalgorm"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type batchSaveDeadlockRow struct {
	Id    string `gorm:"primaryKey;type:varchar(255)"`
	Value string `gorm:"type:varchar(255)"`
}

func (batchSaveDeadlockRow) TableName() string { return "_test_batch_save_deadlock" }

// TestBatchSaveConcurrentOverlappingUpserts reproduces what happens when two
// tasks convert overlapping data into the same domain table at the same time,
// e.g. two Jira boards that share issues writing issue_changelogs: both flush
// batches of upserts that touch the same primary keys, each in its own order.
// Before BatchSave sorted its batches, the databases detected a deadlock
// (Postgres 40P01, MySQL 1213) and one of the tasks failed.
//
// Use dedicated, disposable databases: the test creates and drops a table.
// Unset DSNs keep ordinary unit-test runs independent of database servers.
func TestBatchSaveConcurrentOverlappingUpserts(t *testing.T) {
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
			database, err := gorm.Open(dialect, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := database.DB()
			require.NoError(t, err)
			t.Cleanup(func() {
				_ = database.Migrator().DropTable(&batchSaveDeadlockRow{})
				require.NoError(t, sqlDB.Close())
			})
			require.NoError(t, database.Migrator().DropTable(&batchSaveDeadlockRow{}))
			require.NoError(t, database.AutoMigrate(&batchSaveDeadlockRow{}))
			basicRes := contextimpl.NewDefaultBasicRes(nil, logruslog.Global, dalgorm.NewDalgorm(database))

			const (
				workers   = 4
				keys      = 2000
				batchSize = 500
				rounds    = 10
			)
			var wg sync.WaitGroup
			errs := make(chan error, workers)
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func(w int) {
					defer wg.Done()
					rnd := rand.New(rand.NewSource(int64(w)))
					for r := 0; r < rounds; r++ {
						saver, err := NewBatchSave(basicRes, reflect.TypeOf(&batchSaveDeadlockRow{}), batchSize)
						if err != nil {
							errs <- err
							return
						}
						// every worker writes every key, in its own random order
						for _, k := range rnd.Perm(keys) {
							row := &batchSaveDeadlockRow{Id: fmt.Sprintf("key:%d", k), Value: fmt.Sprintf("w%d r%d", w, r)}
							if err := saver.Add(row); err != nil {
								errs <- err
								return
							}
						}
						if err := saver.Close(); err != nil {
							errs <- err
							return
						}
					}
				}(w)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			var count int64
			require.NoError(t, database.Model(&batchSaveDeadlockRow{}).Count(&count).Error)
			require.EqualValues(t, keys, count)
		})
	}
}
