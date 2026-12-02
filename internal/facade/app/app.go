package app

import (
	"context"
	"strings"

	"golang.org/x/sync/errgroup"

	"arch-labs/config"
	"arch-labs/internal/facade/router"
	"arch-labs/internal/facade/sharding"
	"arch-labs/pkg/chat"
	"arch-labs/pkg/rpc"
	"arch-labs/pkg/server"
)

func Run(ctx context.Context) error {
	cfg, err := config.LoadFacade()
	if err != nil {
		return err
	}
	addresses, err := cfg.Nodes()
	if err != nil {
		return err
	}
	nodes := map[string]chat.Controller{}
	clients := []*rpc.Client{}
	defer func() {
		for _, client := range clients {
			client.Close()
		}
	}()
	for id, address := range addresses {
		client, dialErr := rpc.Dial(address)
		if dialErr != nil {
			return dialErr
		}
		nodes[id] = client
		clients = append(clients, client)
	}
	shards, err := sharding.New(nodes, strings.Split(cfg.ActiveShards, ","), cfg.TopologyPath)
	if err != nil {
		return err
	}
	handler := router.New(shards)
	handler.PollTimeout = cfg.PollTimeout
	handler.SecureCookie = cfg.SecureCookie
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error { return server.HTTP(ctx, cfg.HTTPAddr, handler) })
	group.Go(func() error { return server.HTTP(ctx, cfg.AdminAddr, router.Admin(shards)) })
	group.Go(func() error { return server.HTTP(ctx, cfg.MetricsAddr, handler.Metrics()) })
	return group.Wait()
}
