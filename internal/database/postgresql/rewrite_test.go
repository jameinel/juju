// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package postgresql

import (
	"testing"

	"github.com/juju/tc"

	coretesting "github.com/juju/juju/internal/testing"
)

type rewriteSuite struct {
	coretesting.BaseSuite
}

func TestRewriteSuite(t *testing.T) {
	tc.Run(t, &rewriteSuite{})
}

func (s *rewriteSuite) TestTimeZoneOption(c *tc.C) {
	cfg, err := parseConfig("postgres://user:password@localhost/database", WithTimeZoneUTC())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(cfg.RuntimeParams["timezone"], tc.Equals, "UTC")
}

func (s *rewriteSuite) TestRewrite(c *tc.C) {
	tests := []struct {
		name   string
		query  string
		expect string
	}{{
		name:   "empty in list",
		query:  "SELECT a FROM t WHERE a IN ()",
		expect: "SELECT a FROM t WHERE a = ANY ('{}')",
	}, {
		name:   "empty not in list with parameters",
		query:  "DELETE FROM t WHERE a = $1 AND b NOT IN ()",
		expect: "DELETE FROM t WHERE a = $1 AND b <> ALL ('{}')",
	}, {
		name:   "empty lists with whitespace",
		query:  "SELECT a FROM t WHERE a not\n  in( \n) AND b in()",
		expect: "SELECT a FROM t WHERE a <> ALL ('{}') AND b = ANY ('{}')",
	}, {
		name:   "nonempty list",
		query:  "SELECT a FROM t WHERE a NOT IN ($1, $2)",
		expect: "SELECT a FROM t WHERE a NOT IN ($1, $2)",
	}, {
		name:   "other empty parentheses",
		query:  `SELECT now(), count( ), login(), a_in (), "in" () FROM t`,
		expect: `SELECT now(), count( ), login(), a_in (), "in" () FROM t`,
	}, {
		name:   "quoted identifier before in",
		query:  `SELECT a FROM t WHERE "not" IN ()`,
		expect: `SELECT a FROM t WHERE "not" = ANY ('{}')`,
	}, {
		name:   "literals and comments",
		query:  "SELECT 'a IN ()', \"IN ()\" -- NOT IN ()\n, $1 /* IN () */",
		expect: "SELECT 'a IN ()', \"IN ()\" -- NOT IN ()\n, $1 /* IN () */",
	}, {
		name:   "nested comment and dollar quoted string",
		query:  "SELECT /* IN () /* NOT IN () */ */ $tag$ IN () $tag$, $1",
		expect: "SELECT /* IN () /* NOT IN () */ */ $tag$ IN () $tag$, $1",
	}, {
		name:   "json operators and numbered parameters",
		query:  "SELECT data ? $1, data ?| $2, data ?& $3 FROM t",
		expect: "SELECT data ? $1, data ?| $2, data ?& $3 FROM t",
	}}

	for _, test := range tests {
		c.Logf("test: %s", test.name)
		c.Check(rewrite(test.query), tc.Equals, test.expect)
	}
}
