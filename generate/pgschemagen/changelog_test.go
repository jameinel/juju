// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/internal/database"
	pgtesting "github.com/juju/juju/internal/database/postgresql/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

type changeLogSuite struct {
	coretesting.BaseSuite
}

func TestChangeLogSuite(t *testing.T) {
	tc.Run(t, &changeLogSuite{})
}

func (s *changeLogSuite) TestAllocationAndRollback(c *tc.C) {
	db := openChangeLog(c)
	insert := func(query string) int64 {
		var id int64
		err := db.QueryRowContext(c.Context(), query).Scan(&id)
		c.Assert(err, tc.ErrorIsNil)
		return id
	}
	c.Check(insert(`INSERT INTO change_log (changed) VALUES ('first') RETURNING id`), tc.Equals, int64(1))
	c.Check(insert(`INSERT INTO change_log (id, changed) VALUES (50, 'explicit') RETURNING id`), tc.Equals, int64(50))
	c.Check(insert(`INSERT INTO change_log (id, changed) VALUES (0, 'zero') RETURNING id`), tc.Equals, int64(0))
	c.Check(insert(`INSERT INTO change_log (id, changed) VALUES (NULL, 'next') RETURNING id`), tc.Equals, int64(51))
	var visible int
	err := db.QueryRowContext(c.Context(), `SELECT count(*) FROM change_log WHERE id > 50 AND changed = 'zero'`).Scan(&visible)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(visible, tc.Equals, 0)
	tx, err := db.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	var rolledBack int64
	err = tx.QueryRowContext(c.Context(), `INSERT INTO change_log (changed) VALUES ('rollback') RETURNING id`).Scan(&rolledBack)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(tx.Rollback(), tc.ErrorIsNil)
	next := insert(`INSERT INTO change_log (changed) VALUES ('after rollback') RETURNING id`)
	c.Check(next > rolledBack, tc.IsTrue)
	var count int
	c.Assert(db.QueryRowContext(c.Context(), `SELECT count(*) FROM change_log WHERE changed = 'rollback'`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
	_, err = db.ExecContext(c.Context(), `INSERT INTO change_log (id, changed) VALUES (50, 'duplicate')`)
	c.Check(database.IsErrConstraintPrimaryKey(err), tc.IsTrue)
}

func (s *changeLogSuite) TestCommitOrderedVisibility(c *tc.C) {
	db := openChangeLog(c)
	first, err := db.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = first.Rollback() })
	var firstID int64
	err = first.QueryRowContext(c.Context(), `INSERT INTO change_log (changed) VALUES ('first') RETURNING id`).Scan(&firstID)
	c.Assert(err, tc.ErrorIsNil)

	conn, err := db.Conn(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(conn.Close(), tc.ErrorIsNil) })
	var pid int
	c.Assert(conn.QueryRowContext(c.Context(), "SELECT pg_backend_pid()").Scan(&pid), tc.ErrorIsNil)
	second, err := conn.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = second.Rollback() })
	ctx, cancel := context.WithCancel(c.Context())
	type result struct {
		id  int64
		err error
	}
	done := make(chan result, 1)
	c.Cleanup(func() {
		cancel()
		for range done {
		}
	})
	go func() {
		defer close(done)
		var id int64
		err := second.QueryRowContext(ctx, `INSERT INTO change_log (changed) VALUES ('second') RETURNING id`).Scan(&id)
		done <- result{id, err}
	}()
	waitForAdvisoryLock(c, db, pid, done)
	var visible int
	c.Assert(db.QueryRowContext(c.Context(), "SELECT count(*) FROM change_log").Scan(&visible), tc.ErrorIsNil)
	c.Check(visible, tc.Equals, 0)
	c.Assert(first.Commit(), tc.ErrorIsNil)
	res := <-done
	c.Assert(res.err, tc.ErrorIsNil)
	c.Check(res.id > firstID, tc.IsTrue)
	var watermark int64
	c.Assert(db.QueryRowContext(c.Context(), "SELECT max(id) FROM change_log").Scan(&watermark), tc.ErrorIsNil)
	c.Check(watermark, tc.Equals, firstID)
	c.Assert(second.Commit(), tc.ErrorIsNil)
	var observed int64
	c.Assert(db.QueryRowContext(c.Context(), "SELECT id FROM change_log WHERE id > ?", watermark).Scan(&observed), tc.ErrorIsNil)
	c.Check(observed, tc.Equals, res.id)
}

func (s *changeLogSuite) TestIndependentSchemas(c *tc.C) {
	firstDB := openChangeLog(c)
	secondDB := openChangeLog(c)
	first, err := firstDB.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = first.Rollback() })
	_, err = first.ExecContext(c.Context(), `INSERT INTO change_log (changed) VALUES ('first')`)
	c.Assert(err, tc.ErrorIsNil)
	var id int64
	err = secondDB.QueryRowContext(c.Context(), `INSERT INTO change_log (changed) VALUES ('second') RETURNING id`).Scan(&id)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(id, tc.Equals, int64(1))
	c.Assert(first.Rollback(), tc.ErrorIsNil)
}

func (s *changeLogSuite) TestWaitingInsertCancellation(c *tc.C) {
	db := openChangeLog(c)
	first, err := db.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = first.Rollback() })
	_, err = first.ExecContext(c.Context(), `INSERT INTO change_log (changed) VALUES ('first')`)
	c.Assert(err, tc.ErrorIsNil)
	conn, err := db.Conn(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(conn.Close(), tc.ErrorIsNil) })
	var pid int
	c.Assert(conn.QueryRowContext(c.Context(), "SELECT pg_backend_pid()").Scan(&pid), tc.ErrorIsNil)
	ctx, cancel := context.WithCancel(c.Context())
	done := make(chan error, 1)
	c.Cleanup(func() {
		cancel()
		for range done {
		}
	})
	go func() {
		defer close(done)
		_, err := conn.ExecContext(ctx, `INSERT INTO change_log (changed) VALUES ('canceled')`)
		done <- err
	}()
	waitForAdvisoryLock(c, db, pid, done)
	cancel()
	err = <-done
	c.Assert(err, tc.NotNil)
	c.Check(database.IsErrRetryable(err), tc.IsFalse)
	for {
		var waiting bool
		err := db.QueryRowContext(c.Context(), `
SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid = ? AND locktype = 'advisory' AND NOT granted)
`, pid).Scan(&waiting)
		c.Assert(err, tc.ErrorIsNil)
		if !waiting {
			break
		}
	}
	c.Assert(first.Commit(), tc.ErrorIsNil)
	var count int
	c.Assert(db.QueryRowContext(c.Context(), `SELECT count(*) FROM change_log WHERE changed = 'canceled'`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 0)
}

func openChangeLog(c *tc.C) *sql.DB {
	db := pgtesting.Open(c)
	ddl, err := newTranslator().translatePatch(
		`CREATE TABLE change_log (id INTEGER PRIMARY KEY AUTOINCREMENT, changed TEXT NOT NULL);`)
	c.Assert(err, tc.ErrorIsNil)
	tokens, err := lex(ddl)
	c.Assert(err, tc.ErrorIsNil)
	statements, err := splitStatements(tokens, false)
	c.Assert(err, tc.ErrorIsNil)
	for _, stmt := range statements {
		if len(significant(stmt.body)) == 0 {
			continue
		}
		_, err := db.ExecContext(c.Context(), stmt.text())
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", stmt.text()))
	}
	return db
}

func waitForAdvisoryLock[T any](c *tc.C, db *sql.DB, pid int, done <-chan T) {
	for {
		select {
		case <-done:
			c.Fatal("insertion ended before waiting for the changelog lock")
		default:
		}
		var waiting bool
		err := db.QueryRowContext(c.Context(), `
SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid = ? AND locktype = 'advisory' AND NOT granted)
`, pid).Scan(&waiting)
		c.Assert(err, tc.ErrorIsNil)
		if waiting {
			return
		}
	}
}
