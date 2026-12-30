// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

//go:build dqlite && linux

package schema

import (
	"database/sql"
	"testing"

	"github.com/juju/tc"

	databasetesting "github.com/juju/juju/internal/database/testing"
)

type nullableBooleanDqliteSuite struct {
	databasetesting.DqliteSuite
}

func TestNullableBooleanDqliteSuite(t *testing.T) {
	tc.Run(t, &nullableBooleanDqliteSuite{})
}

func (s *nullableBooleanDqliteSuite) TestNullableBooleanResults(c *tc.C) {
	_, err := s.DB().ExecContext(c.Context(), `CREATE TABLE nullable_boolean (id INT, value BOOLEAN)`)
	c.Assert(err, tc.ErrorIsNil)
	_, err = s.DB().ExecContext(c.Context(), `
INSERT INTO nullable_boolean (id, value) VALUES (1, NULL), (2, FALSE), (3, TRUE)`)
	c.Assert(err, tc.ErrorIsNil)

	for _, test := range []struct {
		id       int
		expected any
		nullable sql.NullBool
	}{
		{1, nil, sql.NullBool{}},
		{2, false, sql.NullBool{Bool: false, Valid: true}},
		{3, true, sql.NullBool{Bool: true, Valid: true}},
	} {
		var result any
		var nullable sql.NullBool
		err = s.DB().QueryRowContext(c.Context(),
			`SELECT value, value FROM nullable_boolean WHERE id = $1`, test.id,
		).Scan(&result, &nullable)
		c.Assert(err, tc.ErrorIsNil)
		c.Check(result, tc.Equals, test.expected)
		c.Check(nullable, tc.DeepEquals, test.nullable)
	}
}
