// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package connsource provides connection details for Juju database backends.
//
// Connection sources supply backend, URL and CA certificate details through a
// shared interface. The agent-configuration source reads agent settings, so
// callers do not depend on the configuration representation.
//
// See github.com/juju/juju/controller for database backend configuration and
// github.com/juju/juju/internal/worker/dbaccessor for connection-source usage.
package connsource
