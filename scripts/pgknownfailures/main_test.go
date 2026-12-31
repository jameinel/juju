// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/juju/tc"
)

type knownFailuresSuite struct{}

func TestKnownFailuresSuite(t *testing.T) {
	tc.Run(t, &knownFailuresSuite{})
}

var testCauses = []cause{
	{name: "unquoted-user", patterns: patterns(`syntax error at or near "user"`)},
	{name: "ignored-constraint", patterns: patterns(`current transaction is aborted`)},
	{name: "time-precision", tests: []string{
		"pkg TestListed", "pkg TestListedKnownError", "pkg TestListedNewError", "pkg TestListedFixed",
	}},
}

// run is "go test -json" output that a test builds one event at a time.
type run struct {
	bytes.Buffer
}

func (r *run) add(c *tc.C, action, test, output string) {
	line, err := json.Marshal(event{Action: action, Package: "pkg", Test: test, Output: output})
	c.Assert(err, tc.ErrorIsNil)
	r.Write(append(line, '\n'))
}

func (r *run) classify(c *tc.C) report {
	results, err := readResults(r)
	c.Assert(err, tc.ErrorIsNil)
	return classify(results, testCauses)
}

func (s *knownFailuresSuite) TestEveryDatabaseErrorMustBeKnown(c *tc.C) {
	var r run
	r.add(c, "run", "TestKnown", "")
	r.add(c, "output", "TestKnown", "    tracer.go:1: PostgreSQL error: syntax error at or near \"user\"\n")
	r.add(c, "output", "TestKnown", "        SELECT * FROM user\n")
	r.add(c, "fail", "TestKnown", "")
	r.add(c, "run", "TestMixed", "")
	r.add(c, "output", "TestMixed", "    tracer.go:1: PostgreSQL error: syntax error at or near \"user\"\n")
	r.add(c, "output", "TestMixed", "    tracer.go:1: PostgreSQL error: no such column\n")
	r.add(c, "output", "TestMixed", "        SELECT foo\n")
	r.add(c, "output", "TestMixed", "    mixed_test.go:1: not part of the statement\n")
	r.add(c, "fail", "TestMixed", "")
	r.add(c, "fail", "", "")

	report := r.classify(c)
	c.Check(report.known, tc.DeepEquals, map[string][]testID{
		"unquoted-user": {{pkg: "pkg", name: "TestKnown"}},
	})
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{{
		test:   testID{pkg: "pkg", name: "TestMixed"},
		reason: "no such column\nSELECT foo\n",
	}})
}

// TestExpectedErrorsDoNotExplainFailure checks that the test output is used
// when the only database errors are ones that working code also provokes.
func (s *knownFailuresSuite) TestExpectedErrorsDoNotExplainFailure(c *tc.C) {
	const duplicate = "    tracer.go:1: PostgreSQL error: duplicate key (SQLSTATE 23505)\n"
	var r run
	r.add(c, "output", "TestAborted", duplicate)
	r.add(c, "output", "TestAborted", "    a_test.go:1: current transaction is aborted\n")
	r.add(c, "fail", "TestAborted", "")
	r.add(c, "output", "TestWrongResult", duplicate)
	r.add(c, "output", "TestWrongResult", "    a_test.go:1: 1 != 2\n")
	r.add(c, "fail", "TestWrongResult", "")

	report := r.classify(c)
	c.Check(report.known, tc.DeepEquals, map[string][]testID{
		"ignored-constraint": {{pkg: "pkg", name: "TestAborted"}},
	})
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{{
		test: testID{pkg: "pkg", name: "TestWrongResult"},
	}})
}

func (s *knownFailuresSuite) TestReportsInnermostFailure(c *tc.C) {
	var r run
	for _, test := range []string{"TestA", "TestA/One", "TestA/Two", "TestB", "TestB/One"} {
		r.add(c, "run", test, "")
	}
	r.add(c, "pass", "TestA/One", "")
	r.add(c, "fail", "TestA/Two", "")
	r.add(c, "fail", "TestA", "")
	r.add(c, "pass", "TestB/One", "")
	// TestB failed after its subtest passed.
	r.add(c, "fail", "TestB", "")
	r.add(c, "fail", "", "")

	report := r.classify(c)
	c.Check(report.passed, tc.Equals, 2)
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{
		{test: testID{pkg: "pkg", name: "TestA/Two"}},
		{test: testID{pkg: "pkg", name: "TestB"}},
	})
}

// TestListedTest checks that listing a test by name does not hide a new
// database error, and that the report says when a listed test passes.
func (s *knownFailuresSuite) TestListedTest(c *tc.C) {
	var r run
	r.add(c, "output", "TestListed", "    a_test.go:1: 1 != 2\n")
	r.add(c, "fail", "TestListed", "")
	// A worker in the background can log a known error in any test.
	r.add(c, "output", "TestListedKnownError", "    tracer.go:1: PostgreSQL error: syntax error at or near \"user\"\n")
	r.add(c, "fail", "TestListedKnownError", "")
	r.add(c, "output", "TestListedNewError", "    tracer.go:1: PostgreSQL error: no such column\n")
	r.add(c, "fail", "TestListedNewError", "")
	r.add(c, "pass", "TestListedFixed", "")

	report := r.classify(c)
	c.Check(report.known, tc.DeepEquals, map[string][]testID{
		"time-precision": {{pkg: "pkg", name: "TestListed"}, {pkg: "pkg", name: "TestListedKnownError"}},
		"unquoted-user":  {{pkg: "pkg", name: "TestListedKnownError"}},
	})
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{{
		test:   testID{pkg: "pkg", name: "TestListedNewError"},
		reason: "no such column\n",
	}})
	c.Check(report.fixed, tc.DeepEquals, []string{"pkg TestListedFixed"})
}

func (s *knownFailuresSuite) TestReportsUnfinishedTest(c *tc.C) {
	var r run
	r.add(c, "run", "TestHangs", "")
	r.add(c, "output", "TestHangs", "panic: test timed out after 5m0s\n")
	r.add(c, "fail", "", "")

	report := r.classify(c)
	c.Check(report.stopped, tc.DeepEquals, []string{"pkg"})
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{{
		test: testID{pkg: "pkg", name: "TestHangs"},
	}})
}

func (s *knownFailuresSuite) TestReportsPackageFailure(c *tc.C) {
	var r run
	r.add(c, "output", "", "FAIL pkg [build failed]\n")
	r.add(c, "fail", "", "")

	report := r.classify(c)
	c.Check(report.unknown, tc.DeepEquals, []unknownFailure{{test: testID{pkg: "pkg"}}})
}
