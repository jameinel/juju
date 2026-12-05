// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package postgresql provides a database/sql driver for PostgreSQL that
// uses the numbered placeholders shared by sqlair and raw database/sql queries.
//
// The driver wraps the pgx v5 stdlib driver and rewrites empty membership lists.
package postgresql
