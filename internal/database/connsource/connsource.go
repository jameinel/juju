// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package connsource

import (
	"context"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	"github.com/juju/juju/internal/errors"
)

// Details describes how to reach the database backend.
type Details struct {
	// Backend is either controller.DBBackendDqlite or
	// controller.DBBackendPostgreSQL.
	Backend string

	// URL is the connection URL of the external database. It is empty for
	// dqlite. It can contain a password and must not be logged.
	URL string

	// CACert is the PEM CA certificate used to verify the external
	// database server. It is empty if no private CA is required.
	CACert string
}

// Source supplies the current connection Details.
type Source interface {
	// Details returns the current connection details.
	Details(ctx context.Context) (Details, error)
}

// NewRuntimeConfigSource returns a Source that reads the details from the
// controller runtime configuration file at path. The file is read on every
// call, so a restarted worker sees the current values. An unset backend is
// reported as dqlite.
func NewRuntimeConfigSource(path string) Source {
	return runtimeConfigSource{path: path}
}

type runtimeConfigSource struct {
	path string
}

// Details implements Source.
func (s runtimeConfigSource) Details(context.Context) (Details, error) {
	// Reading also validates the backend and its URL.
	cfg, err := controllerruntimeconfig.ReadControllerRuntimeConfig(s.path)
	if err != nil {
		return Details{}, errors.Errorf("reading database connection details: %w", err)
	}
	backend := cfg.DBBackend
	if backend == "" {
		backend = controller.DefaultDBBackend
	}
	return Details{
		Backend: backend,
		URL:     cfg.DBURL,
		CACert:  cfg.DBCACert,
	}, nil
}
