<!--
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
-->
# The framework for Python plugins

This code handles calls from the main Golang server code into Python plugins via IPC.

## Rate limits

When a request through `pydevlake.api.API` returns HTTP 429, the client retries
the same request up to three times. It waits for the delay in seconds or the
HTTP date given by `Retry-After`, defaulting to 60 seconds if the header is
missing or invalid. If the last attempt is still rate limited, the plugin
receives an `APIException` for that response.
