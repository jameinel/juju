// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package main generates PostgreSQL schemas from Juju's dqlite schemas.
//
// The generator translates controller and model patches, including Go-built
// triggers, to PostgreSQL patch files. It applies hand-written override diffs
// and orders statements so foreign key targets and view sources exist before
// they are referenced.
//
// Run pgschemagen through go generate in github.com/juju/juju/domain/schema.
// See github.com/juju/juju/core/database/schema for schema patch definitions.
package main
