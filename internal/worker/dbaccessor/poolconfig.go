// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package dbaccessor

import (
	"context"

	"github.com/juju/errors"
	"github.com/juju/worker/v5"
	"github.com/juju/worker/v5/catacomb"
	"github.com/juju/worker/v5/dependency"

	"github.com/juju/juju/controller"
	coredependency "github.com/juju/juju/core/dependency"
	"github.com/juju/juju/core/watcher"
	"github.com/juju/juju/core/watcher/eventsource"
	"github.com/juju/juju/internal/services"
)

type poolConfigService interface {
	ControllerConfig(context.Context) (controller.Config, error)
	WatchControllerConfig(context.Context) (watcher.StringsWatcher, error)
}

// PoolConfigManifold runs the controller-config updater for model pools.
func PoolConfigManifold(dbAccessorName, domainServicesName string) dependency.Manifold {
	return dependency.Manifold{
		Inputs: []string{dbAccessorName, domainServicesName},
		Start: func(ctx context.Context, getter dependency.Getter) (worker.Worker, error) {
			var pools ModelPoolController
			if err := getter.Get(dbAccessorName, &pools); err != nil {
				return nil, errors.Trace(err)
			}
			service, err := coredependency.GetDependencyByName(getter, domainServicesName,
				func(factory services.ControllerDomainServices) poolConfigService {
					return factory.ControllerConfig()
				})
			if err != nil {
				return nil, errors.Trace(err)
			}
			return newPoolConfigWorker(service, pools)
		},
	}
}

type poolConfigWorker struct {
	catacomb catacomb.Catacomb
	service  poolConfigService
	pools    ModelPoolController
}

func newPoolConfigWorker(service poolConfigService, pools ModelPoolController) (*poolConfigWorker, error) {
	w := &poolConfigWorker{service: service, pools: pools}
	if err := catacomb.Invoke(catacomb.Plan{
		Name: "model-db-pool-config",
		Site: &w.catacomb,
		Work: w.loop,
	}); err != nil {
		return nil, errors.Trace(err)
	}
	return w, nil
}

func (w *poolConfigWorker) Kill() {
	w.catacomb.Kill(nil)
}

func (w *poolConfigWorker) Wait() error {
	return w.catacomb.Wait()
}

func (w *poolConfigWorker) loop() error {
	ctx, cancel := context.WithCancel(w.catacomb.Context(context.Background()))
	defer cancel()

	changes, err := w.service.WatchControllerConfig(ctx)
	if err != nil {
		return errors.Annotate(err, "watching controller config")
	}
	if err := w.catacomb.Add(changes); err != nil {
		return errors.Trace(err)
	}
	if _, err := eventsource.ConsumeInitialEvent[[]string](ctx, changes); err != nil {
		return errors.Annotate(err, "waiting for controller config watcher")
	}
	for {
		cfg, err := w.service.ControllerConfig(ctx)
		if err != nil {
			return errors.Annotate(err, "getting controller config")
		}
		if err := w.pools.SetModelConnectionLimit(cfg.ModelDBMaxConnections()); err != nil {
			return errors.Annotate(err, "setting model database connection limit")
		}
		select {
		case <-w.catacomb.Dying():
			return w.catacomb.ErrDying()
		case _, ok := <-changes.Changes():
			if !ok {
				return errors.New("controller config watcher closed")
			}
		}
	}
}
