/*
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
*/

package telemetry

import (
	"net/url"
	"regexp"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// attrExceptionMessage is the semantic convention key RecordError uses.
const attrExceptionMessage = attribute.Key("exception.message")

var urlInText = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// RedactURLs returns s with the query string, fragment and user info removed
// from every URL in it. Error messages of failed requests contain the full
// request URL (for example *url.Error), and some data sources take
// credentials in the query string, such as Gitee's access_token.
func RedactURLs(s string) string {
	return urlInText.ReplaceAllStringFunc(s, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return "[redacted url]"
		}
		if u.RawQuery == "" && u.Fragment == "" && u.User == nil {
			return raw
		}
		u.User = nil
		u.Fragment = ""
		if u.RawQuery != "" {
			u.RawQuery = "redacted"
		}
		return u.String()
	})
}

// recordSpanError records err on span and marks the span as failed, with any
// URL in the message redacted, see RedactURLs.
func recordSpanError(span trace.Span, err error) {
	msg := RedactURLs(err.Error())
	span.AddEvent("exception", trace.WithAttributes(
		AttrErrorType.String(ErrorType(err)),
		attrExceptionMessage.String(msg),
	))
	span.SetStatus(codes.Error, msg)
}
