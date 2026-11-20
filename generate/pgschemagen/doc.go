// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package main generates PostgreSQL schemas from Juju's dqlite schemas.
//
// The generator translates controller and model patches, including Go-built
// triggers, to PostgreSQL patch files. It applies hand-written override diffs
// and validates dependencies in source statement order. Referenced tables,
// matching keys, views and trigger functions must already exist; invalid order
// is an error, not repaired by relocating statements or constraints.
// SQL patches retain their source filenames and numbering gaps. Go-built
// triggers continue the numbering after the final SQL patch.
//
// Run pgschemagen through go generate in github.com/juju/juju/domain/schema.
// See github.com/juju/juju/core/database/schema for schema patch definitions.
package main
