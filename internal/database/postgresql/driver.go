// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package postgresql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

// DriverName is the name the driver is registered under with database/sql.
// Most callers should use Open or NewConnector rather than sql.Open.
const DriverName = "juju-postgresql"

// IsolationLevel is the transaction isolation level applied to every
// connection, as a server setting. See the SERIALIZABLE decision (D7) in the
// PostgreSQL proof-of-concept plan.
const IsolationLevel = "serializable"

func init() {
	sql.Register(DriverName, &pgDriver{})
}

// Option customises the connection configuration.
type Option func(*pgx.ConnConfig)

// WithSearchPath sets the schemas in the connection's search_path, in order.
// Each name is quoted, so names such as UUIDs with hyphens are safe.
func WithSearchPath(schemas ...string) Option {
	return func(cfg *pgx.ConnConfig) {
		quoted := make([]string, len(schemas))
		for i, s := range schemas {
			quoted[i] = quoteIdentifier(s)
		}
		cfg.RuntimeParams["search_path"] = strings.Join(quoted, ", ")
	}
}

// WithTimeZoneUTC configures connections to interpret zone-less timestamps as
// UTC.
func WithTimeZoneUTC() Option {
	return func(cfg *pgx.ConnConfig) {
		cfg.RuntimeParams["timezone"] = "UTC"
	}
}

// NewConnector returns a driver.Connector for the PostgreSQL URL (or key/value
// DSN) that runs with default_transaction_isolation=serializable.
//
// The session role is never reset by this driver. The PostgreSQL charm
// switches the login user to its owner role at login, and that is lost by
// RESET ROLE and DISCARD ALL.
func NewConnector(url string, opts ...Option) (driver.Connector, error) {
	cfg, err := parseConfig(url, opts...)
	if err != nil {
		return nil, err
	}
	return &connector{
		inner: stdlib.GetConnector(*cfg, stdlib.OptionAfterConnect(scanTimesInUTC)),
	}, nil
}

// scanTimesInUTC makes the connection return timestamptz values in UTC rather
// than in time.Local, as the dqlite driver does.
func scanTimesInUTC(_ context.Context, c *pgx.Conn) error {
	c.TypeMap().RegisterType(&pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}

// Open returns a *sql.DB that uses the driver for the given PostgreSQL URL.
func Open(url string, opts ...Option) (*sql.DB, error) {
	c, err := NewConnector(url, opts...)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(c), nil
}

func parseConfig(url string, opts ...Option) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		// The pgx error is already redacted of the password.
		return nil, fmt.Errorf("parsing postgresql connection config: %w", err)
	}
	if cfg.RuntimeParams == nil {
		cfg.RuntimeParams = map[string]string{}
	}
	cfg.RuntimeParams["default_transaction_isolation"] = IsolationLevel
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg, nil
}

// quoteIdentifier quotes a PostgreSQL identifier.
func quoteIdentifier(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

type pgDriver struct{}

// Open implements driver.Driver.
func (d *pgDriver) Open(name string) (driver.Conn, error) {
	c, err := d.OpenConnector(name)
	if err != nil {
		return nil, err
	}
	return c.Connect(context.Background())
}

// OpenConnector implements driver.DriverContext.
func (d *pgDriver) OpenConnector(name string) (driver.Connector, error) {
	return NewConnector(name)
}

type connector struct {
	inner driver.Connector
}

// Connect implements driver.Connector.
func (c *connector) Connect(ctx context.Context) (driver.Conn, error) {
	inner, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: inner.(*stdlib.Conn)}, nil
}

// Driver implements driver.Connector.
func (c *connector) Driver() driver.Driver {
	return &pgDriver{}
}

// conn wraps a pgx stdlib connection, rewriting empty membership lists.
// Everything else (Close, Ping, BeginTx, ResetSession, CheckNamedValue) is
// promoted from the pgx connection.
type conn struct {
	*stdlib.Conn
}

// Prepare implements driver.Conn.
func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

// PrepareContext implements driver.ConnPrepareContext.
func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	return c.Conn.PrepareContext(ctx, rewrite(query))
}

// ExecContext implements driver.ExecerContext.
func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	return c.Conn.ExecContext(ctx, rewrite(query), args)
}

// QueryContext implements driver.QueryerContext.
func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return c.Conn.QueryContext(ctx, rewrite(query), args)
}
