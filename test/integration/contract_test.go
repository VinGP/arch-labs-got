package integration

import (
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

func TestLayerContracts(t *testing.T) {
	for _, storeKind := range []string{"memory", "sqlite"} {
		for _, layer := range []string{"controller", "facade", "facade-grpc", "sharded"} {
			t.Run(layer+"/"+storeKind, func(t *testing.T) {
				contract.Run(t, func(t *testing.T) chat.Controller {
					newEngine := func() chat.Controller {
						var store repository.Store = repository.NewMemory()
						if storeKind == "sqlite" {
							var err error
							store, err = repository.OpenSQLite(filepath.Join(t.TempDir(), "chat.db"))
							require.NoError(t, err)
						}
						engine, err := service.New(store, time.Minute)
						require.NoError(t, err)
						t.Cleanup(func() { require.NoError(t, engine.Close()) })
						return engine
					}
					backend := newEngine()
					switch layer {
					case "controller":
						return startRPC(t, backend, 4)
					case "facade":
						return testutil.HTTP(t, backend)
					case "facade-grpc":
						return testutil.HTTP(t, startRPC(t, backend, 4))
					case "sharded":
						nodes := map[string]chat.Controller{"one": startRPC(t, backend, 4), "two": startRPC(t, newEngine(), 4)}
						cluster, err := sharding.New(nodes, []string{"one", "two"}, filepath.Join(t.TempDir(), "topology.json"))
						require.NoError(t, err)
						return testutil.HTTP(t, cluster)
					default:
						panic("unreachable layer")
					}
				})
			})
		}
	}
}
