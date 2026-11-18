// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package dialect describes the SQL dialects of Juju's database backends.
//
// Dialect definitions provide schema bookkeeping SQL and schema-change
// initialisation for SQLite/dqlite and PostgreSQL. The package has no
// dependencies.
//
// See github.com/juju/juju/core/database/schema for schema management and
// github.com/juju/juju/internal/database/testing for database test suites.
package dialect
