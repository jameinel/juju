// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package dbaccessor

import (
	"database/sql"
	"sync"

	"github.com/juju/errors"

	"github.com/juju/juju/controller"
)

// ModelPoolController updates the limits of model pools on this controller.
type ModelPoolController interface {
	SetModelConnectionLimit(int) error
}

type modelPoolLimits struct {
	mu    sync.Mutex
	limit int
	pools map[*sql.DB]struct{}
}

func newModelPoolLimits() *modelPoolLimits {
	return &modelPoolLimits{
		limit: controller.DefaultModelDBMaxConnections,
		pools: make(map[*sql.DB]struct{}),
	}
}

func (l *modelPoolLimits) SetModelConnectionLimit(limit int) error {
	if limit <= 0 {
		return errors.NotValidf("non-positive model database connection limit")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = limit
	for db := range l.pools {
		setDBLimits(db, limit)
	}
	return nil
}

func (l *modelPoolLimits) register(db *sql.DB) {
	l.mu.Lock()
	defer l.mu.Unlock()
	setDBLimits(db, l.limit)
	l.pools[db] = struct{}{}
}

func (l *modelPoolLimits) unregister(db *sql.DB) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.pools, db)
}

func setDBLimits(db *sql.DB, limit int) {
	db.SetMaxOpenConns(limit)
	db.SetMaxIdleConns(limit)
}
