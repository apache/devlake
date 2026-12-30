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

import { useState } from 'react';
import { Alert, Card, Space } from 'antd';

import { Loading } from '@/components';
import { IPipeline } from '@/types';

import { PipelineInfo } from './info';
import { PipelineTasks } from './tasks';
import { isNotFound, usePipelineDetail } from './use-pipeline-detail';

interface Props {
  id: ID;
  // shown above the cards once the pipeline is loaded
  header?: (pipeline: IPipeline) => React.ReactNode;
  tasksTitle?: React.ReactNode;
  tasksExtra?: React.ReactNode;
}

const errorMessage = (err: unknown) =>
  isNotFound(err) ? 'This pipeline does not exist, it may have been deleted.' : 'Failed to load the pipeline.';

export const PipelineDetail = ({ id, header, tasksTitle, tasksExtra }: Props) => {
  const [version, setVersion] = useState(0);
  const [expanded, setExpanded] = useState<React.Key[]>([]);

  const { data, error } = usePipelineDetail(id, expanded.length > 0, [version]);

  const handleChange = () => setVersion((v) => v + 1);

  if (!data) {
    return error ? <Alert type="error" showIcon message={errorMessage(error)} /> : <Loading />;
  }

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      {error ? (
        <Alert type="warning" showIcon message={`${errorMessage(error)} Showing the last loaded state.`} />
      ) : null}
      {header?.(data.pipeline)}
      <Card>
        <PipelineInfo pipeline={data.pipeline} onChange={handleChange} />
      </Card>
      <Card title={tasksTitle} extra={tasksExtra}>
        <PipelineTasks
          pipeline={data.pipeline}
          tasks={data.tasks}
          subtasks={data.subtasks}
          expandedKeys={expanded}
          onExpandedChange={setExpanded}
          onChange={handleChange}
        />
      </Card>
    </Space>
  );
};
