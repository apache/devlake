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
import { Button } from 'antd';

import API from '@/api';
import { Loading } from '@/components';
import { useAutoRefresh } from '@/hooks';
import { IPipeline, IPipelineStatus } from '@/types';
import { formatTime, operator } from '@/utils';

import * as S from '../styled';

import { PipelineStatus } from './status';
import { PipelineDuration } from './duration';

interface Props {
  id: ID;
  // bump to reload immediately, e.g. after a task was re-run elsewhere on the page
  version?: number;
  onChange?: () => void;
}

export const PipelineInfo = ({ id, version = 0, onChange }: Props) => {
  const [operating, setOperating] = useState(false);
  const [localVersion, setLocalVersion] = useState(0);

  const { data } = useAutoRefresh<IPipeline>(() => API.pipeline.get(id), [id, version, localVersion], {
    cancel: (data) => {
      return !!(
        data &&
        [
          IPipelineStatus.COMPLETED,
          IPipelineStatus.PARTIAL,
          IPipelineStatus.FAILED,
          IPipelineStatus.CANCELLED,
        ].includes(data.status)
      );
    },
  });

  const handleCancel = async () => {
    const [success] = await operator(() => API.pipeline.remove(id), {
      setOperating,
    });

    if (success) {
      setLocalVersion((v) => v + 1);
      onChange?.();
    }
  };

  const handleRerun = async () => {
    const [success] = await operator(() => API.pipeline.rerun(id), {
      setOperating,
    });

    if (success) {
      setLocalVersion((v) => v + 1);
      onChange?.();
    }
  };

  if (!data) {
    return <Loading />;
  }

  const { status, beganAt, finishedAt, stage, finishedTasks, totalTasks, message } = data;

  return (
    <S.Info>
      <ul>
        <li>
          <span>Status</span>
          <strong>
            <PipelineStatus status={status} />
          </strong>
        </li>
        <li>
          <span>Started at</span>
          <strong>{formatTime(beganAt)}</strong>
        </li>
        <li>
          <span>Duration</span>
          <strong>
            <PipelineDuration status={status} beganAt={beganAt} finishedAt={finishedAt} />
          </strong>
        </li>
        <li>
          <span>Current Stage</span>
          <strong>{stage}</strong>
        </li>
        <li>
          <span>Tasks Completed</span>
          <strong>
            {finishedTasks}/{totalTasks}
          </strong>
        </li>
        <li>
          {[IPipelineStatus.ACTIVE, IPipelineStatus.RUNNING, IPipelineStatus.RERUN].includes(status) && (
            <Button aria-label="Cancel pipeline" loading={operating} icon={<StopOutlined />} onClick={handleCancel} />
          )}
          {totalTasks > 0 &&
            [
              IPipelineStatus.COMPLETED,
              IPipelineStatus.PARTIAL,
              IPipelineStatus.FAILED,
              IPipelineStatus.CANCELLED,
            ].includes(status) && (
              <Button aria-label="Rerun pipeline" loading={operating} icon={<RedoOutlined />} onClick={handleRerun} />
            )}
        </li>
      </ul>
      {IPipelineStatus.FAILED === status && <p className="message">{message}</p>}
    </S.Info>
  );
};
