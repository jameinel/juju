// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/canonical/sqlair"
	"github.com/juju/tc"
	"github.com/mattn/go-sqlite3"

	"github.com/juju/juju/core/database/dialect"
	coreschema "github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/internal/database/drivererrors"
	pgtesting "github.com/juju/juju/internal/database/postgresql/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

// postgresqlSuite compares the generated PostgreSQL schemas with the dqlite
// schemas they come from. It runs only when PostgreSQL is selected.
type postgresqlSuite struct {
	coretesting.BaseSuite
}

func TestPostgreSQLSuite(t *testing.T) {
	tc.Run(t, &postgresqlSuite{})
}

func (s *postgresqlSuite) TestController(c *tc.C) {
	db := s.compareSchema(c, ControllerDDLForDialect)
	s.checkChangeLog(c, db)
	s.checkChangeLogCommitOrder(c, db)
	s.checkImmutableSecretBackend(c, db)
}

func (s *postgresqlSuite) TestModel(c *tc.C) {
	db := s.compareSchema(c, ModelDDLForDialect)
	s.checkSequenceTrigger(c, db)
	s.checkConstraintOrder(c, db)
}

// compareSchema applies both schemas, compares their objects and seed data, and
// returns the PostgreSQL database.
func (s *postgresqlSuite) compareSchema(
	c *tc.C, ddlForDialect func(dialect.Dialect) (*coreschema.Schema, error),
) *sql.DB {
	pg := pgtesting.Open(c)
	sq, err := sql.Open("sqlite3", "file:"+c.MkDir()+"/schema.db?_foreign_keys=1")
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { c.Check(sq.Close(), tc.ErrorIsNil) })

	started := time.Now().UTC().Truncate(time.Second)
	var lens []int
	for _, backend := range []struct {
		db      *sql.DB
		dialect dialect.Dialect
	}{{sq, dialect.SQLite}, {pg, dialect.PostgreSQL}} {
		ddl, err := ddlForDialect(backend.dialect)
		c.Assert(err, tc.ErrorIsNil)
		_, err = ddl.Ensure(c.Context(), schemaTestRunner{backend.db})
		c.Assert(err, tc.ErrorIsNil)
		lens = append(lens, ddl.Len())
	}
	c.Check(lens[1], tc.Equals, lens[0])

	tables := s.compareNames(c, sq, pg, "table",
		`SELECT tablename FROM pg_tables WHERE schemaname = current_schema()`)
	views := s.compareNames(c, sq, pg, "view",
		`SELECT viewname FROM pg_views WHERE schemaname = current_schema()`)
	s.compareNames(c, sq, pg, "index", `
SELECT c.relname FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relkind = 'i'
AND NOT EXISTS (
    SELECT 1 FROM pg_constraint k WHERE k.conindid = c.oid AND k.contype IN ('p', 'u', 'x')
)`)
	s.compareNames(c, sq, pg, "trigger", `
SELECT t.tgname FROM pg_trigger t
JOIN pg_class c ON c.oid = t.tgrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND NOT t.tgisinternal`,
		// PostgreSQL needs this trigger to assign change log IDs in commit
		// order. SQLite has a single writer.
		"trg_change_log_serialise")

	for _, table := range tables {
		s.compareForeignKeys(c, sq, pg, table)
		if table == "schema" {
			// The recorded hashes are of different patches.
			continue
		}
		query := fmt.Sprintf(`SELECT * FROM "%s"`, table)
		c.Check(schemaRows(c, pg, query, started), tc.DeepEquals, schemaRows(c, sq, query, started),
			tc.Commentf("table %s", table))
	}
	for _, view := range views {
		// PostgreSQL validates a view when it is created, but SQLite does not.
		schemaRows(c, sq, fmt.Sprintf(`SELECT * FROM "%s" LIMIT 0`, view), started)
	}
	return pg
}

// compareNames checks that both databases have the same objects of a kind, and
// returns their names. Identifiers longer than PostgreSQL's limit are shortened
// by the generator, so names that differ only for that reason are ignored.
func (s *postgresqlSuite) compareNames(
	c *tc.C, sq, pg *sql.DB, kind, pgQuery string, pgOnly ...string,
) []string {
	const maxPostgreSQLIdentifier = 63
	sqNames := queryStrings(c, sq,
		`SELECT name FROM sqlite_master WHERE type = $1 AND name NOT LIKE 'sqlite_%'`, kind)
	pgNames := queryStrings(c, pg, pgQuery)
	c.Check(len(pgNames), tc.Equals, len(sqNames)+len(pgOnly), tc.Commentf("%s", kind))

	pgNames = slices.DeleteFunc(pgNames, func(name string) bool {
		return len(name) == maxPostgreSQLIdentifier || slices.Contains(pgOnly, name)
	})
	want := slices.DeleteFunc(slices.Clone(sqNames), func(name string) bool {
		return len(name) >= maxPostgreSQLIdentifier
	})
	slices.Sort(pgNames)
	slices.Sort(want)
	c.Check(pgNames, tc.DeepEquals, want, tc.Commentf("%s", kind))
	return sqNames
}

func (s *postgresqlSuite) compareForeignKeys(c *tc.C, sq, pg *sql.DB, table string) {
	// Compare the columns and targets, because SQLite does not report names.
	sqKeys := queryStrings(c, sq, `
SELECT "from" || ' -> ' || "table" || '.' || COALESCE("to", '') FROM pragma_foreign_key_list($1)`, table)
	pgKeys := queryStrings(c, pg, `
SELECT a.attname || ' -> ' || r.relname || '.' || ra.attname
FROM pg_constraint k
JOIN pg_class t ON t.oid = k.conrelid
JOIN pg_namespace n ON n.oid = t.relnamespace
JOIN pg_class r ON r.oid = k.confrelid
CROSS JOIN LATERAL unnest(k.conkey, k.confkey) AS cols(col, ref)
JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = cols.col
JOIN pg_attribute ra ON ra.attrelid = r.oid AND ra.attnum = cols.ref
WHERE k.contype = 'f' AND n.nspname = current_schema() AND t.relname = $1`, table)
	slices.Sort(sqKeys)
	slices.Sort(pgKeys)
	c.Check(pgKeys, tc.DeepEquals, sqKeys, tc.Commentf("foreign keys of %s", table))
}

func (s *postgresqlSuite) checkChangeLog(c *tc.C, db *sql.DB) {
	for _, query := range []string{
		`INSERT INTO controller_config ("key", value) VALUES ('schemagen', 'a')`,
		`UPDATE controller_config SET value = 'b' WHERE "key" = 'schemagen'`,
		`DELETE FROM controller_config WHERE "key" = 'schemagen'`,
	} {
		_, err := db.ExecContext(c.Context(), query)
		c.Assert(err, tc.ErrorIsNil)
	}
	edits := queryStrings(c, db, `
SELECT edit_type_id FROM change_log
WHERE namespace_id = (SELECT id FROM change_log_namespace WHERE namespace = 'controller_config')
AND changed = 'schemagen' ORDER BY id`)
	c.Check(edits, tc.DeepEquals, []string{"1", "2", "4"})
}

// checkImmutableSecretBackend checks the translation of RAISE in a trigger with
// a condition.
func (s *postgresqlSuite) checkImmutableSecretBackend(c *tc.C, db *sql.DB) {
	_, err := db.ExecContext(c.Context(), `
INSERT INTO secret_backend (uuid, name, backend_type_id, origin_id)
VALUES ('built-in', 'internal', 0, 0), ('custom', 'custom', 2, 1)`)
	c.Assert(err, tc.ErrorIsNil)
	for _, test := range []struct {
		query   string
		allowed bool
	}{
		{`UPDATE secret_backend SET name = 'changed' WHERE uuid = 'built-in'`, false},
		{`DELETE FROM secret_backend WHERE uuid = 'built-in'`, false},
		{`UPDATE secret_backend SET name = 'changed' WHERE uuid = 'custom'`, true},
		{`DELETE FROM secret_backend WHERE uuid = 'custom'`, true},
	} {
		result, err := db.ExecContext(c.Context(), test.query)
		if !test.allowed {
			c.Check(isTriggerError(err), tc.IsTrue, tc.Commentf("%s: %v", test.query, err))
			continue
		}
		c.Assert(err, tc.ErrorIsNil)
		changed, err := result.RowsAffected()
		c.Assert(err, tc.ErrorIsNil)
		c.Check(changed, tc.Equals, int64(1), tc.Commentf("%s", test.query))
	}
}

func (s *postgresqlSuite) checkSequenceTrigger(c *tc.C, db *sql.DB) {
	_, err := db.ExecContext(c.Context(), `INSERT INTO sequence (namespace, value) VALUES ('test', 1)`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = db.ExecContext(c.Context(), `UPDATE sequence SET value = 2 WHERE namespace = 'test'`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = db.ExecContext(c.Context(), `UPDATE sequence SET value = 1 WHERE namespace = 'test'`)
	c.Check(isTriggerError(err), tc.IsTrue, tc.Commentf("%v", err))
}

// checkConstraintOrder checks that the rowid columns added by an override keep
// insertion order, as SQLite's implicit rowid does.
func (s *postgresqlSuite) checkConstraintOrder(c *tc.C, db *sql.DB) {
	_, err := db.ExecContext(c.Context(), `INSERT INTO "constraint" (uuid) VALUES ('test')`)
	c.Assert(err, tc.ErrorIsNil)
	names := []string{"z", "a", "m"}
	for _, name := range names {
		for _, query := range []string{
			`INSERT INTO space (uuid, name) VALUES ($1, $1)`,
			`INSERT INTO constraint_space (constraint_uuid, space, "exclude") VALUES ('test', $1, FALSE)`,
			`INSERT INTO constraint_tag (constraint_uuid, tag) VALUES ('test', $1)`,
			`INSERT INTO constraint_zone (constraint_uuid, zone) VALUES ('test', $1)`,
		} {
			_, err := db.ExecContext(c.Context(), query, name)
			c.Assert(err, tc.ErrorIsNil)
		}
	}
	for _, column := range []string{"space", "tag", "zone"} {
		got := queryStrings(c, db, fmt.Sprintf(`SELECT %s FROM constraint_%s ORDER BY rowid`, column, column))
		c.Check(got, tc.DeepEquals, names, tc.Commentf("%s", column))
	}
}

// checkChangeLogCommitOrder checks that a change log ID is not assigned while
// an earlier one is uncommitted. The change stream would otherwise read past
// the earlier change and never see it.
func (s *postgresqlSuite) checkChangeLogCommitOrder(c *tc.C, db *sql.DB) {
	insert := `INSERT INTO change_log (edit_type_id, namespace_id, changed)
VALUES (1, (SELECT MIN(id) FROM change_log_namespace), $1) RETURNING id`
	first, err := db.BeginTx(c.Context(), nil)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = first.Rollback() }()
	var firstID int64
	c.Assert(first.QueryRowContext(c.Context(), insert, "first").Scan(&firstID), tc.ErrorIsNil)

	ctx, cancel := context.WithCancel(c.Context())
	defer cancel()
	second, err := db.BeginTx(ctx, nil)
	c.Assert(err, tc.ErrorIsNil)
	defer func() { _ = second.Rollback() }()
	var pid int
	c.Assert(second.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid), tc.ErrorIsNil)
	var (
		done      = make(chan struct{})
		secondID  int64
		insertErr error
	)
	go func() {
		defer close(done)
		insertErr = second.QueryRowContext(ctx, insert, "second").Scan(&secondID)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for waiting := false; !waiting; {
		select {
		case <-done:
			c.Fatalf("second insert finished before the first committed: %v", insertErr)
		case <-c.Context().Done():
			c.Fatal(c.Context().Err())
		case <-time.After(10 * time.Millisecond):
		}
		err := db.QueryRowContext(c.Context(), `SELECT EXISTS (
SELECT 1 FROM pg_locks WHERE pid = $1 AND locktype = 'advisory' AND NOT granted)`, pid).Scan(&waiting)
		c.Assert(err, tc.ErrorIsNil)
	}
	c.Assert(first.Commit(), tc.ErrorIsNil)
	<-done
	c.Assert(insertErr, tc.ErrorIsNil)
	c.Check(secondID > firstID, tc.IsTrue)
	c.Assert(second.Commit(), tc.ErrorIsNil)
}

// isTriggerError reports whether a trigger rejected a statement.
func isTriggerError(err error) bool {
	return drivererrors.IsExtendedErrorCode(err, sqlite3.ErrConstraintTrigger)
}

// queryStrings returns the values of a single-column query.
func queryStrings(c *tc.C, db *sql.DB, query string, args ...any) []string {
	rows, err := db.QueryContext(c.Context(), query, args...)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", query))
	defer func() { _ = rows.Close() }()
	var values []string
	for rows.Next() {
		var value string
		c.Assert(rows.Scan(&value), tc.ErrorIsNil)
		values = append(values, value)
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	return values
}

// schemaRows returns the sorted rows of a query in a form that is comparable
// between databases.
func schemaRows(c *tc.C, db *sql.DB, query string, started time.Time) []string {
	rows, err := db.QueryContext(c.Context(), query)
	c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", query))
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	c.Assert(err, tc.ErrorIsNil)
	var result []string
	for rows.Next() {
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range values {
			dest[i] = &values[i]
		}
		c.Assert(rows.Scan(dest...), tc.ErrorIsNil)
		for i, value := range values {
			switch v := value.(type) {
			case []byte:
				values[i] = string(v)
			case time.Time:
				// Some seed timestamps are the time the schema was applied,
				// and others are fixed.
				if v.Before(started) || v.After(time.Now()) {
					values[i] = v.UTC().Format(time.RFC3339Nano)
				} else {
					values[i] = "<current time>"
				}
			}
		}
		result = append(result, fmt.Sprintf("%#v", values))
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	slices.Sort(result)
	return result
}

type schemaTestRunner struct {
	db *sql.DB
}

func (r schemaTestRunner) StdTxn(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (schemaTestRunner) Txn(context.Context, func(context.Context, *sqlair.TX) error) error {
	return fmt.Errorf("schema tests only use StdTxn")
}

func (schemaTestRunner) Dying() <-chan struct{} {
	return nil
}
