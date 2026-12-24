# Licensed to the Apache Software Foundation (ASF) under one or more
# contributor license agreements.  See the NOTICE file distributed with
# this work for additional information regarding copyright ownership.
# The ASF licenses this file to You under the Apache License, Version 2.0
# (the "License"); you may not use this file except in compliance with
# the License.  You may obtain a copy of the License at

#     http://www.apache.org/licenses/LICENSE-2.0

# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

from unittest.mock import Mock, call

import pytest
import requests

from pydevlake.api import API, APIException, PagedResponse, TokenPaginator
from pydevlake.model import Connection


def _response(status, retry_after=None, body=b'{}'):
    response = requests.Response()
    response.status_code = status
    response._content = body
    if retry_after is not None:
        response.headers['retry-after'] = retry_after
    return response


@pytest.fixture
def api(monkeypatch):
    api = API(Connection(name='test'))
    api.session.trust_env = False
    monkeypatch.setattr(api.session, 'send', Mock())
    return api


@pytest.fixture
def sleep(monkeypatch):
    sleep = Mock()
    monkeypatch.setattr('pydevlake.api.time.sleep', sleep)
    return sleep


@pytest.mark.parametrize(('header', 'delay'), [
    ('3', 3),
    ('0', 0),
    ('Thu, 01 Jan 1970 00:01:10 GMT', 10),
    ('Thu, 01 Jan 1970 00:00:50 GMT', 0),
    (None, 60),
    ('invalid', 60),
    ('-1', 60),
])
def test_retry_after(api, sleep, monkeypatch, header, delay):
    monkeypatch.setattr('pydevlake.api.time.time', lambda: 60)
    api.session.send.side_effect = [_response(429, header), _response(200)]

    assert api.get('https://example.invalid/items').status == 200
    sleep.assert_called_once_with(delay)
    assert api.session.send.call_count == 2


@pytest.mark.parametrize('header', ['3600', 'Thu, 01 Jan 1970 01:01:00 GMT'])
def test_long_retry_after_raises_without_sleeping(api, sleep, monkeypatch, header):
    monkeypatch.setattr('pydevlake.api.time.time', lambda: 60)
    api.session.send.side_effect = [_response(429, header), _response(200)]

    with pytest.raises(APIException) as exc:
        api.get('https://example.invalid/items')

    assert exc.value.response.headers['Retry-After'] == header
    sleep.assert_not_called()
    assert api.session.send.call_count == 1


def test_retry_wait_is_cumulative(api, sleep):
    api.session.send.side_effect = [_response(429, '40'), _response(429, '21'), _response(200)]

    with pytest.raises(APIException) as exc:
        api.get('https://example.invalid/items')

    assert exc.value.response.headers['Retry-After'] == '21'
    sleep.assert_called_once_with(40)
    assert api.session.send.call_count == 2


def test_retry_wait_can_use_the_full_budget_per_request(api, sleep):
    api.session.send.side_effect = [
        _response(429, '40'), _response(429, '20'), _response(200),
        _response(429), _response(200),
    ]

    assert api.get('https://example.invalid/items').status == 200
    assert api.get('https://example.invalid/other').status == 200
    assert sleep.call_args_list == [call(40), call(20), call(60)]


def test_retry_preserves_page_and_applies_pagination_once(api, sleep, monkeypatch):
    monkeypatch.setattr(API, 'paginator', TokenPaginator('items', 'next', 'cursor'))
    api.session.send.side_effect = [
        _response(200, body=b'{"items": [1], "next": "abc"}'),
        _response(429, '1'),
        _response(429, '2'),
        _response(200, body=b'{"items": [2], "next": null}'),
    ]

    first = api.get('https://example.invalid/items', limit=1)
    second = api.send(first.next_page_request)

    assert first.items == [1]
    assert list(second) == [2]
    assert not isinstance(second.response, PagedResponse)
    assert sleep.call_args_list == [call(1), call(2)]
    urls = [attempt.args[0].url for attempt in api.session.send.call_args_list]
    assert urls == ['https://example.invalid/items?limit=1'] + [
        'https://example.invalid/items?limit=1&cursor=abc'
    ] * 3


def test_persistent_rate_limit_raises_last_response(api, sleep):
    api.session.send.side_effect = [_response(429, str(i)) for i in range(1, 5)]

    with pytest.raises(APIException) as exc:
        api.get('https://example.invalid/items')

    assert exc.value.response.status == 429
    assert exc.value.response.headers['Retry-After'] == '4'
    assert sleep.call_args_list == [call(1), call(2), call(3)]
    assert api.session.send.call_count == 4


def test_other_errors_are_not_retried(api, sleep):
    api.session.send.return_value = _response(404)

    with pytest.raises(APIException) as exc:
        api.get('https://example.invalid/items')

    assert exc.value.response.status == 404
    sleep.assert_not_called()
    assert api.session.send.call_count == 1
