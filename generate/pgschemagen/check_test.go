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

const checkFixture = `
CREATE TABLE names (
    "key" TEXT, CONSTRAINT chk_key_empty CHECK ("key" != '')
);
CREATE TABLE charm (
    source_id INT, architecture_id INT,
    CHECK (((source_id = 0 OR source_id = 1) AND architecture_id >= 0)
        OR (source_id = 2 AND architecture_id IS NULL))
);
CREATE TABLE secret (
    owner TEXT, migrated BOOLEAN,
    CHECK ((owner IS NOT NULL AND owner != '') OR migrated)
);
CREATE TABLE storage (
    obliterate BOOLEAN, life_id INT,
    CHECK (obliterate IS NULL OR life_id <> 0)
);
CREATE TABLE precedence (
    a INT, b INT, c INT, CHECK (a = 1 OR b = 1 AND c = 1)
);
CREATE TABLE switches (b BOOLEAN, CHECK (b = 0 OR b IS NULL));
`

type checkSuite struct {
	coretesting.BaseSuite
}

func TestCheckSuite(t *testing.T) {
	tc.Run(t, &checkSuite{})
}

func (s *checkSuite) TestSQLiteChecks(c *tc.C) {
	db, err := sql.Open("sqlite3", "file::memory:")
	c.Assert(err, tc.ErrorIsNil)
	db.SetMaxOpenConns(1)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	checkConstraintBehavior(c, db, checkFixture)
}

func (s *checkSuite) TestPostgreSQLChecks(c *tc.C) {
	db := pgtesting.Open(c)
	translated, err := newTranslator().translatePatch(checkFixture)
	c.Assert(err, tc.ErrorIsNil)
	checkConstraintBehavior(c, db, translated)
}

type dqliteCheckSuite struct {
	databasetesting.DqliteSuite
}

func TestDqliteCheckSuite(t *testing.T) {
	tc.Run(t, &dqliteCheckSuite{})
}

func (s *dqliteCheckSuite) TestChecks(c *tc.C) {
	checkConstraintBehavior(c, s.DB(), checkFixture)
}

func checkConstraintBehavior(c *tc.C, db *sql.DB, ddl string) {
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
		query    string
		rejected bool
	}{
		{`INSERT INTO names VALUES ('valid'), (NULL)`, false},
		{`INSERT INTO names VALUES ('')`, true},
		{`UPDATE names SET "key" = '' WHERE "key" = 'valid'`, true},
		{`INSERT INTO charm VALUES (0, 0), (1, 2), (2, NULL)`, false},
		{`INSERT INTO charm VALUES (0, -1)`, true},
		{`INSERT INTO charm VALUES (2, 0)`, true},
		{`INSERT INTO charm VALUES (0, NULL), (NULL, 0)`, false},
		{`INSERT INTO secret VALUES ('owner', FALSE), (NULL, TRUE), ('', TRUE)`, false},
		{`INSERT INTO secret VALUES (NULL, FALSE)`, true},
		{`INSERT INTO secret VALUES ('', FALSE)`, true},
		{`INSERT INTO secret VALUES ('', NULL)`, false},
		{`INSERT INTO storage VALUES (NULL, 0), (FALSE, 1), (TRUE, NULL)`, false},
		{`INSERT INTO storage VALUES (FALSE, 0)`, true},
		{`INSERT INTO precedence VALUES (1, 0, 0), (0, 1, 1), (NULL, 0, 0)`, false},
		{`INSERT INTO precedence VALUES (0, 1, 0)`, true},
		{`INSERT INTO precedence VALUES (0, NULL, 0)`, true},
		{`INSERT INTO switches VALUES (FALSE), (NULL)`, false},
		{`INSERT INTO switches VALUES (TRUE)`, true},
	} {
		_, err := db.ExecContext(c.Context(), test.query)
		if test.rejected {
			c.Check(database.IsErrConstraintCheck(err), tc.IsTrue, tc.Commentf("%s: %v", test.query, err))
		} else {
			c.Assert(err, tc.ErrorIsNil, tc.Commentf("%s", test.query))
		}
	}
}
