// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package dbaccessor

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"maps"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/juju/tc"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/core/watcher/watchertest"
	controllerconfig "github.com/juju/juju/domain/controllerconfig/service"
	"github.com/juju/juju/internal/database/postgresql"
	pgtesting "github.com/juju/juju/internal/database/postgresql/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	coretesting "github.com/juju/juju/internal/testing"
)

type poolConfigSuite struct {
	coretesting.BaseSuite
}

func TestPoolConfigSuite(t *testing.T) {
	tc.Run(t, &poolConfigSuite{})
}

func (s *poolConfigSuite) TestWatcherInitialQueryRace(c *tc.C) {
	changes := make(chan []string, 2)
	service := &testPoolConfigService{
		watcher:      watchertest.NewMockStringsWatcher(changes),
		started:      make(chan struct{}),
		continueRead: make(chan struct{}),
	}
	service.value.Store(2)
	limits := newModelPoolLimits()
	pools := &recordingPoolController{limits: limits, applied: make(chan int, 2)}
	db, err := sql.Open("sqlite3", ":memory:")
	c.Assert(err, tc.ErrorIsNil)
	defer db.Close()
	limits.register(db)
	defer limits.unregister(db)

	w, err := newPoolConfigWorker(service, pools)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)

	changes <- nil
	select {
	case <-service.started:
	case <-c.Context().Done():
		c.Fatal("initial config query did not start")
	}
	service.value.Store(4)
	changes <- []string{controller.ModelDBMaxConnections}
	close(service.continueRead)

	for _, expected := range []int{2, 4} {
		select {
		case actual := <-pools.applied:
			c.Check(actual, tc.Equals, expected)
		case <-c.Context().Done():
			c.Fatal("pool limit was not applied")
		}
	}
	c.Check(db.Stats().MaxOpenConnections, tc.Equals, 4)
	workertest.CleanKill(c, w)
}

func (s *poolConfigSuite) TestControllerConfigUpdatesPools(c *tc.C) {
	changes := make(chan []string, 3)
	changes <- nil
	state := &poolConfigState{
		values: map[string]string{
			controller.ControllerUUIDKey: coretesting.ControllerTag.Id(),
			controller.CACertKey:         coretesting.CACert,
		},
		changes: changes,
	}
	service := controllerconfig.NewWatchableService(state, poolConfigWatcherFactory{changes})
	limits := newModelPoolLimits()
	pools := &recordingPoolController{limits: limits, applied: make(chan int, 3)}
	db, err := sql.Open("sqlite3", ":memory:")
	c.Assert(err, tc.ErrorIsNil)
	defer db.Close()
	limits.register(db)
	defer limits.unregister(db)

	w, err := newPoolConfigWorker(service, pools)
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)
	expectPoolLimit(c, pools.applied, 2)

	err = service.UpdateControllerConfig(c.Context(),
		controller.Config{controller.ModelDBMaxConnections: "3"}, nil)
	c.Assert(err, tc.ErrorIsNil)
	expectPoolLimit(c, pools.applied, 3)
	c.Check(db.Stats().MaxOpenConnections, tc.Equals, 3)

	err = service.UpdateControllerConfig(c.Context(), nil,
		[]string{controller.ModelDBMaxConnections})
	c.Assert(err, tc.ErrorIsNil)
	expectPoolLimit(c, pools.applied, 2)
	c.Check(db.Stats().MaxOpenConnections, tc.Equals, 2)
	workertest.CleanKill(c, w)
}

func expectPoolLimit(c *tc.C, applied <-chan int, expected int) {
	select {
	case actual := <-applied:
		c.Check(actual, tc.Equals, expected)
	case <-c.Context().Done():
		c.Fatal("pool limit was not applied")
	}
}

func (s *poolConfigSuite) TestConcurrentPoolRegistrationAndUpdates(c *tc.C) {
	limits := newModelPoolLimits()
	var wg sync.WaitGroup
	for range 8 {
		db, err := sql.Open("sqlite3", ":memory:")
		c.Assert(err, tc.ErrorIsNil)
		wg.Go(func() {
			defer db.Close()
			for range 100 {
				limits.register(db)
				limits.unregister(db)
			}
		})
	}
	wg.Go(func() {
		for i := range 100 {
			_ = limits.SetModelConnectionLimit(i%3 + 1)
		}
	})
	wg.Wait()
	c.Check(limits.pools, tc.HasLen, 0)
	c.Check(limits.SetModelConnectionLimit(0), tc.NotNil)
}

func (s *poolConfigSuite) TestPostgresModelPoolLimit(c *tc.C) {
	url := pgtesting.URL()
	if url == "" {
		c.Skip(pgtesting.URLEnvVar + " is not set")
	}
	admin, err := postgresql.Open(url)
	c.Assert(err, tc.ErrorIsNil)
	c.Cleanup(func() { _ = admin.Close() })
	var random [8]byte
	_, err = rand.Read(random[:])
	c.Assert(err, tc.ErrorIsNil)
	placement := postgresql.Placement{
		URL:          url,
		SchemaPrefix: fmt.Sprintf("juju-test-pool-%x-", random),
	}
	pgtesting.DropSchemasOnCleanup(c, admin, placement.SchemaPrefix)
	namespaces := NewPostgresNamespaces(placement)
	limits := newModelPoolLimits()
	w, err := NewTrackedDBWorker(c.Context(), namespaces, "model",
		WithBackend(namespaces), WithLogger(loggertesting.WrapCheckLog(c)),
		WithMetricsCollector(NewMetricsCollector()), withModelPoolLimits(limits))
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.DirtyKill(c, w)
	tracker := w.(*trackedDBWorker)
	c.Check(tracker.db.PlainDB().Stats().MaxOpenConnections, tc.Equals, 2)
	err = limits.SetModelConnectionLimit(3)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(tracker.db.PlainDB().Stats().MaxOpenConnections, tc.Equals, 3)
	workertest.CleanKill(c, w)
	c.Check(limits.pools, tc.HasLen, 0)
}

type testPoolConfigService struct {
	watcher      watcher.StringsWatcher
	value        atomic.Int64
	started      chan struct{}
	continueRead chan struct{}
	once         sync.Once
}

func (s *testPoolConfigService) WatchControllerConfig(context.Context) (watcher.StringsWatcher, error) {
	return s.watcher, nil
}

func (s *testPoolConfigService) ControllerConfig(ctx context.Context) (controller.Config, error) {
	value := int(s.value.Load())
	s.once.Do(func() {
		close(s.started)
		select {
		case <-s.continueRead:
		case <-ctx.Done():
		}
	})
	return controller.Config{controller.ModelDBMaxConnections: value}, nil
}

type recordingPoolController struct {
	limits  *modelPoolLimits
	applied chan int
}

type poolConfigState struct {
	mu      sync.Mutex
	values  map[string]string
	changes chan []string
}

func (s *poolConfigState) ControllerConfig(context.Context) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.values), nil
}

func (s *poolConfigState) GetControllerConfigValues(ctx context.Context, _ []string) (map[string]string, error) {
	return s.ControllerConfig(ctx)
}

func (s *poolConfigState) UpdateControllerConfig(_ context.Context, values map[string]string, remove []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.Copy(s.values, values)
	for _, key := range remove {
		delete(s.values, key)
	}
	s.changes <- []string{controller.ModelDBMaxConnections}
	return nil
}

func (*poolConfigState) AllKeysQuery() string { return "SELECT key FROM controller_config" }

func (*poolConfigState) NamespacesForWatchControllerConfig() []string {
	return []string{"controller_config"}
}

type poolConfigWatcherFactory struct {
	changes <-chan []string
}

func (f poolConfigWatcherFactory) NewNamespaceWatcher(
	_ context.Context, _ eventsource.NamespaceQuery, _ string,
	_ eventsource.FilterOption, _ ...eventsource.FilterOption,
) (watcher.StringsWatcher, error) {
	return watchertest.NewMockStringsWatcher(f.changes), nil
}

func (c *recordingPoolController) SetModelConnectionLimit(limit int) error {
	if err := c.limits.SetModelConnectionLimit(limit); err != nil {
		return err
	}
	c.applied <- limit
	return nil
}
