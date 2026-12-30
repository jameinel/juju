// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

// Package connsource provides connection details for Juju database backends.
//
// Connection sources supply backend, URL and CA certificate details through a
// shared interface, so callers do not depend on where the details are stored.
// The runtime-configuration source reads them from the controller's
// runtime.conf. A relation or secret backed source could replace it to support
// credential rotation.
//
// See github.com/juju/juju/controller for database backend configuration,
// github.com/juju/juju/internal/controllerruntimeconfig for runtime.conf and
// github.com/juju/juju/internal/worker/dbaccessor for connection-source usage.
package connsource
