package repository_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"arch-labs/internal/controller/repository"
)

func TestRepositoryContract(t *testing.T) {
	for _, kind := range []string{"memory", "sqlite"} {
		t.Run(kind, func(t *testing.T) {
			var store repository.Store = repository.NewMemory()
			if kind == "sqlite" {
				var err error
				store, err = repository.OpenSQLite(filepath.Join(t.TempDir(), "chat.db"))
				require.NoError(t, err)
			}
			defer store.Close()
			require.NoError(t, store.Save("room", []byte("first")))
			require.NoError(t, store.Save("room", []byte("second")))
			loaded, err := store.Load()
			require.NoError(t, err)
			require.Equal(t, []byte("second"), loaded["room"])
			loaded["room"][0] = 'x'
			loaded, err = store.Load()
			require.NoError(t, err)
			require.Equal(t, []byte("second"), loaded["room"])
			require.NoError(t, store.Delete("room"))
			loaded, err = store.Load()
			require.NoError(t, err)
			require.Empty(t, loaded)
		})
	}
}
