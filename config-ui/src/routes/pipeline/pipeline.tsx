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

import { Link, useParams } from 'react-router-dom';
import { Descriptions } from 'antd';

import { PageHeader } from '@/components';
import { PATHS } from '@/config';

import { PipelineDetail } from './components';

export const Pipeline = () => {
  const { id } = useParams() as { id: string };

  return (
    <PageHeader
      breadcrumbs={[
        { name: 'Advanced', path: PATHS.BLUEPRINTS() },
        { name: 'Pipelines', path: PATHS.PIPELINES() },
        { name: `Pipeline ${id}`, path: PATHS.PIPELINE(id) },
      ]}
    >
      <PipelineDetail
        id={id}
        tasksTitle="Stages and tasks"
        tasksExtra="Expand a task to see its subtasks"
        header={(data) =>
          data.blueprintId || data.projectName ? (
            <Descriptions size="small" column={3}>
              {data.blueprintId ? (
                <Descriptions.Item label="Blueprint">
                  <Link to={PATHS.BLUEPRINT(data.blueprintId)}>{data.name || data.blueprintId}</Link>
                </Descriptions.Item>
              ) : null}
              {data.projectName ? (
                <Descriptions.Item label="Project">
                  <Link to={PATHS.PROJECT(data.projectName)}>{data.projectName}</Link>
                </Descriptions.Item>
              ) : null}
            </Descriptions>
          ) : null
        }
      />
    </PageHeader>
  );
};
