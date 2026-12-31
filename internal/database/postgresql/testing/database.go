// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/juju/tc"

	"github.com/juju/juju/internal/database/postgresql"
	"github.com/juju/juju/internal/database/testconfig"
)

// maxConns limits each test database's connection pool. It matches the limit
// that the dbaccessor worker sets on a controller or model database.
const maxConns = 3

// owner owns every schema that this test process creates.
var owner = newSchemaOwner()

// Open returns a connection pool on a new, empty schema. Cleanup closes the
// pool and drops the schema, including after a failed setup, and fails the
// test if the drop removed anything outside the schema. It skips the test
// unless PostgreSQL is selected.
//
// Any number of test processes, on any number of hosts, can use the same
// PostgreSQL database.
//
// Each statement that fails is logged with the error that PostgreSQL gave.
func Open(c *tc.C) *sql.DB {
	return open(c, &errorTracer{logf: c.Logf})
}

func open(c *tc.C, tracer *errorTracer) *sql.DB {
	url := selectedURL(c)

	name, err := owner.createSchema(c.Context(), url, c.Logf)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), adminTimeout)
		defer cancel()
		outside, err := owner.dropSchema(ctx, url, name)
		c.Check(err, tc.ErrorIsNil)
		if len(outside) > 0 {
			c.Errorf("the test left objects outside schema %q that depend on it, "+
				"and dropping the schema dropped them too:\n%s",
				name, strings.Join(outside, "\n"))
		}
	})

	withTracer := func(config *pgx.ConnConfig) error {
		config.Tracer = tracer
		return nil
	}
	db, err := postgresql.Open(url, withTimeouts, withTracer, postgresql.WithSearchPath(name))
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(tracer.stop)
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	c.Assert(db.PingContext(c.Context()), tc.ErrorIsNil)
	return db
}

// LimitSchemaChange runs f, which applies a schema to a database from [Open].
// It waits while too many schemas are being created or dropped on the server.
// f must not call [Open].
func LimitSchemaChange(c *tc.C, f func()) {
	err := owner.limitSchemaChange(c.Context(), selectedURL(c), f)
	c.Assert(err, tc.ErrorIsNil)
}

func selectedURL(c *tc.C) string {
	config, err := testconfig.Load()
	c.Assert(err, tc.ErrorIsNil)
	if config.Backend != testconfig.PostgreSQL {
		c.Skip("requires JUJU_TEST_DATABASE=postgresql")
	}
	return config.PostgreSQLURL
}

// withTimeouts makes a blocked test fail with a PostgreSQL error rather than
// wait for the go test timeout.
func withTimeouts(config *pgx.ConnConfig) error {
	config.ConnectTimeout = 10 * time.Second
	config.RuntimeParams["lock_timeout"] = "30s"
	config.RuntimeParams["statement_timeout"] = "60s"
	config.RuntimeParams["idle_in_transaction_session_timeout"] = "60s"
	return nil
}

// withoutIdleTimeout keeps the server from closing a connection that is held
// open for its locks.
func withoutIdleTimeout(config *pgx.ConnConfig) error {
	config.RuntimeParams["idle_session_timeout"] = "0"
	return nil
}
