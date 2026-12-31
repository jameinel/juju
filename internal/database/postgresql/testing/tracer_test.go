// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/juju/tc"

	coretesting "github.com/juju/juju/internal/testing"
)

type tracerSuite struct {
	coretesting.BaseSuite
}

func TestTracerSuite(t *testing.T) {
	tc.Run(t, &tracerSuite{})
}

func (s *tracerSuite) TestLogsEachOriginalErrorOnce(c *tc.C) {
	var logged []string
	tracer := &errorTracer{logf: func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}}
	db := open(c, tracer)
	inTxn := func(f func(tx *sql.Tx) error) {
		tx, err := db.BeginTx(c.Context(), nil)
		c.Assert(err, tc.ErrorIsNil)
		defer func() { _ = tx.Rollback() }()
		c.Check(f(tx), tc.Not(tc.ErrorIsNil))
		// The transaction is aborted, so this fails too.
		_, err = tx.ExecContext(c.Context(), "SELECT 1")
		c.Check(err, tc.ErrorMatches, ".*current transaction is aborted.*")
	}

	inTxn(func(tx *sql.Tx) error {
		_, err := tx.ExecContext(c.Context(), "SELECT missing_a")
		return err
	})
	inTxn(func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(c.Context(), "SELECT missing_b")
		if err == nil {
			defer func() { _ = stmt.Close() }()
		}
		return err
	})
	inTxn(func(tx *sql.Tx) error {
		var value int
		return tx.QueryRowContext(c.Context(), "SELECT 1 / ?::int", 0).Scan(&value)
	})
	_, err := db.ExecContext(c.Context(), "SELECT ?::bool", 7)
	c.Check(err, tc.Not(tc.ErrorIsNil))

	c.Assert(logged, tc.HasLen, 4)
	c.Check(logged[0], tc.Equals, ErrorLogPrefix+
		`ERROR: column "missing_a" does not exist (SQLSTATE 42703)`+"\nSELECT missing_a")
	c.Check(logged[1], tc.Matches, `(?s).*\(SQLSTATE 42703\)`+"\nSELECT missing_b")
	c.Check(logged[2], tc.Matches, `(?s).*\(SQLSTATE 22012\)`+"\n"+`SELECT 1 / \$1::int`)
	c.Check(logged[3], tc.Matches, `(?s).*unable to encode 7 .*`+"\n"+`SELECT \$1::bool`)

	tracer.stop()
	_, err = db.ExecContext(c.Context(), "SELECT missing_c")
	c.Check(err, tc.Not(tc.ErrorIsNil))
	c.Check(logged, tc.HasLen, 4)
}
