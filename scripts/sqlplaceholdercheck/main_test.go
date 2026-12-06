// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"testing"

	"github.com/juju/tc"
)

func TestCheckSQL(t *testing.T) {
	tc.Run(t, &checkerSuite{})
}

type checkerSuite struct{}

func (s *checkerSuite) TestPlaceholders(c *tc.C) {
	for _, test := range []struct {
		query string
		want  []string
	}{
		{"SELECT $1, $2, $1, $3", nil},
		{"SELECT ?, $1", []string{"anonymous SQL placeholder; use first-appearance-ordered $N"}},
		{"SELECT $2, $1, $2", []string{"first appearance of $2; expected $1", "first appearance of $1; expected $2"}},
		{"SELECT $1, $3, $3", []string{"first appearance of $3; expected $2"}},
		{"SELECT $0, $01", []string{"first appearance of $0; expected $1", "first appearance of $01; expected $2"}},
		{"SELECT '?', 'it''s $4', \"?\", `?`, [?], $1 -- ? $5\n/* ? $9 */", nil},
	} {
		c.Check(checkSQL(test.query), tc.DeepEquals, test.want, tc.Commentf("%s", test.query))
	}
}

func (s *checkerSuite) TestCallSites(c *tc.C) {
	source := []byte(`package fixture
import sa "github.com/canonical/sqlair"
func f(tx any, table string) {
    tx.ExecContext(ctx, "INSERT INTO thing VALUES (?, ?)", 1, 2)
    tx.Query("SELECT " + "$2, $1")
    helper(c, "SELECT $1, $1", 1)
    helper(c, "SELECT * FROM " + table + " WHERE id = ?", 1)
    query := "/* comment ? */ SELECT ?"
    tx.Query(query)
    changed := "SELECT ?"
    changed = "SELECT $1"
    tx.Query(changed)
    sa.Prepare("SELECT ?")
    // sqlplaceholdercheck:ignore deliberate SQLite ordering test
    tx.Query("SELECT $2, $1")
}
`)
	findings, err := checkFile("fixture.go", source)
	c.Assert(err, tc.ErrorIsNil)
	c.Assert(findings, tc.HasLen, 5)
	c.Check(findings[0], tc.Contains, "anonymous SQL placeholder")
	c.Check(findings[1], tc.Contains, "anonymous SQL placeholder")
	c.Check(findings[2], tc.Contains, "first appearance of $2")
	c.Check(findings[3], tc.Contains, "first appearance of $1")
	c.Check(findings[4], tc.Contains, "anonymous SQL placeholder")
}

func (s *checkerSuite) TestInvalidGo(c *tc.C) {
	_, err := checkFile("invalid.go", []byte("package"))
	c.Assert(err, tc.NotNil)
}
