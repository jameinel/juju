// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
)

// errorLogPrefix must match ErrorLogPrefix in
// internal/database/postgresql/testing. Importing that package would make
// this command depend on the whole test harness.
const errorLogPrefix = "PostgreSQL error: "

// continuation is the indentation that the testing package gives to every
// line of a log entry after the first.
const continuation = "        "

// expectedErrors matches the errors that working code provokes on purpose:
// constraint violations and transactions that are retried.
var expectedErrors = regexp.MustCompile(`\(SQLSTATE (23|40)...\)`)

// modulePath is left out of package paths in the report and in causes.go.
const modulePath = "github.com/juju/juju/"

// testID names a test. The name is empty for a failure of the package itself,
// such as a build failure.
type testID struct {
	pkg, name string
}

// String returns the package path inside the module and the test name, in the
// form used by [cause].
func (id testID) String() string {
	if id.name == "" {
		return id.pkg
	}
	return id.pkg + " " + id.name
}

// failure is a failed test and what it printed.
type failure struct {
	test   testID
	output string
}

// databaseErrors returns the failed statements that the test logged, each
// with its error on the first line. It leaves out expected errors.
func (f failure) databaseErrors() []string {
	var found []string
	inEntry := false
	for line := range strings.Lines(f.output) {
		if _, message, ok := strings.Cut(line, errorLogPrefix); ok {
			inEntry = !expectedErrors.MatchString(message)
			if inEntry {
				found = append(found, message)
			}
			continue
		}
		statement, ok := strings.CutPrefix(line, continuation)
		inEntry = inEntry && ok
		if inEntry {
			found[len(found)-1] += statement
		}
	}
	return found
}

// results is the outcome of a test run.
type results struct {
	// passed holds the tests that passed and have no subtests.
	passed map[string]bool
	// failures holds the innermost failed tests.
	failures []failure
	// stopped holds the packages that ended while a test was running.
	stopped []string
}

// event is a line of "go test -json" output. See "go doc test2json".
type event struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// readResults reads the output of "go test -json". It reports only the
// innermost failed tests, because a test also fails when its subtest does.
func readResults(r io.Reader) (*results, error) {
	var (
		order    []testID
		output   = make(map[testID]*strings.Builder)
		outcomes = make(map[testID]string)
	)
	reader := bufio.NewReader(r)
	for {
		line, err := reader.ReadBytes('\n')
		// Other lines, such as compiler messages, can be mixed in.
		var e event
		if json.Unmarshal(line, &e) == nil && e.Package != "" {
			id := testID{pkg: strings.TrimPrefix(e.Package, modulePath), name: e.Test}
			if output[id] == nil {
				output[id] = &strings.Builder{}
				order = append(order, id)
			}
			switch e.Action {
			case "output":
				output[id].WriteString(e.Output)
			case "pass", "skip":
				if outcomes[id] == "" {
					outcomes[id] = e.Action
				}
			case "fail":
				outcomes[id] = e.Action
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if len(order) == 0 {
		return nil, errors.New(`no test results; pass the output of "go test -json"`)
	}

	res := &results{passed: make(map[string]bool)}
	// hasSubtest holds the tests that contain other tests, and explained holds
	// those that failed because a test inside them did.
	hasSubtest := make(map[testID]bool)
	explained := make(map[testID]bool)
	// Go starts a test before its subtests, so the reverse order visits every
	// subtest first.
	for _, id := range slices.Backward(order) {
		if id.name == "" {
			continue
		}
		parent := testID{pkg: id.pkg}
		if i := strings.LastIndex(id.name, "/"); i >= 0 {
			parent.name = id.name[:i]
		}
		hasSubtest[parent] = true

		switch outcomes[id] {
		case "pass":
			if !hasSubtest[id] {
				res.passed[id.String()] = true
			}
			continue
		case "skip":
			continue
		case "":
			// The process ended while the test was running.
			if !slices.Contains(res.stopped, id.pkg) {
				res.stopped = append(res.stopped, id.pkg)
			}
		}
		explained[parent] = true
		explained[testID{pkg: id.pkg}] = true
		if !explained[id] {
			res.failures = append(res.failures, failure{test: id, output: output[id].String()})
		}
	}
	for _, id := range order {
		if id.name == "" && outcomes[id] == "fail" && !explained[id] {
			res.failures = append(res.failures, failure{test: id, output: output[id].String()})
		}
	}
	slices.SortStableFunc(res.failures, func(a, b failure) int {
		return strings.Compare(a.test.String(), b.test.String())
	})
	slices.Sort(res.stopped)
	return res, nil
}
