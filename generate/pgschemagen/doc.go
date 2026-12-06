// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// pgschemagen translates assembled dqlite schema patches into checked-in
// PostgreSQL SQL. Unsupported forms fail before any output is written.
//
// The initial implementation supports typed tables, literal seed rows, plain
// and singleton expression indexes, simple partial indexes, table-level CHECK
// constraints, simple projection/join views, ADD COLUMN post-patches and
// table-level foreign keys whose target key already exists.
// Forward references, deferred foreign keys, complex views, triggers,
// mixed-case quoted identifiers and INTEGER PRIMARY KEY allocation remain
// unsupported; complete Juju schema generation is not yet available. The
// change_log allocator is translated separately to preserve commit order for
// automatically allocated IDs.
// Run with -check to compare contents and file sets without modifying the
// destination.
package main
