// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// pgknownfailures sorts the failures of a PostgreSQL test run into known and
// new ones. It reads the output of "go test -json":
//
//	JUJU_TEST_DATABASE=postgresql go test -json ./domain/... |
//	    go run ./scripts/pgknownfailures
//
// The known causes are listed in causes.go. The command exits with status 1
// if a test failed for any other reason.
package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
)

func main() {
	results, err := readResults(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pgknownfailures:", err)
		os.Exit(2)
	}
	r := classify(results, knownCauses)
	r.write(os.Stdout)
	if len(r.unknown) > 0 {
		os.Exit(1)
	}
}

// report is the outcome of comparing a test run with the known causes.
type report struct {
	causes []cause
	// passed is the number of tests that passed.
	passed int
	// known maps the name of a cause to the tests that it made fail.
	known map[string][]testID
	// knownTests is the number of tests that failed only for known causes.
	knownTests int
	// unknown holds the tests that failed for another reason.
	unknown []unknownFailure
	// fixed holds the tests that a cause lists by name but that passed.
	fixed []string
	// stopped holds the packages that ended before all of their tests ran.
	stopped []string
}

// unknownFailure is a test failure that the known causes do not explain.
type unknownFailure struct {
	test testID
	// reason is the first unexplained database error, or empty if the test
	// did not log one.
	reason string
}

func classify(results *results, causes []cause) report {
	r := report{
		causes:  causes,
		passed:  len(results.passed),
		known:   make(map[string][]testID),
		stopped: results.stopped,
	}
	for _, failure := range results.failures {
		names, reason, ok := explain(failure, causes)
		if !ok {
			r.unknown = append(r.unknown, unknownFailure{test: failure.test, reason: reason})
			continue
		}
		r.knownTests++
		for _, name := range names {
			r.known[name] = append(r.known[name], failure.test)
		}
	}
	for _, cause := range causes {
		for _, test := range cause.tests {
			if results.passed[test] {
				r.fixed = append(r.fixed, test)
			}
		}
	}
	return r
}

// explain returns the names of the causes that together account for the
// failure. If they do not account for all of it, explain returns false and
// the first database error that is left over.
func explain(f failure, causes []cause) ([]string, string, bool) {
	names := make(map[string]struct{})
	for _, dbErr := range f.databaseErrors() {
		name, ok := matchPattern(dbErr, causes)
		if !ok {
			return nil, dbErr, false
		}
		names[name] = struct{}{}
	}
	for _, cause := range causes {
		if slices.Contains(cause.tests, f.test.String()) {
			names[cause.name] = struct{}{}
		}
	}
	if len(names) > 0 {
		return slices.Sorted(maps.Keys(names)), "", true
	}
	name, ok := matchPattern(f.output, causes)
	return []string{name}, "", ok
}

func matchPattern(text string, causes []cause) (string, bool) {
	for _, cause := range causes {
		for _, pattern := range cause.patterns {
			if pattern.MatchString(text) {
				return cause.name, true
			}
		}
	}
	return "", false
}

func (r report) write(w io.Writer) {
	fmt.Fprintf(w, "%d passed, %d failed for known causes, %d failed for new causes\n",
		r.passed, r.knownTests, len(r.unknown))

	if len(r.known) > 0 {
		fmt.Fprintf(w, "\nKnown causes (a test can have more than one):\n")
	}
	var unseen []string
	for _, cause := range r.causes {
		tests := r.known[cause.name]
		if len(tests) == 0 {
			unseen = append(unseen, cause.name)
			continue
		}
		fmt.Fprintf(w, "%6d  %s: %s\n", len(tests), cause.name, cause.fix)
	}
	if len(unseen) > 0 {
		fmt.Fprintf(w, "\nNot seen. If every package ran, remove them from causes.go:\n")
		for _, name := range unseen {
			fmt.Fprintf(w, "        %s\n", name)
		}
	}
	if len(r.fixed) > 0 {
		fmt.Fprintf(w, "\nPassed. Remove them from the test lists in causes.go:\n")
		for _, test := range r.fixed {
			fmt.Fprintf(w, "        %s\n", test)
		}
	}
	if len(r.stopped) > 0 {
		fmt.Fprintf(w, "\nStopped early, so some tests did not run:\n")
		for _, pkg := range r.stopped {
			fmt.Fprintf(w, "        %s\n", pkg)
		}
	}
	if len(r.unknown) > 0 {
		fmt.Fprintf(w, "\nNew failures:\n")
	}
	for _, failure := range r.unknown {
		fmt.Fprintf(w, "        %s\n", failure.test)
		reason := failure.reason
		if reason == "" {
			reason = "no database error was logged; see the test output"
		}
		for line := range strings.Lines(reason) {
			fmt.Fprintf(w, "            %s\n", strings.TrimRight(line, "\n"))
		}
	}
}
