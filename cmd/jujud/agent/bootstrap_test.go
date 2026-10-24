// Copyright 2012, 2013 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package agent

import (
	"context"
	stdtesting "testing"

	"github.com/juju/tc"

	"github.com/juju/juju/agent"
	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/network"
	"github.com/juju/juju/environs"
	"github.com/juju/juju/internal/database"
	"github.com/juju/juju/internal/database/connsource"
	loggertesting "github.com/juju/juju/internal/logger/testing"
)

type BootstrapSuite struct {
}

func TestBootstrapSuite(t *stdtesting.T) {
	tc.Run(t, &BootstrapSuite{})
}

func (s *BootstrapSuite) TestBootstrapControllerAddressesUsesProviderInterface(c *tc.C) {
	want := network.NewMachineAddresses([]string{"controller-0.controller.svc.cluster.local"}).AsProviderAddresses()
	env := &stubBootstrapAddressEnviron{addresses: want}

	got, err := bootstrapControllerAddresses(c.Context(), env, "bootstrap-instance")
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, want)
	c.Check(env.calls, tc.Equals, 1)
}

type stubBootstrapAddressEnviron struct {
	environs.BootstrapEnviron
	addresses network.ProviderAddresses
	calls     int
}

func (e *stubBootstrapAddressEnviron) BootstrapControllerAddresses(
	_ context.Context,
) (network.ProviderAddresses, error) {
	e.calls++
	return e.addresses, nil
}

func (s *BootstrapSuite) TestNewDatabaseInitialiserDqlite(c *tc.C) {
	initialiser, err := newDatabaseInitialiser(c.Context(), stubConnectionSource{
		Backend: controller.DBBackendDqlite,
	}, stubDBAgentConfig{dataDir: c.MkDir()}, nil, loggertesting.WrapCheckLog(c))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialiser, tc.FitsTypeOf, &database.DqliteInitialiser{})
}

func (s *BootstrapSuite) TestNewDatabaseInitialiserPostgreSQL(c *tc.C) {
	initialiser, err := newDatabaseInitialiser(c.Context(), stubConnectionSource{
		Backend: controller.DBBackendPostgreSQL,
		URL:     "postgres://u:p@db.example.com/juju?sslmode=verify-full",
	}, stubDBAgentConfig{}, nil, loggertesting.WrapCheckLog(c))
	c.Assert(err, tc.ErrorIsNil)
	c.Check(initialiser, tc.FitsTypeOf, &database.PostgresInitialiser{})
}

func (s *BootstrapSuite) TestNewDatabaseInitialiserUnknownBackend(c *tc.C) {
	_, err := newDatabaseInitialiser(c.Context(), stubConnectionSource{
		Backend: "mysql",
	}, stubDBAgentConfig{}, nil, loggertesting.WrapCheckLog(c))
	c.Check(err, tc.ErrorMatches, `unknown database backend "mysql"`)
}

type stubConnectionSource connsource.Details

func (s stubConnectionSource) Details(context.Context) (connsource.Details, error) {
	return connsource.Details(s), nil
}

type stubDBAgentConfig struct {
	agent.Config
	dataDir string
}

func (s stubDBAgentConfig) DataDir() string { return s.dataDir }
func (s stubDBAgentConfig) CACert() string  { return "ca-cert" }

func (s stubDBAgentConfig) ControllerAgentInfo() (controller.ControllerAgentInfo, bool) {
	return controller.ControllerAgentInfo{Cert: "cert", PrivateKey: "key"}, true
}
