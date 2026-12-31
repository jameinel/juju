// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"context"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrorLogPrefix starts the log entry for a statement that failed. The error
// follows it on the same line, and the statement starts on the next line.
const ErrorLogPrefix = "PostgreSQL error: "

// inFailedTransaction is the SQLSTATE of a statement that PostgreSQL ignored
// because an earlier statement aborted the transaction.
const inFailedTransaction = "25P02"

// errorTracer logs each statement that fails. The code under test often
// hides the error: a worker can stop without reporting it to the test, and
// later statements in the same transaction fail only because it is aborted.
type errorTracer struct {
	mu sync.Mutex
	// logf is nil once the test has finished, because logging would panic.
	logf func(string, ...any)
	// last is the error logged last. A query that fails while it is prepared
	// reports the same error twice.
	last *pgconn.PgError
}

type statementKey struct{}

// TraceQueryStart is part of the [pgx.QueryTracer] interface.
func (t *errorTracer) TraceQueryStart(
	ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData,
) context.Context {
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

// TraceQueryEnd is part of the [pgx.QueryTracer] interface.
func (t *errorTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	t.logError(ctx, data.Err)
}

// TracePrepareStart is part of the [pgx.PrepareTracer] interface.
func (t *errorTracer) TracePrepareStart(
	ctx context.Context, _ *pgx.Conn, data pgx.TracePrepareStartData,
) context.Context {
	return context.WithValue(ctx, statementKey{}, data.SQL)
}

// TracePrepareEnd is part of the [pgx.PrepareTracer] interface.
func (t *errorTracer) TracePrepareEnd(ctx context.Context, _ *pgx.Conn, data pgx.TracePrepareEndData) {
	t.logError(ctx, data.Err)
}

func (t *errorTracer) logError(ctx context.Context, err error) {
	if err == nil || ctx.Err() != nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.logf == nil {
		return
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		if pgErr == t.last || pgErr.Code == inFailedTransaction {
			return
		}
		t.last = pgErr
	}
	t.logf("%s%v\n%s", ErrorLogPrefix, err, ctx.Value(statementKey{}))
}

// stop ends logging. It waits for a log entry that is being written.
func (t *errorTracer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.logf = nil
}
