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
import { StopOutlined, RedoOutlined } from '@ant-design/icons';
import { Button, Popconfirm, Space, Tooltip } from 'antd';

import API from '@/api';
import { IPipeline } from '@/types';
import { operator } from '@/utils';

import { isPipelineCancellable, isPipelineRetryable } from '../constant';

interface Props {
  pipeline: Pick<IPipeline, 'id' | 'status' | 'totalTasks'>;
  size?: 'small' | 'middle';
  onChange?: () => void;
}

export const PipelineActions = ({ pipeline, size = 'middle', onChange }: Props) => {
  const [operating, setOperating] = useState(false);
  // the button's tooltip would otherwise sit on top of the open confirmation
  const [confirming, setConfirming] = useState(false);

  const { id, status, totalTasks } = pipeline;

  const handleCancel = async () => {
    const [success] = await operator(() => API.pipeline.remove(id), {
      setOperating,
      formatMessage: () => `Pipeline ${id} is being cancelled`,
    });
    if (success) {
      onChange?.();
    }
  };

  const handleRetry = async () => {
    const [success] = await operator(() => API.pipeline.rerun(id), {
      setOperating,
      formatMessage: () => `Retrying the failed tasks of pipeline ${id}`,
    });
    if (success) {
      onChange?.();
    }
  };

  return (
    <Space size="small">
      {isPipelineCancellable(status) && (
        <Popconfirm
          title={`Cancel pipeline ${id}?`}
          description="Running tasks are stopped; data collected so far is kept."
          okText="Cancel pipeline"
          okButtonProps={{ danger: true }}
          cancelText="Keep running"
          onConfirm={handleCancel}
          onOpenChange={setConfirming}
        >
          <Tooltip title="Cancel" open={confirming ? false : undefined}>
            <Button size={size} danger aria-label="Cancel pipeline" loading={operating} icon={<StopOutlined />} />
          </Tooltip>
        </Popconfirm>
      )}
      {isPipelineRetryable(status, totalTasks) && (
        <Tooltip title="Retry failed and cancelled tasks">
          <Button
            size={size}
            aria-label="Retry failed tasks"
            loading={operating}
            icon={<RedoOutlined />}
            onClick={handleRetry}
          />
        </Tooltip>
      )}
    </Space>
  );
};
