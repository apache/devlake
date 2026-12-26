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

import dayjs from 'dayjs';

import { IPipelineStatus } from '@/types';

interface Props {
  status: IPipelineStatus;
  beganAt: string | null;
  finishedAt: string | null;
}

export const PipelineDuration = ({ status, beganAt, finishedAt }: Props) => {
  if (!beganAt) {
    return <span>-</span>;
  }

  if (
    ![IPipelineStatus.CANCELLED, IPipelineStatus.COMPLETED, IPipelineStatus.PARTIAL, IPipelineStatus.FAILED].includes(
      status,
    )
  ) {
    return <span>{dayjs(beganAt).toNow(true)}</span>;
  }

  if (!finishedAt) {
    return <span>-</span>;
  }

  return <span>{dayjs(beganAt).from(finishedAt, true)}</span>;
};

// formatElapsed renders the time between two instants as e.g. "1h 02m 13s".
// A missing end means "until now", for things that are still running.
export const formatElapsed = (beganAt: string | null, finishedAt: string | null) => {
  if (!beganAt) {
    return '-';
  }
  const seconds = Math.max(0, Math.round(dayjs(finishedAt ?? undefined).diff(dayjs(beganAt)) / 1000));
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  if (h > 0) {
    return `${h}h ${pad(m)}m ${pad(s)}s`;
  }
  if (m > 0) {
    return `${m}m ${pad(s)}s`;
  }
  return `${s}s`;
};
