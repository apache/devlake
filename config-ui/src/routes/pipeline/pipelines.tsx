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
import { useState, useMemo, useEffect, useRef } from 'react';

import API from '@/api';
import { PageHeader } from '@/components';
import { PATHS } from '@/config';
import { useRefreshData } from '@/hooks';

import { PipelineTable } from './components';
import { isPipelineFinished } from './constant';

export const Pipelines = () => {
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);

  const [version, setVersion] = useState(0);

  const { ready, data: fresh } = useRefreshData(() => API.pipeline.list({ page, pageSize }), [page, pageSize, version]);

  // useRefreshData drops its data while reloading; keep showing the previous page
  // during a background refresh instead of flashing an empty table.
  const last = useRef(fresh);
  if (fresh) {
    last.current = fresh;
  }
  const data = fresh ?? last.current;

  const [dataSource, total] = useMemo(() => [(data?.pipelines ?? []).map((it) => it), data?.count ?? 0], [data]);

  // keep statuses and durations current while pipelines on this page are still running
  const hasUnfinished = dataSource.some((it) => !isPipelineFinished(it.status));
  useEffect(() => {
    if (!hasUnfinished) {
      return;
    }
    const timer = setTimeout(() => setVersion((v) => v + 1), 10000);
    return () => clearTimeout(timer);
  }, [hasUnfinished, version]);

  return (
    <PageHeader
      breadcrumbs={[
        { name: 'Advanced', path: PATHS.BLUEPRINTS() },
        { name: 'Pipelines', path: PATHS.PIPELINES() },
      ]}
    >
      <PipelineTable
        loading={!ready && !data}
        dataSource={dataSource}
        onChange={() => setVersion((v) => v + 1)}
        pagination={{
          current: page,
          pageSize,
          total,
          onChange: ((newPage: number, newPageSize: number) => {
            setPage(newPage);
            if (newPageSize !== pageSize) {
              setPageSize(newPageSize);
            }
          }) as (newPage: number) => void,
        }}
      />
    </PageHeader>
  );
};
