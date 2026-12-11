// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelworkermanager_test

import (
	"context"
	"database/sql"
	"errors"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
	"github.com/canonical/sqlair"
	"github.com/juju/clock"
	"github.com/juju/tc"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/workertest"

	"github.com/juju/juju/controller"
	"github.com/juju/juju/core/changestream"
	"github.com/juju/juju/core/database"
	coretesting "github.com/juju/juju/core/testing"
	"github.com/juju/juju/domain"
	modelservice "github.com/juju/juju/domain/model/service"
	modelstate "github.com/juju/juju/domain/model/state/controller"
	modeltesting "github.com/juju/juju/domain/model/state/testing"
	removalstate "github.com/juju/juju/domain/removal/state/controller"
	changestreamtesting "github.com/juju/juju/internal/changestream/testing"
	loggertesting "github.com/juju/juju/internal/logger/testing"
	pkitest "github.com/juju/juju/internal/pki/test"
	"github.com/juju/juju/internal/services"
	internaltesting "github.com/juju/juju/internal/testing"
	"github.com/juju/juju/internal/worker/modelworkermanager"
)

type removalIntegrationSuite struct {
	changestreamtesting.ControllerSuite
}

func TestRemovalIntegrationSuite(t *stdtesting.T) {
	tc.Run(t, &removalIntegrationSuite{})
}

// TestStopsWorkerWhenDeadAndDeletedInOneTerm uses the real model service and
// changestream. When a model is marked dead and deleted in the same
// changestream term, the activated-models watcher drops the coalesced
// delete, so the manager must learn about the removal some other way.
func (s *removalIntegrationSuite) TestStopsWorkerWhenDeadAndDeletedInOneTerm(c *tc.C) {
	ctrl := gomock.NewController(c)
	defer ctrl.Finish()

	modelUUID := modeltesting.CreateTestModel(c, s.TxnRunnerFactory(), "doomed")
	s.AssertChangeStreamIdle(c)

	watchableDBFactory := changestream.NewWatchableDBFactoryForNamespace(
		s.GetWatchableDB, "model",
	)
	modelService := modelservice.NewWatchableService(
		modelstate.NewState(func(ctx context.Context) (database.TxnRunner, error) {
			return watchableDBFactory(ctx)
		}),
		domain.NewWatcherFactory(watchableDBFactory, loggertesting.WrapCheckLog(c)),
		nil,
		clock.WallClock,
		loggertesting.WrapCheckLog(c),
	)

	domainServicesGetter := NewMockDomainServicesGetter(ctrl)
	domainServicesGetter.EXPECT().ServicesForModel(gomock.Any(), modelUUID).
		Return(NewMockDomainServices(ctrl), nil).AnyTimes()

	authority, err := pkitest.NewTestAuthority()
	c.Assert(err, tc.ErrorIsNil)

	workerC := make(chan *mockWorker, 1)
	w, err := modelworkermanager.New(modelworkermanager.Config{
		Authority:    authority,
		Logger:       loggertesting.WrapCheckLog(c),
		ModelMetrics: dummyModelMetrics{},
		ErrorDelay:   time.Millisecond,
		NewModelWorker: func(cfg modelworkermanager.NewModelConfig) (worker.Worker, error) {
			mw := newMockWorker(cfg)
			workerC <- mw
			return mw, nil
		},
		LeaseManager:                  NewMockManager(ctrl),
		LogSinkGetter:                 dummyLogSinkGetter{logger: c},
		ProviderServicesGetter:        providerServicesGetter{},
		DomainServicesGetter:          domainServicesGetter,
		ModelService:                  modelService,
		HTTPClientGetter:              stubHTTPClientGetter{},
		APIRemoteRelationClientGetter: stubAPIRemoteCallerGetter{},
		GetControllerConfig: func(context.Context, services.DomainServices) (controller.Config, error) {
			return internaltesting.FakeControllerConfig(), nil
		},
	})
	c.Assert(err, tc.ErrorIsNil)
	defer workertest.CleanKill(c, w)

	var modelWorker *mockWorker
	select {
	case modelWorker = <-workerC:
	case <-time.After(coretesting.LongWait):
		c.Fatalf("timed out waiting for model worker")
	}
	c.Assert(modelWorker.config.ModelUUID, tc.Equals, modelUUID.String())

	removalSt := removalstate.NewState(s.TxnRunnerFactory(), loggertesting.WrapCheckLog(c))
	err = removalSt.EnsureModelNotAlive(c.Context(), modelUUID.String(), false)
	c.Assert(err, tc.ErrorIsNil)
	s.AssertChangeStreamIdle(c)

	// Mirror the removal job (mark dead) followed by the undertaker
	// (delete), sharing one transaction so both changes land in the same
	// changestream term.
	err = s.TxnRunner().Txn(c.Context(), func(ctx context.Context, tx *sqlair.TX) error {
		shared := removalstate.NewState(func(context.Context) (database.TxnRunner, error) {
			return sharedTxRunner{tx: tx}, nil
		}, loggertesting.WrapCheckLog(c))
		if err := shared.MarkModelAsDead(ctx, modelUUID.String()); err != nil {
			return err
		}
		return shared.DeleteModel(ctx, modelUUID.String())
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(workertest.CheckKilled(c, modelWorker), tc.ErrorIsNil)
	workertest.CheckAlive(c, w)
}

// sharedTxRunner runs every Txn call inside an existing transaction, so
// that several state methods can commit atomically.
type sharedTxRunner struct {
	tx *sqlair.TX
}

func (r sharedTxRunner) Txn(ctx context.Context, fn func(context.Context, *sqlair.TX) error) error {
	return fn(ctx, r.tx)
}

func (r sharedTxRunner) StdTxn(context.Context, func(context.Context, *sql.Tx) error) error {
	return errors.New("StdTxn not supported in a shared transaction")
}

func (r sharedTxRunner) Dying() <-chan struct{} {
	return nil
}
