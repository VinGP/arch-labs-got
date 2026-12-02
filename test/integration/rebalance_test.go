package integration

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"

	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
	"arch-labs/internal/facade/sharding"
	"arch-labs/test/contract"
	"arch-labs/test/testutil"
)

func TestEvacuateSQLiteShardOverGRPC(t *testing.T) {
	nodes := map[string]chat.Controller{}
	for _, id := range []string{"one", "two"} {
		store, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "chat.db"))
		require.NoError(t, err)
		engine, err := service.New(store, time.Minute)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, engine.Close()) })
		nodes[id] = startRPC(t, engine, 4)
	}
	cluster, err := sharding.New(nodes, []string{"one"}, filepath.Join(t.TempDir(), "topology.json"))
	require.NoError(t, err)
	facade := testutil.HTTP(t, cluster)
	offline := contract.Connect(t, facade, "default", "offline")
	contract.Execute(t, facade, chat.Command{Op: "disconnect", Token: offline})
	token := contract.Connect(t, facade, "default", "alice")
	contract.Execute(t, facade, chat.Command{Op: "send", Token: token, Text: "before migration"})
	require.NoError(t, cluster.Rebalance(context.Background(), []string{"two"}))
	contract.Execute(t, facade, chat.Command{Op: "send", Token: token, Text: "after migration"})
	contract.Execute(t, facade, chat.Command{Op: "notifications", Token: token, Enabled: false})
	history := contract.Execute(t, facade, chat.Command{Op: "history", Token: token}).Messages
	require.Len(t, history, 2)
	offline = contract.Connect(t, facade, "default", "offline")
	messages := contract.Execute(t, facade, chat.Command{Op: "poll", Token: offline}).Messages
	require.Equal(t, history, messages)
	remaining := contract.Execute(t, nodes["one"], chat.Command{Op: "rooms"}).Rooms
	require.Empty(t, remaining)
}
