// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package main generates PostgreSQL schemas from Juju's dqlite schemas, for
// tests that run against PostgreSQL.
//
// The generator translates the complete controller and model patch lists,
// including Go-built triggers and registered post-patches, to PostgreSQL patch
// files. SQL patches keep their source filenames and numbering gaps. Triggers
// and post-patches continue the numbering after the last SQL patch.
//
// A form that the translator does not support is an error. SQL that it
// translates but that is still wrong for PostgreSQL is corrected by a
// hand-written override, which records why it exists and when it can be
// removed. Generation fails once an override no longer applies, or once the
// SQL that made it necessary is gone.
//
// Statement order is preserved. Referenced tables, matching keys, view sources
// and trigger functions must be defined before their consumers. An invalid
// order is an error, and is not repaired by moving statements.
//
// Run pgschemagen through go generate in github.com/juju/juju/domain/schema.
// See AGENTS.md in that directory for the override workflow.
package main
