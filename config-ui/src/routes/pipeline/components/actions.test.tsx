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

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import { IPipelineStatus } from '@/types';

import { PipelineActions } from './actions';

// antd's Popconfirm measures its trigger; jsdom has no ResizeObserver.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

const api = vi.hoisted(() => ({ remove: vi.fn(), rerun: vi.fn() }));
vi.mock('@/api', () => ({ default: { pipeline: api } }));
vi.mock('@/utils', async () => ({ ...(await import('@/utils/operator')) }));

const renderActions = (status: IPipelineStatus, totalTasks = 3, onChange = vi.fn()) => {
  render(<PipelineActions pipeline={{ id: 7, status, totalTasks }} onChange={onChange} />);
  return onChange;
};

describe('PipelineActions', () => {
  beforeEach(() => {
    api.remove.mockReset().mockResolvedValue(undefined);
    api.rerun.mockReset().mockResolvedValue(undefined);
  });

  it.each([IPipelineStatus.CREATED, IPipelineStatus.RUNNING, IPipelineStatus.RERUN])(
    'offers cancel but not retry while %s',
    (status) => {
      renderActions(status);
      expect(screen.getByRole('button', { name: 'Cancel pipeline' })).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Retry failed tasks' })).toBeNull();
    },
  );

  it.each([IPipelineStatus.FAILED, IPipelineStatus.PARTIAL, IPipelineStatus.CANCELLED])(
    'offers retry but not cancel for %s',
    (status) => {
      renderActions(status);
      expect(screen.getByRole('button', { name: 'Retry failed tasks' })).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Cancel pipeline' })).toBeNull();
    },
  );

  it('offers nothing for a completed pipeline, since the backend has no failed task to re-run', () => {
    renderActions(IPipelineStatus.COMPLETED);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('offers no retry when the pipeline never produced tasks', () => {
    renderActions(IPipelineStatus.FAILED, 0);
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('asks for confirmation before cancelling', async () => {
    const onChange = renderActions(IPipelineStatus.RUNNING);
    fireEvent.click(screen.getByRole('button', { name: 'Cancel pipeline' }));
    expect(api.remove).not.toHaveBeenCalled();
    // the popconfirm's OK button carries the same label as the trigger
    await waitFor(() => expect(screen.getAllByRole('button', { name: 'Cancel pipeline' })).toHaveLength(2));
    fireEvent.click(screen.getAllByRole('button', { name: 'Cancel pipeline' })[1]);
    await waitFor(() => expect(api.remove).toHaveBeenCalledExactlyOnceWith(7));
    await waitFor(() => expect(onChange).toHaveBeenCalledOnce());
  });

  it('retries and notifies the parent', async () => {
    const onChange = renderActions(IPipelineStatus.FAILED);
    fireEvent.click(screen.getByRole('button', { name: 'Retry failed tasks' }));
    await waitFor(() => expect(api.rerun).toHaveBeenCalledExactlyOnceWith(7));
    await waitFor(() => expect(onChange).toHaveBeenCalledOnce());
  });
});
