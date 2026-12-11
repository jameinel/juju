// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package modelworkermanager_test

import (
	"context"
	"database/sql"
	stdtesting "testing"
	"time"

	"github.com/canonical/gomock/gomock"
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
		Return(NewMockDomainServices(ctrl), nil)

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

	// Mirror the removal job (mark dead) followed by the undertaker (delete),
	// in one transaction so both changes land in the same term.
	err = s.TxnRunner().StdTxn(c.Context(), func(ctx context.Context, tx *sql.Tx) error {
		for _, q := range []string{
			`UPDATE model SET life_id = 2 WHERE uuid = ?`,
			`DELETE FROM model_namespace WHERE model_uuid = ?`,
			`DELETE FROM model_migration_import WHERE model_uuid = ?`,
			`DELETE FROM model_secret_backend WHERE model_uuid = ?`,
			`DELETE FROM secret_backend_reference WHERE model_uuid = ?`,
			`DELETE FROM model_authorized_keys WHERE model_uuid = ?`,
			`DELETE FROM permission WHERE grant_on = ?`,
			`DELETE FROM model_last_login WHERE model_uuid = ?`,
			`DELETE FROM model WHERE uuid = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, modelUUID.String()); err != nil {
				return err
			}
		}
		return nil
	})
	c.Assert(err, tc.ErrorIsNil)

	c.Check(workertest.CheckKilled(c, modelWorker), tc.ErrorIsNil)
	workertest.CheckAlive(c, w)
}
