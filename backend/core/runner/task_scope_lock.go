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
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/log"
	"github.com/apache/devlake/core/models"
	"github.com/apache/devlake/core/plugin"
)

// taskScopeLockPollInterval is how often a waiting task checks whether the
// scope it needs has been released. Tasks run for minutes, so a few seconds of
// extra latency is negligible.
var taskScopeLockPollInterval = 5 * time.Second

// taskScopeLockKey returns the lock key of the task, or "" when its plugin does
// not identify scopes (see plugin.PluginTaskScopeKey).
func taskScopeLockKey(task *models.Task) (string, errors.Error) {
	p, err := plugin.GetPlugin(task.Plugin)
	if err != nil {
		return "", errors.Default.WrapRaw(err)
	}
	keyer, ok := p.(plugin.PluginTaskScopeKey)
	if !ok {
		return "", nil
	}
	key, err := keyer.TaskScopeKey(task.Options)
	if err != nil || key == "" {
		return "", err
	}
	lockKey := fmt.Sprintf("%s:%s", task.Plugin, key)
	if len(lockKey) > 255 {
		return "", errors.Default.New(fmt.Sprintf("task scope lock key is longer than 255 characters: %s", lockKey))
	}
	return lockKey, nil
}

// acquireTaskScopeLock blocks until the task holds the lock for lockKey, or ctx
// is done. It returns a function that releases the lock.
//
// The lock is a row in _devlake_task_scope_locks keyed by lockKey: the task
// whose id is in the row holds the lock. Each task holds at most one
// lock and never waits while holding one, so tasks cannot deadlock each other.
// A row whose task is no longer running (it finished, or the server stopped
// while it ran, after which the task is marked as failed or to be resumed on
// startup) is stale and is taken over.
func acquireTaskScopeLock(
	ctx gocontext.Context,
	db dal.Dal,
	logger log.Logger,
	task *models.Task,
	lockKey string,
) (release func(), err errors.Error) {
	lock := &models.TaskScopeLock{
		LockKey:    lockKey,
		TaskId:     task.ID,
		PipelineId: task.PipelineId,
	}
	release = func() {
		if e := db.Delete(&models.TaskScopeLock{}, dal.Where("lock_key = ? AND task_id = ?", lockKey, task.ID)); e != nil {
			logger.Error(e, "failed to release scope lock %s", lockKey)
		}
	}
	loggedWaiting := false
	for {
		// insert the row unless another task holds it, then check who holds it;
		// this avoids logging a duplicate-key error on every poll
		lock.CreatedAt = time.Now()
		if e := db.CreateIfNotExist(lock); e != nil {
			return nil, errors.Default.Wrap(e, fmt.Sprintf("failed to acquire scope lock %s", lockKey))
		}
		holder := &models.TaskScopeLock{}
		findErr := db.First(holder, dal.Where("lock_key = ?", lockKey))
		if findErr != nil {
			if db.IsErrorNotFound(findErr) {
				continue // released in the meantime
			}
			return nil, errors.Default.Wrap(findErr, fmt.Sprintf("failed to read scope lock %s", lockKey))
		}
		if holder.TaskId == task.ID {
			// ours: just inserted, or left over by this very task (e.g. a task
			// resumed after a restart)
			if loggedWaiting {
				logger.Info("acquired scope lock %s", lockKey)
			}
			return release, nil
		}
		stale, staleErr := isTaskScopeLockStale(db, holder)
		if staleErr != nil {
			return nil, staleErr
		}
		if stale {
			logger.Warn(nil, "taking over stale scope lock %s held by task %d of pipeline %d", lockKey, holder.TaskId, holder.PipelineId)
			// delete only the row we inspected, so two waiters cannot both take it over
			if e := db.Delete(&models.TaskScopeLock{}, dal.Where("lock_key = ? AND task_id = ?", lockKey, holder.TaskId)); e != nil {
				return nil, errors.Default.Wrap(e, fmt.Sprintf("failed to remove stale scope lock %s", lockKey))
			}
			continue
		}

		if !loggedWaiting {
			logger.Info("scope %s is being processed by task %d of pipeline %d, waiting for it to finish", lockKey, holder.TaskId, holder.PipelineId)
			loggedWaiting = true
		}
		select {
		case <-ctx.Done():
			return nil, errors.Convert(ctx.Err())
		case <-time.After(taskScopeLockPollInterval):
		}
	}
}

func isTaskScopeLockStale(db dal.Dal, holder *models.TaskScopeLock) (bool, errors.Error) {
	holderTask := &models.Task{}
	err := db.First(holderTask, dal.Select("id, status"), dal.Where("id = ?", holder.TaskId))
	if err != nil {
		if db.IsErrorNotFound(err) {
			return true, nil
		}
		return false, errors.Default.Wrap(err, fmt.Sprintf("failed to read the task holding scope lock %s", holder.LockKey))
	}
	return holderTask.Status != models.TASK_RUNNING, nil
}
