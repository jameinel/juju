// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package testing supplies isolated PostgreSQL databases to tests, each in its
// own schema of the database that testconfig selects. It drops the schemas
// after each test, including those of earlier test processes that died.
package testing
