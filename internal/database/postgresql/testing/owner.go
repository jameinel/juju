// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package testing

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// schemaPrefix starts the name of every test schema. The owner's lock key
	// and a counter follow it: juju-pgtest-<16 hex digits>-<counter>.
	schemaPrefix = "juju-pgtest-"

	// slotLockClass is the first key of the advisory locks used as slots. It
	// is the bytes of "jpgt" as a big-endian integer.
	slotLockClass = 1785751412

	// locksPerSlot is the number of server lock table entries reserved for
	// one schema change. Dropping a model schema, the largest change, takes
	// about 4,600. The rest is left for the tests' own transactions.
	locksPerSlot = 10000

	// slotTimeout bounds the wait for a slot. It is longer than the timeout
	// on other locks because waiting here only means the server is busy.
	slotTimeout = 2 * time.Minute

	// adminTimeout bounds a whole administrative operation, including the
	// wait for its slot.
	adminTimeout = 3 * time.Minute
)

var schemaNameRE = regexp.MustCompile(`^` + schemaPrefix + `([0-9a-f]{16})-[0-9]+$`)

// schemaOwner creates and drops test schemas over one administrative
// connection. While that connection is open it holds a session advisory lock
// on key, which is part of the name of every schema the owner creates. The
// server releases the lock when the connection ends, however the process
// died, so a schema whose lock is free has no owner and can be dropped. This
// works for processes on any number of hosts.
type schemaOwner struct {
	key uint64

	mu      sync.Mutex
	conn    *pgx.Conn
	swept   bool
	slots   int
	counter int
}

func newSchemaOwner() *schemaOwner {
	return &schemaOwner{key: rand.Uint64()}
}

// createSchema creates an empty schema with a unique name. The first call
// also drops schemas that have lost their owner; it logs any failure to do
// so, because it does not affect the new schema.
func (o *schemaOwner) createSchema(
	ctx context.Context, url string, logf func(string, ...any),
) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if err := o.connect(ctx, url); err != nil {
		return "", err
	}
	if !o.swept {
		o.swept = true
		if err := o.sweep(ctx); err != nil {
			logf("dropping abandoned PostgreSQL test schemas: %v", err)
		}
	}
	o.counter++
	name := schemaName(o.key, o.counter)
	if _, err := o.conn.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); err != nil {
		return "", fmt.Errorf("creating schema %q: %w", name, err)
	}
	return name, nil
}

// dropSchema drops the schema and everything in it. It returns descriptions
// of any objects outside the schema that CASCADE dropped with it.
func (o *schemaOwner) dropSchema(ctx context.Context, url, name string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if err := o.connect(ctx, url); err != nil {
		return nil, err
	}
	release, err := o.acquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	rows, err := o.conn.Query(ctx, outsideDependentsQuery, name)
	if err != nil {
		return nil, fmt.Errorf("finding dependents of schema %q: %w", name, err)
	}
	outside, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("finding dependents of schema %q: %w", name, err)
	}
	if _, err := o.conn.Exec(ctx, dropSchemaSQL(name)); err != nil {
		return outside, fmt.Errorf("dropping schema %q: %w", name, err)
	}
	return outside, nil
}

// limitSchemaChange runs f while holding a slot.
func (o *schemaOwner) limitSchemaChange(ctx context.Context, url string, f func()) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if err := o.connect(ctx, url); err != nil {
		return err
	}
	release, err := o.acquireSlot(ctx)
	if err != nil {
		return err
	}
	defer release()

	f()
	return nil
}

// connect ensures that the administrative connection is open and holds the
// owner's lock. The caller must hold o.mu.
func (o *schemaOwner) connect(ctx context.Context, url string) error {
	if o.conn != nil {
		if err := o.conn.Ping(ctx); err == nil {
			return nil
		}
		o.close(ctx)
	}

	config, err := pgx.ParseConfig(url)
	if err != nil {
		// The error can contain the password.
		return errors.New("invalid PostgreSQL connection configuration")
	}
	if err := errors.Join(withTimeouts(config), withoutIdleTimeout(config)); err != nil {
		return err
	}
	// A database/sql pool would keep a goroutine running after the tests
	// finish, which leak checks report.
	if o.conn, err = pgx.ConnectConfig(ctx, config); err != nil {
		o.conn = nil
		return err
	}

	// After a lost connection this waits for the server to release the
	// previous session's lock.
	if _, err := o.conn.Exec(ctx, "SELECT pg_advisory_lock($1)", int64(o.key)); err != nil {
		o.close(ctx)
		return fmt.Errorf("locking test schema owner: %w", err)
	}

	var lockTable int
	err = o.conn.QueryRow(ctx, `
SELECT current_setting('max_locks_per_transaction')::int *
       (current_setting('max_connections')::int +
        current_setting('max_prepared_transactions')::int)`).Scan(&lockTable)
	if err != nil {
		o.close(ctx)
		return fmt.Errorf("reading PostgreSQL lock table size: %w", err)
	}
	o.slots = max(1, lockTable/locksPerSlot)
	return nil
}

// close ends the administrative connection, which gives up ownership of the
// schemas. The caller must hold o.mu, or be the only user.
func (o *schemaOwner) close(ctx context.Context) {
	if o.conn == nil {
		return
	}
	_ = o.conn.Close(ctx)
	o.conn = nil
}

// acquireSlot waits for one of a small number of advisory locks shared by
// every test process using the database. Creating or dropping a schema takes
// thousands of entries in the server's fixed-size lock table, so too many at
// once fail with "out of shared memory". The caller must hold o.mu.
func (o *schemaOwner) acquireSlot(ctx context.Context) (release func(), err error) {
	slot := rand.IntN(o.slots)
	// The statements run as one implicit transaction, so a failure also
	// undoes the settings.
	_, err = o.conn.Exec(ctx, fmt.Sprintf(`
SET statement_timeout = 0;
SET lock_timeout = %d;
SELECT pg_advisory_lock(%d, %d);
RESET lock_timeout;
RESET statement_timeout;
`, slotTimeout.Milliseconds(), slotLockClass, slot))
	if err != nil {
		return nil, fmt.Errorf("waiting to change a test schema: %w", err)
	}
	conn := o.conn
	return func() {
		// ctx may have ended. If this fails the connection is unusable, and
		// the server has released the lock.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), adminTimeout)
		defer cancel()
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1, $2)", slotLockClass, slot)
	}, nil
}

// sweep drops the test schemas that belong to the current role and have no
// live owner. The caller must hold o.mu.
func (o *schemaOwner) sweep(ctx context.Context) error {
	rows, err := o.conn.Query(ctx, `
SELECT nspname FROM pg_namespace
WHERE starts_with(nspname, $1) AND pg_get_userbyid(nspowner) = current_user`, schemaPrefix)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}

	var errs []error
	for _, name := range names {
		key, ok := ownerKey(name)
		if !ok || key == o.key {
			continue
		}
		if err := o.sweepSchema(ctx, name, key); err != nil {
			errs = append(errs, fmt.Errorf("schema %q: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func (o *schemaOwner) sweepSchema(ctx context.Context, name string, key uint64) error {
	var abandoned bool
	err := o.conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", int64(key)).Scan(&abandoned)
	if err != nil || !abandoned {
		return err
	}
	defer func() {
		_, _ = o.conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", int64(key))
	}()

	release, err := o.acquireSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	_, err = o.conn.Exec(ctx, dropSchemaSQL(name))
	return err
}

func schemaName(key uint64, n int) string {
	return fmt.Sprintf("%s%016x-%d", schemaPrefix, key, n)
}

// ownerKey returns the owner's lock key from a test schema name.
func ownerKey(name string) (uint64, bool) {
	match := schemaNameRE.FindStringSubmatch(name)
	if match == nil {
		return 0, false
	}
	key, err := strconv.ParseUint(match[1], 16, 64)
	return key, err == nil
}

func dropSchemaSQL(name string) string {
	return "DROP SCHEMA IF EXISTS " + pgx.Identifier{name}.Sanitize() + " CASCADE"
}

// outsideDependentsQuery describes the objects outside schema $1 that depend
// on it or on something in it. Internal dependents, such as a table's TOAST
// table, are part of the object they depend on. An object that does not
// belong to a schema itself, such as a constraint or column default, is
// identified by the schema of its table.
const outsideDependentsQuery = `
WITH target AS (
    SELECT 'pg_namespace'::regclass::oid AS classid, oid AS objid
    FROM   pg_namespace
    WHERE  nspname = $1
),
inside AS (
    SELECT classid, objid FROM target
    UNION
    SELECT d.classid, d.objid
    FROM   pg_depend d
    JOIN   target t ON d.refclassid = t.classid AND d.refobjid = t.objid
),
-- Only the rows selected here may be described: describing an object that
-- another session is dropping can fail.
dependent AS MATERIALIZED (
    SELECT DISTINCT d.classid, d.objid, d.objsubid
    FROM   inside i
    JOIN   pg_depend d ON d.refclassid = i.classid AND d.refobjid = i.objid
    WHERE  d.deptype <> 'i'
)
SELECT   pg_describe_object(d.classid, d.objid, d.objsubid) AS description
FROM     dependent d,
         LATERAL pg_identify_object(d.classid, d.objid, d.objsubid) AS o
WHERE    o.schema <> quote_ident($1)
OR       (o.schema IS NULL AND strpos(o.identity, quote_ident($1)) = 0)
ORDER BY description
`
