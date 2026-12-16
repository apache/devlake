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
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

// EndFunc finishes what a Start* function began. status is the final DevLake
// status (for example TASK_COMPLETED); err, if any, is recorded on the span.
type EndFunc func(status string, err error)

// StartPipeline starts the span for a pipeline run and counts it as active.
// The returned context should be passed down to the pipeline's tasks so that
// their spans become children of the pipeline span.
func StartPipeline(ctx context.Context, pipelineID, blueprintID uint64) (context.Context, EndFunc) {
	inst := Get()
	ctx, span := Tracer().Start(ctx, "pipeline",
		trace.WithAttributes(
			AttrPipelineID.Int64(int64(pipelineID)),
			AttrBlueprintID.Int64(int64(blueprintID)),
		))
	inst.PipelinesActive.Add(ctx, 1)
	begin := time.Now()
	return ctx, func(status string, err error) {
		inst.PipelinesActive.Add(ctx, -1)
		inst.PipelineDuration.Record(ctx, time.Since(begin).Seconds(),
			metric.WithAttributes(AttrStatus.String(status)))
		endSpan(span, status, err)
	}
}

// StartTask starts the span for a task and counts it as active. It also
// stores the plugin name in the returned context (see WithPlugin).
func StartTask(ctx context.Context, plugin string, taskID, pipelineID uint64) (context.Context, EndFunc) {
	inst := Get()
	ctx = WithPlugin(ctx, plugin)
	ctx, span := Tracer().Start(ctx, "task "+plugin,
		trace.WithAttributes(
			AttrPlugin.String(plugin),
			AttrTaskID.Int64(int64(taskID)),
			AttrPipelineID.Int64(int64(pipelineID)),
		))
	pluginAttr := metric.WithAttributes(AttrPlugin.String(plugin))
	inst.TasksActive.Add(ctx, 1, pluginAttr)
	begin := time.Now()
	return ctx, func(status string, err error) {
		inst.TasksActive.Add(ctx, -1, pluginAttr)
		inst.TaskDuration.Record(ctx, time.Since(begin).Seconds(),
			metric.WithAttributes(AttrPlugin.String(plugin), AttrStatus.String(status)))
		endSpan(span, status, err)
	}
}

// StartSubtask starts the span for a subtask. The returned function records
// the subtask duration and the progress it reported (see SubtaskProgress).
func StartSubtask(ctx context.Context, plugin, subtask string) func(records int, err error) {
	inst := Get()
	_, span := Tracer().Start(ctx, "subtask "+subtask,
		trace.WithAttributes(AttrPlugin.String(plugin), AttrSubtask.String(subtask)))
	begin := time.Now()
	return func(records int, err error) {
		status := "completed"
		if err != nil {
			status = "failed"
			if t := ErrorType(err); t == "canceled" {
				status = "cancelled"
			}
		}
		attrs := []attribute.KeyValue{AttrPlugin.String(plugin), AttrSubtask.String(subtask)}
		if records > 0 {
			inst.SubtaskProgress.Add(ctx, int64(records), metric.WithAttributes(attrs...))
		}
		inst.SubtaskDuration.Record(ctx, time.Since(begin).Seconds(),
			metric.WithAttributes(append(attrs, AttrStatus.String(status))...))
		span.SetAttributes(attribute.Int("devlake.subtask.progress", records))
		endSpan(span, status, err)
	}
}

func endSpan(span trace.Span, status string, err error) {
	span.SetAttributes(AttrStatus.String(status))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}
