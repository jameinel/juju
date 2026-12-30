// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package connsource

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/juju/tc"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/internal/controllerruntimeconfig"
	coretesting "github.com/juju/juju/internal/testing"
)

type connsourceSuite struct {
	coretesting.BaseSuite
}

func TestConnsourceSuite(t *testing.T) {
	tc.Run(t, &connsourceSuite{})
}

// writeConfig writes a valid runtime.conf with the given database settings
// and returns its path.
func (s *connsourceSuite) writeConfig(c *tc.C, backend, url, caCert string) string {
	path := filepath.Join(c.MkDir(), controllerruntimeconfig.Filename)
	err := controllerruntimeconfig.WriteControllerRuntimeConfig(path, controllerruntimeconfig.ControllerRuntimeConfig{
		ControllerID:         "0",
		ControllerUUID:       "deadbeef-0bad-400d-8000-4b1d0d06f00d",
		ControllerModelUUID:  "feedface-dead-beef-cafe-c0ffee000000",
		DataDir:              "/var/lib/juju",
		LogDir:               "/var/log/juju",
		SocketDir:            "/var/snap/juju/common/sockets",
		SharedAgentDir:       "/var/snap/juju/common",
		APIPort:              17070,
		AgentPassword:        "agent-password",
		CACert:               "ca-cert-pem",
		CAPrivateKey:         "ca-private-key-pem",
		ControllerCert:       "controller-cert-pem",
		ControllerPrivateKey: "controller-private-key-pem",
		DBBackend:            backend,
		DBURL:                url,
		DBCACert:             caCert,
	})
	c.Assert(err, tc.ErrorIsNil)
	return path
}

// TestUnsetIsDqlite ensures a runtime.conf written before the backend
// setting existed keeps using dqlite.
func (s *connsourceSuite) TestUnsetIsDqlite(c *tc.C) {
	path := s.writeConfig(c, "", "", "")

	d, err := NewRuntimeConfigSource(path).Details(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(d, tc.DeepEquals, Details{Backend: controller.DBBackendDqlite})
}

// TestPostgreSQL ensures the external database details are returned.
func (s *connsourceSuite) TestPostgreSQL(c *tc.C) {
	path := s.writeConfig(c, controller.DBBackendPostgreSQL, "postgres://u:p@h/juju", "CA")

	d, err := NewRuntimeConfigSource(path).Details(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(d, tc.DeepEquals, Details{
		Backend: controller.DBBackendPostgreSQL,
		URL:     "postgres://u:p@h/juju",
		CACert:  "CA",
	})
}

// TestReadsCurrentValues ensures a change to runtime.conf is seen by an
// existing source.
func (s *connsourceSuite) TestReadsCurrentValues(c *tc.C) {
	path := s.writeConfig(c, controller.DBBackendPostgreSQL, "postgres://u:old@h/juju", "")
	source := NewRuntimeConfigSource(path)

	err := controllerruntimeconfig.ChangeControllerRuntimeConfig(path, func(cfg *controllerruntimeconfig.ControllerRuntimeConfig) error {
		cfg.DBURL = "postgres://u:new@h/juju"
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	d, err := source.Details(c.Context())
	c.Assert(err, tc.ErrorIsNil)
	c.Check(d.URL, tc.Equals, "postgres://u:new@h/juju")
}

// TestMissingFile ensures a missing runtime.conf is an error, rather than
// being reported as dqlite.
func (s *connsourceSuite) TestMissingFile(c *tc.C) {
	path := filepath.Join(c.MkDir(), controllerruntimeconfig.Filename)

	_, err := NewRuntimeConfigSource(path).Details(c.Context())
	c.Check(err, tc.ErrorIs, os.ErrNotExist)
}
