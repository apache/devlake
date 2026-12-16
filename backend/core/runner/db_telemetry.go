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

package runner

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/apache/devlake/core/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"gorm.io/gorm"
)

const telemetryStartKey = "devlake:telemetry_start"

// registerGormTelemetry records the duration of every statement GORM executes
// into db.client.operation.duration. It deliberately creates no spans: DevLake
// issues millions of small statements per pipeline and a span for each would
// swamp any tracing backend.
//
// Nothing is registered unless telemetry is enabled, so a server without
// telemetry pays nothing per statement.
func registerGormTelemetry(db *gorm.DB) error {
	if !telemetry.Enabled() {
		return nil
	}
	system := dbSystemName(db.Dialector.Name())
	before := func(tx *gorm.DB) {
		tx.InstanceSet(telemetryStartKey, time.Now())
	}
	after := func(tx *gorm.DB) {
		v, ok := tx.InstanceGet(telemetryStartKey)
		if !ok {
			return
		}
		begin, ok := v.(time.Time)
		if !ok {
			return
		}
		elapsed := time.Since(begin).Seconds()
		ctx := tx.Statement.Context
		inst := telemetry.Get()
		sysAttr := telemetry.AttrDBSystem.String(system)
		opAttr := telemetry.AttrDBOperation.String(sqlOperation(tx.Statement.SQL.String()))
		if tx.Error != nil && tx.Error != gorm.ErrRecordNotFound {
			inst.DBOperationDuration.Record(ctx, elapsed, metric.WithAttributes(sysAttr, opAttr,
				telemetry.AttrErrorType.String(telemetry.ErrorType(tx.Error))))
		} else {
			inst.DBOperationDuration.Record(ctx, elapsed, metric.WithAttributes(sysAttr, opAttr))
		}
		if table := tx.Statement.Table; table != "" {
			tableAttrs := metric.WithAttributes(sysAttr, opAttr, telemetry.AttrDBCollection.String(table))
			inst.DBTableTime.Add(ctx, elapsed, tableAttrs)
			inst.DBTableOperations.Add(ctx, 1, tableAttrs)
		}
	}

	cb := db.Callback()
	// gorm's processor types are unexported, hence the repetition
	register := []func() error{
		func() error {
			return cb.Create().Before("gorm:create").Register("devlake:telemetry_before_create", before)
		},
		func() error {
			return cb.Create().After("gorm:create").Register("devlake:telemetry_after_create", after)
		},
		func() error {
			return cb.Query().Before("gorm:query").Register("devlake:telemetry_before_query", before)
		},
		func() error { return cb.Query().After("gorm:query").Register("devlake:telemetry_after_query", after) },
		func() error {
			return cb.Update().Before("gorm:update").Register("devlake:telemetry_before_update", before)
		},
		func() error {
			return cb.Update().After("gorm:update").Register("devlake:telemetry_after_update", after)
		},
		func() error {
			return cb.Delete().Before("gorm:delete").Register("devlake:telemetry_before_delete", before)
		},
		func() error {
			return cb.Delete().After("gorm:delete").Register("devlake:telemetry_after_delete", after)
		},
		func() error { return cb.Row().Before("gorm:row").Register("devlake:telemetry_before_row", before) },
		func() error { return cb.Row().After("gorm:row").Register("devlake:telemetry_after_row", after) },
		func() error { return cb.Raw().Before("gorm:raw").Register("devlake:telemetry_before_raw", before) },
		func() error { return cb.Raw().After("gorm:raw").Register("devlake:telemetry_after_raw", after) },
	}
	for _, r := range register {
		if err := r(); err != nil {
			return err
		}
	}
	return nil
}

// RegisterDBPoolTelemetry exports the connection pool statistics of sqlDB.
// Call it once, for the application's main database only.
func RegisterDBPoolTelemetry(sqlDB *sql.DB, dialectName string) error {
	if !telemetry.Enabled() {
		return nil
	}
	m := telemetry.Meter()
	system := telemetry.AttrDBSystem.String(dbSystemName(dialectName))
	usage, err := m.Int64ObservableUpDownCounter("db.client.connection.count",
		metric.WithDescription("Number of connections in the pool, by state."),
		metric.WithUnit("{connection}"))
	if err != nil {
		return err
	}
	maxConns, err := m.Int64ObservableUpDownCounter("db.client.connection.max",
		metric.WithDescription("Maximum number of open connections allowed (DB_MAX_CONNS)."),
		metric.WithUnit("{connection}"))
	if err != nil {
		return err
	}
	waits, err := m.Int64ObservableCounter("devlake.db.connection.waits",
		metric.WithDescription("Number of times a statement had to wait for a free connection."),
		metric.WithUnit("{wait}"))
	if err != nil {
		return err
	}
	waitTime, err := m.Float64ObservableCounter("devlake.db.connection.wait_time",
		metric.WithDescription("Total time spent waiting for a free connection."),
		metric.WithUnit("s"))
	if err != nil {
		return err
	}
	stateKey := attribute.Key("db.client.connection.state")
	idle := metric.WithAttributes(system, stateKey.String("idle"))
	used := metric.WithAttributes(system, stateKey.String("used"))
	sys := metric.WithAttributes(system)
	_, err = m.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		s := sqlDB.Stats()
		o.ObserveInt64(usage, int64(s.Idle), idle)
		o.ObserveInt64(usage, int64(s.InUse), used)
		o.ObserveInt64(maxConns, int64(s.MaxOpenConnections), sys)
		o.ObserveInt64(waits, s.WaitCount, sys)
		o.ObserveFloat64(waitTime, s.WaitDuration.Seconds(), sys)
		return nil
	}, usage, maxConns, waits, waitTime)
	return err
}

func dbSystemName(dialect string) string {
	if dialect == "postgres" {
		return "postgresql"
	}
	return dialect
}

// sqlOperation returns the leading SQL keyword of a statement, lower-cased, or
// "other" for anything unexpected, so the attribute stays low-cardinality.
func sqlOperation(sql string) string {
	sql = strings.TrimSpace(sql)
	end := strings.IndexAny(sql, " \t\n(")
	if end < 0 {
		end = len(sql)
	}
	switch op := strings.ToLower(sql[:end]); op {
	case "select", "insert", "update", "delete", "replace", "with",
		"create", "alter", "drop", "truncate", "show", "set", "lock", "unlock", "begin", "commit", "rollback":
		return op
	default:
		return "other"
	}
}
