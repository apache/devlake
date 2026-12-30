/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 */

import axios from 'axios';

import API from '@/api';
import type { SubTasksRes } from '@/api/pipeline/types';
import { useAutoRefresh } from '@/hooks';
import { IPipeline, ITask } from '@/types';

import { isPipelineFinished } from '../constant';

export type PipelineDetailData = {
  pipeline: IPipeline;
  tasks: ITask[];
  // only loaded while a task row is expanded, the endpoint returns every task's subtasks
  subtasks?: SubTasksRes['subtasks'];
};

export const isNotFound = (err: unknown) => axios.isAxiosError(err) && err.response?.status === 404;

/**
 * Polls one pipeline, its tasks and, if withSubtasks, its subtasks, every 5 s
 * in a single round until the pipeline is finished, so the pieces of the
 * detail page share one request per endpoint. Polling stops for good on a 404
 * (the pipeline was deleted); other errors are returned and retried.
 */
export const usePipelineDetail = (id: ID, withSubtasks: boolean, deps: React.DependencyList = []) =>
  useAutoRefresh<PipelineDetailData>(
    async () => {
      const [pipeline, taskRes, subtaskRes] = await Promise.all([
        API.pipeline.get(id),
        API.pipeline.tasks(id),
        withSubtasks ? API.pipeline.subTasks(id) : Promise.resolve(undefined),
      ]);
      return { pipeline, tasks: taskRes.tasks, subtasks: subtaskRes?.subtasks };
    },
    [id, withSubtasks, ...deps],
    {
      cancel: (res) => !!(res && isPipelineFinished(res.pipeline.status)),
      stopOnError: isNotFound,
    },
  );
