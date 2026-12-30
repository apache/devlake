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

import { AxiosError, AxiosHeaders } from 'axios';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, render, renderHook, screen } from '@testing-library/react';

import { IPipelineStatus, ITask } from '@/types';

import { PipelineDetail } from './detail';
import { usePipelineDetail } from './use-pipeline-detail';

const api = vi.hoisted(() => ({ get: vi.fn(), tasks: vi.fn(), subTasks: vi.fn() }));
vi.mock('@/api', () => ({ default: { pipeline: api } }));
vi.mock('@/components', () => ({ Loading: () => <span>Loading</span> }));
vi.mock('./info', () => ({ PipelineInfo: () => <span>info</span> }));
vi.mock('./tasks', () => ({ PipelineTasks: () => <span>tasks</span> }));

const notFound = () =>
  new AxiosError('Request failed with status code 404', 'ERR_BAD_REQUEST', undefined, undefined, {
    status: 404,
    statusText: 'Not Found',
    headers: {},
    config: { headers: new AxiosHeaders() },
    data: {},
  });

const pipeline = (status: IPipelineStatus) => ({ id: 7, status, totalTasks: 2, finishedTasks: 1 });
const task = (id: number, status: IPipelineStatus) => ({ id, status, pipelineRow: id }) as unknown as ITask;

// lets resolved promises and React state updates settle
const tick = (ms = 0) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));

describe('usePipelineDetail', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    api.get.mockReset();
    api.tasks.mockReset().mockResolvedValue({ tasks: [task(1, IPipelineStatus.RUNNING)] });
    api.subTasks.mockReset().mockResolvedValue({ subtasks: [] });
  });
  afterEach(() => vi.useRealTimers());

  it('loads pipeline and tasks once per round, subtasks only when asked', async () => {
    api.get.mockResolvedValue(pipeline(IPipelineStatus.RUNNING));
    const { result, rerender } = renderHook(({ sub }) => usePipelineDetail(7, sub), { initialProps: { sub: false } });
    await tick();
    expect(result.current.data?.pipeline.status).toBe(IPipelineStatus.RUNNING);
    await tick(5000);
    expect(api.get).toHaveBeenCalledTimes(2);
    expect(api.tasks).toHaveBeenCalledTimes(2);
    expect(api.subTasks).not.toHaveBeenCalled();

    rerender({ sub: true });
    await tick();
    expect(api.subTasks).toHaveBeenCalledTimes(1);
    expect(result.current.data?.subtasks).toEqual([]);
  });

  it('stops polling once the pipeline is finished, even with tasks that never ran', async () => {
    api.get.mockResolvedValue(pipeline(IPipelineStatus.FAILED));
    api.tasks.mockResolvedValue({ tasks: [task(1, IPipelineStatus.FAILED), task(2, IPipelineStatus.CREATED)] });
    renderHook(() => usePipelineDetail(7, true));
    await tick();
    await tick(30000);
    expect(api.get).toHaveBeenCalledTimes(1);
    expect(api.subTasks).toHaveBeenCalledTimes(1);
  });

  it('returns the error and stops polling for a deleted pipeline', async () => {
    api.get.mockRejectedValue(notFound());
    const { result } = renderHook(() => usePipelineDetail(7, false));
    await tick();
    expect(result.current.error).toBeInstanceOf(AxiosError);
    expect(result.current.data).toBeUndefined();
    await tick(30000);
    expect(api.get).toHaveBeenCalledTimes(1);
  });

  it('keeps polling through other errors and clears the error on success', async () => {
    api.get.mockRejectedValueOnce(new Error('network')).mockResolvedValue(pipeline(IPipelineStatus.RUNNING));
    const { result } = renderHook(() => usePipelineDetail(7, false));
    await tick();
    expect(result.current.error).toBeTruthy();
    await tick(5000);
    expect(result.current.error).toBeUndefined();
    expect(result.current.data?.pipeline.status).toBe(IPipelineStatus.RUNNING);
  });
});

describe('PipelineDetail', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    api.get.mockReset().mockRejectedValue(notFound());
  });
  afterEach(() => vi.useRealTimers());

  it('tells the user the pipeline does not exist instead of a blank page', async () => {
    render(<PipelineDetail id={7} />);
    await tick();
    expect(screen.getByText('This pipeline does not exist, it may have been deleted.')).toBeTruthy();
    expect(screen.queryByText('info')).toBeNull();
  });

  it('keeps the last loaded state with a warning when a refresh fails', async () => {
    api.get.mockReset().mockResolvedValueOnce(pipeline(IPipelineStatus.RUNNING)).mockRejectedValue(new Error('down'));
    api.tasks.mockResolvedValue({ tasks: [] });
    render(<PipelineDetail id={7} />);
    await tick();
    expect(screen.getByText('info')).toBeTruthy();
    await tick(5000);
    expect(screen.getByText('info')).toBeTruthy();
    expect(screen.getByText('Failed to load the pipeline. Showing the last loaded state.')).toBeTruthy();
  });
});
