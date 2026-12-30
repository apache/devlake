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

import { useMemo, useState } from 'react';
import { RedoOutlined } from '@ant-design/icons';
import { Button, Collapse, Space, Table, Tooltip, Typography } from 'antd';
import { groupBy, maxBy, minBy, sortBy } from 'lodash';

import API from '@/api';
import type { SubTasksRes } from '@/api/pipeline/types';
import { IPipeline, ITask, IPipelineStatus } from '@/types';
import { formatTime, operator } from '@/utils';

import { isPipelineFinished } from '../constant';

import { PipelineStatus } from './status';
import { formatElapsed } from './duration';
import { PipelineSubtasks } from './subtasks';
import { getTaskName } from './task-name';

interface Props {
  pipeline: IPipeline;
  tasks: ITask[];
  // subtasks of all tasks, undefined while not loaded
  subtasks?: SubTasksRes['subtasks'];
  expandedKeys: React.Key[];
  onExpandedChange: (keys: React.Key[]) => void;
  // called after a task was re-run, to reload the pipeline
  onChange?: () => void;
}

const stageStatus = (tasks: ITask[]) => {
  switch (true) {
    case tasks.some((task) => [IPipelineStatus.ACTIVE, IPipelineStatus.RUNNING].includes(task.status)):
      return IPipelineStatus.RUNNING;
    case tasks.every((task) => task.status === IPipelineStatus.COMPLETED):
      return IPipelineStatus.COMPLETED;
    case tasks.some((task) => task.status === IPipelineStatus.FAILED):
      return IPipelineStatus.FAILED;
    case tasks.some((task) => task.status === IPipelineStatus.CANCELLED):
      return IPipelineStatus.CANCELLED;
    default:
      return IPipelineStatus.CREATED;
  }
};

const TaskRetry = ({ task, onChange }: { task: ITask; onChange?: () => void }) => {
  const [operating, setOperating] = useState(false);

  const handleRetry = async () => {
    const [success] = await operator(() => API.task.rertun(task.id), {
      setOperating,
      formatMessage: () => `Retrying task ${task.id}`,
    });
    if (success) {
      onChange?.();
    }
  };

  return (
    <Tooltip title="Retry this task">
      <Button size="small" aria-label="Retry task" loading={operating} icon={<RedoOutlined />} onClick={handleRetry} />
    </Tooltip>
  );
};

export const PipelineTasks = ({ pipeline, tasks: data, subtasks, expandedKeys, onExpandedChange, onChange }: Props) => {
  const stages = useMemo(() => {
    const grouped = groupBy(sortBy(data, 'id'), 'pipelineRow');
    return sortBy(Object.keys(grouped), (key) => Number(key)).map((key) => ({ key, tasks: grouped[key] }));
  }, [data]);

  if (!data.length) {
    return <Typography.Text type="secondary">This pipeline has no tasks.</Typography.Text>;
  }

  // The backend refuses to re-run a single task while the pipeline is still running or queued.
  // Once the pipeline is over, tasks of later stages stay "created" forever, so a
  // task only counts as in flight while its pipeline is too.
  const pipelineFinished = isPipelineFinished(pipeline.status);
  const handleChange = () => onChange?.();

  return (
    <Collapse
      defaultActiveKey={stages.map((stage) => stage.key)}
      items={stages.map(({ key, tasks }) => {
        const status = stageStatus(tasks);
        const finished = tasks.filter((task) => task.status === IPipelineStatus.COMPLETED).length;
        const beganAt = minBy(tasks, (task) => task.beganAt ?? '9999')?.beganAt ?? null;
        const finishedAt =
          status === IPipelineStatus.RUNNING
            ? null
            : (maxBy(tasks, (task) => task.finishedAt ?? '')?.finishedAt ?? null);
        return {
          key,
          label: (
            <Space size="large">
              <strong>Stage {key}</strong>
              <PipelineStatus status={status} />
              <Typography.Text type="secondary">
                {finished}/{tasks.length} tasks completed
              </Typography.Text>
              <Typography.Text type="secondary">{formatElapsed(beganAt, finishedAt)}</Typography.Text>
            </Space>
          ),
          children: (
            <Table
              rowKey="id"
              size="small"
              pagination={false}
              dataSource={tasks}
              expandable={{
                expandedRowKeys: expandedKeys,
                onExpandedRowsChange: (keys) =>
                  // keys of the other stages' tables are kept
                  onExpandedChange([...expandedKeys.filter((k) => !tasks.some((task) => task.id === k)), ...keys]),
                expandedRowRender: (task) => (
                  <Space orientation="vertical" style={{ width: '100%' }}>
                    {task.status === IPipelineStatus.FAILED && task.message && (
                      <Typography.Paragraph type="danger" copyable style={{ whiteSpace: 'pre-wrap', margin: 0 }}>
                        {task.message}
                      </Typography.Paragraph>
                    )}
                    <PipelineSubtasks
                      details={
                        subtasks && (subtasks.find((it) => String(it.id) === String(task.id))?.subtaskDetails ?? [])
                      }
                      taskFinished={pipelineFinished || isPipelineFinished(task.status)}
                    />
                  </Space>
                ),
              }}
              columns={[
                { title: 'Task', dataIndex: 'id', key: 'id', width: 90 },
                {
                  title: 'Name',
                  key: 'name',
                  render: (_, task) => getTaskName(task),
                },
                {
                  title: 'Status',
                  key: 'status',
                  width: 220,
                  render: (_, task) => (
                    <>
                      <PipelineStatus status={task.status} />
                      {task.status === IPipelineStatus.FAILED && task.message && (
                        <Typography.Text type="danger" ellipsis={{ tooltip: task.message }} style={{ maxWidth: 200 }}>
                          {task.message}
                        </Typography.Text>
                      )}
                    </>
                  ),
                },
                {
                  title: 'Subtasks',
                  key: 'progress',
                  width: 100,
                  render: (_, { progressDetail }) =>
                    progressDetail?.totalSubTasks
                      ? `${progressDetail.finishedSubTasks}/${progressDetail.totalSubTasks}`
                      : '-',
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
                  render: (_, { status, beganAt, finishedAt }) =>
                    formatElapsed(beganAt, isPipelineFinished(status) ? (finishedAt ?? beganAt) : null),
                },
                {
                  title: '',
                  key: 'action',
                  width: 60,
                  render: (_, task) =>
                    pipelineFinished && isPipelineFinished(task.status) ? (
                      <TaskRetry task={task} onChange={handleChange} />
                    ) : null,
                },
              ]}
            />
          ),
        };
      })}
    />
  );
};
