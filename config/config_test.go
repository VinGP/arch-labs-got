package config_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"arch-labs/config"
)

func TestEnvironment(t *testing.T) {
	t.Setenv("CONTROLLER_THREADS", "8")
	t.Setenv("SESSION_TIMEOUT", "30s")
	cfg, err := config.LoadController()
	require.NoError(t, err)
	require.Equal(t, 8, cfg.Workers)
	require.Equal(t, 30*time.Second, cfg.SessionTimeout)
	require.NoError(t, cfg.Validate())
	cfg.RPCAddr = "invalid"
	require.Error(t, cfg.Validate())
}
func TestMalformedEnvironment(t *testing.T) {
	t.Setenv("CONTROLLER_THREADS", "many")
	_, err := config.LoadController()
	require.Error(t, err)
}

func TestFacadeEnvironment(t *testing.T) {
	t.Setenv("SHARDS", "one=127.0.0.1:9091,two=127.0.0.1:9092")
	t.Setenv("ACTIVE_SHARDS", "one,two")
	cfg, err := config.LoadFacade()
	require.NoError(t, err)
	nodes, err := cfg.Nodes()
	require.NoError(t, err)
	require.Len(t, nodes, 2)
	cfg.PollTimeout = time.Minute
	require.Error(t, cfg.Validate())
}

func TestFacadeRejectsUnknownShard(t *testing.T) {
	t.Setenv("ACTIVE_SHARDS", "unknown")
	_, err := config.LoadFacade()
	require.Error(t, err)
}

func TestRequiredAddresses(t *testing.T) {
	t.Run("facade", func(t *testing.T) {
		t.Setenv("HTTP_ADDR", "")
		_, err := config.LoadFacade()
		require.Error(t, err)
	})
	t.Run("controller", func(t *testing.T) {
		t.Setenv("RPC_ADDR", "")
		_, err := config.LoadController()
		require.Error(t, err)
	})
}
