// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package schema

import (
	"embed"

	"github.com/juju/juju/core/database/dialect"
	"github.com/juju/juju/core/database/schema"
	"github.com/juju/juju/internal/errors"
)

// The PostgreSQL schema is only used by tests. It is generated from the dqlite
// schema, so it must be regenerated after that schema or its triggers change.
//go:generate go run ./../../generate/pgschemagen -dqlite=./dqlite -dest=./postgresql

//go:embed postgresql/controller/sql/*.sql
var postgresqlControllerSchemaDir embed.FS

//go:embed postgresql/model/sql/*.sql
var postgresqlModelSchemaDir embed.FS

// ControllerDDLForDialect returns the controller database schema in the given
// SQL dialect.
func ControllerDDLForDialect(d dialect.Dialect) (*schema.Schema, error) {
	switch d {
	case dialect.SQLite:
		return ControllerDDL(), nil
	case dialect.PostgreSQL:
		return postgresqlSchema(postgresqlControllerSchemaDir, "postgresql/controller/sql")
	}
	return nil, errors.Errorf("unknown SQL dialect %v", d)
}

// ModelDDLForDialect returns the model database schema in the given SQL
// dialect.
func ModelDDLForDialect(d dialect.Dialect) (*schema.Schema, error) {
	switch d {
	case dialect.SQLite:
		return ModelDDL(), nil
	case dialect.PostgreSQL:
		return postgresqlSchema(postgresqlModelSchemaDir, "postgresql/model/sql")
	}
	return nil, errors.Errorf("unknown SQL dialect %v", d)
}

// postgresqlSchema builds a schema from generated PostgreSQL patch files.
// Unlike the dqlite files, they include the triggers and post-patches.
func postgresqlSchema(fs ReadFileDirFS, dir string) (*schema.Schema, error) {
	patches, err := readPatches(fs, dir)
	if err != nil {
		return nil, errors.Errorf("reading PostgreSQL schema: %w", err)
	}
	ddl := schema.NewForDialect(dialect.PostgreSQL)
	for _, fn := range patches {
		ddl.Add(fn())
	}
	return ddl, nil
}
