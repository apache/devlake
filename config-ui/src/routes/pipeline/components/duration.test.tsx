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

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { formatElapsed } from './duration';

describe('formatElapsed', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-09T12:00:00Z'));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows a dash before the start', () => {
    expect(formatElapsed(null, null)).toBe('-');
  });

  it.each([
    ['2026-12-09T10:00:00Z', '2026-12-09T10:00:42Z', '42s'],
    ['2026-12-09T10:00:00Z', '2026-12-09T10:22:05Z', '22m 05s'],
    ['2026-12-09T10:00:00Z', '2026-12-09T13:02:13Z', '3h 02m 13s'],
  ])('formats %s to %s as %s', (began, finished, expected) => {
    expect(formatElapsed(began, finished)).toBe(expected);
  });

  it('counts up to now while running', () => {
    expect(formatElapsed('2026-12-09T11:59:30Z', null)).toBe('30s');
  });
});
