package app

import (
	"context"
	"errors"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"

	"arch-labs/config"
	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
	"arch-labs/pkg/rpc"
	"arch-labs/pkg/server"
)

func Run(ctx context.Context) (err error) {
	cfg, err := config.LoadController()
	if err != nil {
		return err
	}
	var store repository.Store
	if cfg.Storage == "memory" {
		store = repository.NewMemory()
	} else {
		store, err = repository.OpenSQLite(cfg.DB)
		if err != nil {
			return err
		}
	}
	engine, err := service.New(store, cfg.SessionTimeout)
	if err != nil {
		store.Close()
		return err
	}
	defer func() { err = errors.Join(err, engine.Close()) }()
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return server.GRPC(ctx, cfg.RPCAddr, rpc.NewServer(engine, cfg.Workers)) })
	group.Go(func() error {
		return server.HTTP(ctx, cfg.MetricsAddr, promhttp.HandlerFor(engine.Metrics.Registry, promhttp.HandlerOpts{}))
	})
	return group.Wait()
}
