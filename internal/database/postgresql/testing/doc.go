// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package testing provides helpers for tests that use PostgreSQL.
//
// Tests opt in by setting JUJU_POSTGRESQL_TEST_URL. Each test works in its
// own schema named juju-test-<pid>-<n>[-<suffix>]. The prefix never collides
// with production schema names, and the hyphens exercise identifier quoting.
// A schema created by CreateSchema records the owning process and test in its
// comment.
//
// See github.com/juju/juju/internal/database/postgresql for the driver and
// github.com/juju/juju/internal/database/testing for shared database suites.
//
// # Schema cleanup
//
// When the test finishes, its schemas are dropped with CASCADE, removing
// whatever the test left in them. The test fails if the drop also removes
// objects outside its schemas, such as a view in another schema that reads
// one of its tables.
//
// A test run that panics or is killed leaves its schemas behind. The first
// OpenAdmin call in each process sweeps them: it drops every test schema
// whose process is no longer running, and every schema carrying this
// process's PID, which can only belong to an earlier process that had the
// same PID. The sweep relies on every test process using a database sharing
// one PID namespace, so they must all run on the same host.
package testing
