// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/juju/tc"

	coredatabase "github.com/juju/juju/core/database"
	"github.com/juju/juju/internal/database/testconfig"
	databasetesting "github.com/juju/juju/internal/database/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

type databaseSuite struct {
	coretesting.BaseSuite
	databasetesting.DqliteSuite
}

func TestDatabaseSuite(t *testing.T) {
	tc.Run(t, &databaseSuite{})
}

func (s *databaseSuite) SetUpSuite(c *tc.C) {
	s.BaseSuite.SetUpSuite(c)
	s.DqliteSuite.SetUpSuite(c)
}

func (s *databaseSuite) TearDownSuite(c *tc.C) {
	s.DqliteSuite.TearDownSuite(c)
	s.BaseSuite.TearDownSuite(c)
}

func (s *databaseSuite) SetUpTest(c *tc.C) {
	s.BaseSuite.SetUpTest(c)
	s.DqliteSuite.SetUpTest(c)
}

func (s *databaseSuite) TearDownTest(c *tc.C) {
	s.DqliteSuite.TearDownTest(c)
	s.BaseSuite.TearDownTest(c)
}

func (s *databaseSuite) TestSelectedBackend(c *tc.C) {
	config, err := testconfig.Load()
	c.Assert(err, tc.ErrorIsNil)
	c.Check(s.Backend(), tc.Equals, config.Backend)
	c.Check(s.DBApp() == nil, tc.Equals, config.Backend == testconfig.PostgreSQL)

	// The type of a bare parameter distinguishes the SQL dialects.
	query := "SELECT typeof(42)"
	if config.Backend == testconfig.PostgreSQL {
		query = "SELECT pg_typeof(42)::text"
	}
	var value string
	err = s.DB().QueryRowContext(c.Context(), query).Scan(&value)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(value, tc.Equals, "integer")
}

func (s *databaseSuite) TestNamespacesAreSeparate(c *tc.C) {
	createTable := func(runner coredatabase.TxnRunner) error {
		return runner.StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "CREATE TABLE example (id INT PRIMARY KEY)")
			return err
		})
	}
	first, _ := s.OpenDBForNamespace(c, "first", true)
	second, _ := s.OpenDBForNamespace(c, "second", true)
	c.Assert(createTable(s.TxnRunner()), tc.ErrorIsNil)
	c.Assert(createTable(first), tc.ErrorIsNil)
	c.Assert(createTable(second), tc.ErrorIsNil)

	again, _ := s.OpenDBForNamespace(c, "first", true)
	c.Check(createTable(again), tc.ErrorMatches, ".*already exists.*")
}

type sqliteOnlySuite struct {
	databasetesting.DqliteSuite
}

func TestSQLiteOnlySuite(t *testing.T) {
	tc.Run(t, &sqliteOnlySuite{
		DqliteSuite: databasetesting.DqliteSuite{SQLiteOnly: true},
	})
}

func (s *sqliteOnlySuite) TestIgnoresPostgreSQLSelection(c *tc.C) {
	c.Check(s.Backend(), tc.Equals, testconfig.CompiledBackend())
	c.Check(s.DBApp(), tc.NotNil)
}
