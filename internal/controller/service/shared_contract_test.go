package service_test

import (
	"path/filepath"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"

	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
	"arch-labs/test/contract"
)

func TestContract(t *testing.T) {
	for _, kind := range []string{"memory", "sqlite"} {
		t.Run(kind, func(t *testing.T) {
			contract.Run(t, func(t *testing.T) chat.Controller {
				var store repository.Store = repository.NewMemory()
				if kind == "sqlite" {
					var err error
					store, err = repository.OpenSQLite(filepath.Join(t.TempDir(), "chat.db"))
					require.NoError(t, err)
				}
				engine, err := service.New(store, time.Minute)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, engine.Close()) })
				return engine
			})
		})
	}
}
