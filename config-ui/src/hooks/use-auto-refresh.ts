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

import { useState, useEffect, useMemo, useRef } from 'react';

export const useAutoRefresh = <T>(
  request: () => Promise<T>,
  deps: React.DependencyList = [],
  option?: {
    cancel?: (data?: T) => boolean;
    // stop polling after this error, e.g. a 404 for something that was deleted
    stopOnError?: (error: unknown) => boolean;
    interval?: number;
    retryLimit?: number;
  },
) => {
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<T>();
  const [error, setError] = useState<unknown>();

  const timer = useRef<any>(undefined);
  const retryCount = useRef<number>(0);
  const optionRef = useRef(option);
  optionRef.current = option;

  const load = () => {
    setLoading(true);
    return request()
      .then((data: T) => {
        setData(data);
        setError(undefined);
      })
      .catch((err: unknown) => {
        setError(err);
        if (optionRef.current?.stopOnError?.(err)) {
          clearInterval(timer.current);
        }
      })
      .finally(() => {
        setLoading(false);
      });
  };

  useEffect(() => {
    load();
  }, [...deps]);

  useEffect(() => {
    timer.current = setInterval(() => {
      retryCount.current += 1;
      load();
    }, option?.interval ?? 5000);
    return () => clearInterval(timer.current);
  }, [...deps]);

  useEffect(() => {
    if (option?.cancel?.(data) || (option?.retryLimit && option?.retryLimit <= retryCount.current)) {
      clearInterval(timer.current);
    }
  }, [data]);

  return useMemo(
    () => ({
      loading,
      data,
      error,
    }),
    [loading, data, error],
  );
};
