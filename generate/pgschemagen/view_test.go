// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"database/sql"
	"testing"

	"github.com/juju/tc"
	_ "github.com/mattn/go-sqlite3"

	coreschema "github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/core/version"
	"github.com/juju/juju/domain/schema"
	pgtesting "github.com/juju/juju/internal/database/postgresql/testing"
	databasetesting "github.com/juju/juju/internal/database/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

const viewFixture = `
CREATE TABLE metadata (id TEXT NOT NULL PRIMARY KEY, hash TEXT NOT NULL);
CREATE TABLE metadata_path (id TEXT NOT NULL, hash TEXT NOT NULL, path TEXT NOT NULL);
CREATE VIEW v_metadata AS SELECT m.id, m.hash, p.path AS name
FROM metadata AS m LEFT JOIN metadata_path AS p ON m.id = p.id AND m.hash = p.hash;
CREATE VIEW v_chained AS SELECT v_metadata.id, v_metadata.name FROM v_metadata;
CREATE VIEW v_inner AS SELECT m.id, p.path FROM metadata AS m
JOIN metadata_path AS p ON m.id = p.id AND m.hash = p.hash;
`

type viewSuite struct {
	coretesting.BaseSuite
}

func TestViewSuite(t *testing.T) {
	tc.Run(t, &viewSuite{})
}

func (s *viewSuite) TestSQLiteViews(c *tc.C) {
	db, err := sql.Open("sqlite3", "file::memory:")
	c.Assert(err, tc.ErrorIsNil)
	db.SetMaxOpenConns(1)
	c.Cleanup(func() { c.Check(db.Close(), tc.ErrorIsNil) })
	checkViewBehavior(c, db, viewFixture)
	checkObjectStoreView(c, db, objectStoreSource(c))
}

func (s *viewSuite) TestPostgreSQLViews(c *tc.C) {
	db := pgtesting.Open(c)
	translated, err := newTranslator().translatePatch(viewFixture)
	c.Assert(err, tc.ErrorIsNil)
	checkViewBehavior(c, db, translated)
	translated, err = newTranslator().translatePatch(objectStoreSource(c))
	c.Assert(err, tc.ErrorIsNil)
	checkObjectStoreView(c, db, translated)
}

type dqliteViewSuite struct {
	databasetesting.DqliteSuite
}

func TestDqliteViewSuite(t *testing.T) {
	tc.Run(t, &dqliteViewSuite{})
}

func (s *dqliteViewSuite) TestViews(c *tc.C) {
	checkViewBehavior(c, s.DB(), viewFixture)
	checkObjectStoreView(c, s.DB(), objectStoreSource(c))
}

func checkViewBehavior(c *tc.C, db *sql.DB, ddl string) {
	applyViewFixture(c, db, ddl)
	_, err := db.ExecContext(c.Context(), `INSERT INTO metadata VALUES ('a', 'ha'), ('b', 'hb')`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = db.ExecContext(c.Context(), `INSERT INTO metadata_path VALUES
('a', 'ha', 'one'), ('a', 'ha', 'two'), ('a', 'wrong', 'excluded')`)
	c.Assert(err, tc.ErrorIsNil)
	rows, err := db.QueryContext(c.Context(), `SELECT id, COALESCE(name, '<none>') FROM v_chained ORDER BY id, name`)
	c.Assert(err, tc.ErrorIsNil)
	defer rows.Close()
	var got [][2]string
	for rows.Next() {
		var row [2]string
		c.Assert(rows.Scan(&row[0], &row[1]), tc.ErrorIsNil)
		got = append(got, row)
	}
	c.Assert(rows.Err(), tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, [][2]string{{"a", "one"}, {"a", "two"}, {"b", "<none>"}})
	c.Assert(rows.Close(), tc.ErrorIsNil)
	var count int
	c.Assert(db.QueryRowContext(c.Context(), `SELECT COUNT(*) FROM v_inner`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 2)
	_, err = db.ExecContext(c.Context(), `UPDATE metadata_path SET hash = 'ha' WHERE path = 'excluded'`)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(db.QueryRowContext(c.Context(), `SELECT COUNT(*) FROM v_inner`).Scan(&count), tc.ErrorIsNil)
	c.Check(count, tc.Equals, 3)
}

func objectStoreSource(c *tc.C) string {
	for _, source := range schema.ModelPatchSourcesForVersion(version.Current) {
		if source.Name == "dqlite/model/sql/0060-objectstore-metadata.sql" {
			return coreschema.Stmt(source.Patch)
		}
	}
	c.Fatal("object store schema source not found")
	return ""
}

func checkObjectStoreView(c *tc.C, db *sql.DB, ddl string) {
	applyViewFixture(c, db, ddl)
	_, err := db.ExecContext(c.Context(), `INSERT INTO object_store_metadata
VALUES ('a', 'hash256-a', 'hash384-a', 1), ('b', 'hash256-b', 'hash384-b', 2)`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = db.ExecContext(c.Context(), `INSERT INTO object_store_metadata_path VALUES ('p', 'a')`)
	c.Assert(err, tc.ErrorIsNil)
	var path sql.NullString
	c.Assert(db.QueryRowContext(c.Context(), `SELECT path FROM v_object_store_metadata WHERE uuid = 'a'`).Scan(&path), tc.ErrorIsNil)
	c.Check(path, tc.DeepEquals, sql.NullString{String: "p", Valid: true})
	c.Assert(db.QueryRowContext(c.Context(), `SELECT path FROM v_object_store_metadata WHERE uuid = 'b'`).Scan(&path), tc.ErrorIsNil)
	c.Check(path, tc.DeepEquals, sql.NullString{})
}

func applyViewFixture(c *tc.C, db *sql.DB, ddl string) {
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
}
