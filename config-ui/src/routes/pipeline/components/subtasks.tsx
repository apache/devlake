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

import { useMemo } from 'react';
import { Table, Typography } from 'antd';
import { sortBy } from 'lodash';

import API from '@/api';
import type { SubtaskDetail } from '@/api/pipeline/types';
import { useAutoRefresh } from '@/hooks';
import { IPipelineStatus } from '@/types';
import { formatTime } from '@/utils';

import { PipelineStatus } from './status';
import { formatElapsed } from './duration';

interface Props {
  pipelineId: ID;
  taskId: ID;
  taskFinished: boolean;
}

const subtaskStatus = (subtask: SubtaskDetail, taskFinished: boolean) => {
  switch (true) {
    case subtask.isFailed:
      return IPipelineStatus.FAILED;
    case !!subtask.finishedAt:
      return IPipelineStatus.COMPLETED;
    case !subtask.beganAt:
      return taskFinished ? IPipelineStatus.CANCELLED : IPipelineStatus.CREATED;
    // started but never finished while the task is over: it was interrupted
    case taskFinished:
      return IPipelineStatus.CANCELLED;
    default:
      return IPipelineStatus.RUNNING;
  }
};

export const PipelineSubtasks = ({ pipelineId, taskId, taskFinished }: Props) => {
  // GET /pipelines/:id/subtasks returns all tasks of the pipeline, so only poll
  // while the task we show is still running.
  const { data } = useAutoRefresh(() => API.pipeline.subTasks(pipelineId), [pipelineId, taskFinished], {
    cancel: () => taskFinished,
  });

  const subtasks = useMemo(() => {
    const task = data?.subtasks?.find((it) => String(it.id) === String(taskId));
    return sortBy(task?.subtaskDetails ?? [], ['number', 'id']);
  }, [data, taskId]);

  if (data && !subtasks.length) {
    return (
      <Typography.Text type="secondary">
        No subtask details recorded for this task yet. Some plugins (org, dora, refdiff) do not record them.
      </Typography.Text>
    );
  }

  return (
    <Table
      rowKey="id"
      size="small"
      loading={!data}
      pagination={false}
      dataSource={subtasks}
      columns={[
        { title: '#', dataIndex: 'number', key: 'number', width: 48 },
        {
          title: 'Subtask',
          dataIndex: 'name',
          key: 'name',
          render: (name, { isCollector }) => (
            <>
              {name}
              {isCollector && <Typography.Text type="secondary"> (collector)</Typography.Text>}
            </>
          ),
        },
        {
          title: 'Status',
          key: 'status',
          width: 160,
          render: (_, subtask) => <PipelineStatus status={subtaskStatus(subtask, taskFinished)} />,
        },
        {
          title: 'Started at',
          dataIndex: 'beganAt',
          key: 'beganAt',
          width: 170,
          render: (val) => formatTime(val, 'YYYY-MM-DD HH:mm:ss'),
        },
        {
          title: 'Duration',
          key: 'duration',
          width: 110,
          render: (_, { beganAt, finishedAt }) => formatElapsed(beganAt, finishedAt),
        },
        {
          title: 'Records',
          dataIndex: 'finishedRecords',
          key: 'finishedRecords',
          width: 100,
          align: 'right',
          render: (val: number) => (val ? val.toLocaleString() : '-'),
        },
        {
          title: 'Message',
          dataIndex: 'message',
          key: 'message',
          render: (val) =>
            val ? (
              <Typography.Paragraph type="danger" ellipsis={{ rows: 2, expandable: true }} style={{ margin: 0 }}>
                {val}
              </Typography.Paragraph>
            ) : null,
        },
      ]}
    />
  );
};
