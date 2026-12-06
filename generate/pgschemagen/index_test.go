// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"database/sql"
	"testing"

	"github.com/juju/tc"
	_ "github.com/mattn/go-sqlite3"

	"github.com/juju/juju/internal/database"
	pgtesting "github.com/juju/juju/internal/database/postgresql/testing"
	databasetesting "github.com/juju/juju/internal/database/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

const indexFixture = `
CREATE TABLE singleton (phase INT);
CREATE UNIQUE INDEX singleton_active ON singleton ((1)) WHERE phase < 2;
CREATE TABLE named (name TEXT);
CREATE UNIQUE INDEX named_nonempty ON named (name) WHERE name IS NOT NULL AND name != '';
CREATE TABLE active_user (name TEXT, removed BOOLEAN);
CREATE UNIQUE INDEX active_user_name ON active_user (name) WHERE removed IS FALSE;
CREATE TABLE migration (id INT, phase INT);
CREATE UNIQUE INDEX migration_active ON migration (id) WHERE phase NOT IN (7, 8, 10);
CREATE TABLE shared (address TEXT, controller_id INT);
CREATE UNIQUE INDEX shared_address ON shared (address) WHERE controller_id IS NULL;
CREATE TABLE selected (phase INT);
CREATE UNIQUE INDEX selected_phase ON selected ((1)) WHERE phase = 0;
`

type indexSuite struct {
	coretesting.BaseSuite
}

func TestIndexSuite(t *testing.T) {
	tc.Run(t, &indexSuite{})
}

func (s *indexSuite) TestSQLiteIndexes(c *tc.C) {
	db, err := sql.Open("sqlite3", "file::memory:")
	c.Assert(err, tc.ErrorIsNil)
	db.SetMaxOpenConns(1)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	checkIndexBehavior(c, db, indexFixture)
}

func (s *indexSuite) TestPostgreSQLIndexes(c *tc.C) {
	db := pgtesting.Open(c)
	translated, err := newTranslator().translatePatch(indexFixture)
	c.Assert(err, tc.ErrorIsNil)
	checkIndexBehavior(c, db, translated)
}

type dqliteIndexSuite struct {
	databasetesting.DqliteSuite
}

func TestDqliteIndexSuite(t *testing.T) {
	tc.Run(t, &dqliteIndexSuite{})
}

func (s *dqliteIndexSuite) TestIndexes(c *tc.C) {
	checkIndexBehavior(c, s.DB(), indexFixture)
}

func checkIndexBehavior(c *tc.C, db *sql.DB, ddl string) {
	tokens, err := lex(ddl)
	c.Assert(err, tc.ErrorIsNil)
	statements, err := splitStatements(tokens, false)
	c.Assert(err, tc.ErrorIsNil)
	for _, stmt := range statements {
		if len(significant(stmt.body)) == 0 {
			continue
		}
		_, err = db.ExecContext(c.Context(), stmt.text())
		c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", stmt.text()))
	}
	for _, test := range []struct {
		query     string
		duplicate bool
	}{
		{"INSERT INTO singleton VALUES (2), (NULL), (0)", false},
		{"INSERT INTO singleton VALUES (1)", true},
		{"UPDATE singleton SET phase = 3 WHERE phase = 0", false},
		{"INSERT INTO singleton VALUES (1)", false},
		{"INSERT INTO named VALUES (NULL), (NULL), (''), (''), ('x')", false},
		{"INSERT INTO named VALUES ('x')", true},
		{"UPDATE named SET name = '' WHERE name = 'x'", false},
		{"INSERT INTO named VALUES ('x')", false},
		{"INSERT INTO active_user VALUES ('a', TRUE), ('a', NULL), ('a', FALSE)", false},
		{"INSERT INTO active_user VALUES ('a', FALSE)", true},
		{"INSERT INTO migration VALUES (1, 7), (1, 8), (1, 10), (1, NULL), (1, 1)", false},
		{"INSERT INTO migration VALUES (1, 2)", true},
		{"INSERT INTO shared VALUES ('a', 1), ('a', 2), ('a', NULL)", false},
		{"INSERT INTO shared VALUES ('a', NULL)", true},
		{"INSERT INTO selected VALUES (NULL), (1), (0)", false},
		{"INSERT INTO selected VALUES (0)", true},
	} {
		_, err := db.ExecContext(c.Context(), test.query)
		if test.duplicate {
			c.Check(database.IsErrConstraintUnique(err), tc.IsTrue, tc.Commentf("%s: %v", test.query, err))
		} else {
			c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", test.query))
		}
	}
}
