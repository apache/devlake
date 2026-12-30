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

import {
  FieldTimeOutlined,
  LoadingOutlined,
  CheckCircleOutlined,
  CloseCircleOutlined,
  UndoOutlined,
} from '@ant-design/icons';

import { IPipelineStatus } from '@/types';

export const PipeLineStatusIcon = {
  [IPipelineStatus.CREATED]: <FieldTimeOutlined />,
  [IPipelineStatus.PENDING]: <FieldTimeOutlined />,
  [IPipelineStatus.ACTIVE]: <LoadingOutlined />,
  [IPipelineStatus.RUNNING]: <LoadingOutlined />,
  [IPipelineStatus.RERUN]: <LoadingOutlined />,
  [IPipelineStatus.COMPLETED]: <CheckCircleOutlined />,
  [IPipelineStatus.PARTIAL]: <CheckCircleOutlined />,
  [IPipelineStatus.FAILED]: <CloseCircleOutlined />,
  [IPipelineStatus.CANCELLED]: <UndoOutlined />,
};

export const PipeLineStatusLabel = {
  [IPipelineStatus.CREATED]: 'Created (Pending)',
  [IPipelineStatus.PENDING]: 'Created (Pending)',
  [IPipelineStatus.ACTIVE]: 'In Progress',
  [IPipelineStatus.RUNNING]: 'In Progress',
  [IPipelineStatus.RERUN]: 'In Progress',
  [IPipelineStatus.COMPLETED]: 'Succeeded',
  [IPipelineStatus.PARTIAL]: 'Partial Success',
  [IPipelineStatus.FAILED]: 'Failed',
  [IPipelineStatus.CANCELLED]: 'Cancelled',
};

export const PipelineFinishedStatuses = [
  IPipelineStatus.COMPLETED,
  IPipelineStatus.PARTIAL,
  IPipelineStatus.FAILED,
  IPipelineStatus.CANCELLED,
];

export const isPipelineFinished = (status: IPipelineStatus) => PipelineFinishedStatuses.includes(status);

// Statuses for which DELETE /pipelines/:id cancels the pipeline.
export const isPipelineCancellable = (status: IPipelineStatus) =>
  [
    IPipelineStatus.CREATED,
    IPipelineStatus.PENDING,
    IPipelineStatus.ACTIVE,
    IPipelineStatus.RUNNING,
    IPipelineStatus.RERUN,
  ].includes(status);

// POST /pipelines/:id/rerun only re-runs tasks that did not complete, so a fully
// successful pipeline has nothing to retry.
export const isPipelineRetryable = (status: IPipelineStatus, totalTasks: number) =>
  totalTasks > 0 && [IPipelineStatus.PARTIAL, IPipelineStatus.FAILED, IPipelineStatus.CANCELLED].includes(status);
