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
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apache/devlake/core/config"
	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/plugin"
	contextimpl "github.com/apache/devlake/impls/context"
	"github.com/apache/devlake/impls/logruslog"
	"github.com/stretchr/testify/require"
)

// scopeLockTestPlugin is a minimal plugin whose single subtask records how many
// of its tasks run at the same time.
type scopeLockTestPlugin struct {
	active, maxActive int32
}

func (p *scopeLockTestPlugin) Description() string { return "scope lock test" }
func (p *scopeLockTestPlugin) RootPkgPath() string { return "scopelocktest" }
func (p *scopeLockTestPlugin) Name() string        { return "scopelocktest" }

func (p *scopeLockTestPlugin) SubTaskMetas() []plugin.SubTaskMeta {
	return []plugin.SubTaskMeta{{
		Name:             "work",
		EnabledByDefault: true,
		EntryPoint: func(plugin.SubTaskContext) errors.Error {
			n := atomic.AddInt32(&p.active, 1)
			for {
				m := atomic.LoadInt32(&p.maxActive)
				if n <= m || atomic.CompareAndSwapInt32(&p.maxActive, m, n) {
					break
				}
			}
			time.Sleep(150 * time.Millisecond)
			atomic.AddInt32(&p.active, -1)
			return nil
		},
	}}
}

func (p *scopeLockTestPlugin) PrepareTaskData(plugin.TaskContext, map[string]interface{}) (interface{}, errors.Error) {
	return nil, nil
}

func (p *scopeLockTestPlugin) TaskScopeKey(options map[string]interface{}) (string, errors.Error) {
	key, _ := options["scope"].(string)
	return key, nil
}

func TestRunTaskScopeLockDatabase(t *testing.T) {
	forEachTaskLockTestDatabase(t, func(t *testing.T, db dal.Dal) {
		require.NoError(t, db.AutoMigrate(&models.Pipeline{}))
		require.NoError(t, db.AutoMigrate(&models.Subtask{}))
		config.GetConfig().Set("LOGGING_DIR", t.TempDir())
		basicRes := contextimpl.NewDefaultBasicRes(config.GetConfig(), logruslog.Global, db)

		runTasks := func(t *testing.T, scopes ...string) int32 {
			p := &scopeLockTestPlugin{}
			require.NoError(t, plugin.RegisterPlugin(p.Name(), p))
			var wg sync.WaitGroup
			errs := make([]error, len(scopes))
			for i, scope := range scopes {
				pipeline := &models.Pipeline{Name: fmt.Sprintf("pipeline-%d", i), Status: models.TASK_RUNNING}
				require.NoError(t, db.Create(pipeline))
				task := &models.Task{
					Plugin:     p.Name(),
					Options:    map[string]interface{}{"scope": scope},
					Status:     models.TASK_CREATED,
					PipelineId: pipeline.ID,
				}
				require.NoError(t, db.Create(task))
				wg.Add(1)
				go func(i int, taskId uint64) {
					defer wg.Done()
					progress := make(chan plugin.RunningProgress, 100)
					go func() {
						for range progress { //nolint:revive // drain
						}
					}()
					errs[i] = RunTask(gocontext.Background(), basicRes, progress, taskId)
					close(progress)
				}(i, task.ID)
			}
			wg.Wait()
			for _, err := range errs {
				require.NoError(t, err)
			}
			count, err := db.Count(dal.From(&models.TaskScopeLock{}))
			require.NoError(t, err)
			require.Zero(t, count, "all scope locks are released")
			return p.maxActive
		}

		t.Run("tasks for the same scope in different pipelines run one at a time", func(t *testing.T) {
			require.EqualValues(t, 1, runTasks(t, "board-1", "board-1", "board-1"))
		})
		t.Run("tasks for different scopes still run in parallel", func(t *testing.T) {
			require.EqualValues(t, 3, runTasks(t, "board-1", "board-2", "board-3"))
		})
		t.Run("tasks without a scope key are not locked", func(t *testing.T) {
			require.EqualValues(t, 2, runTasks(t, "", ""))
		})
	})
}
