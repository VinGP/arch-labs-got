package server_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"arch-labs/pkg/server"
)

func TestServersStopOnCancellation(t *testing.T) {
	for _, protocol := range []string{"http", "grpc"} {
		t.Run(protocol, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				if protocol == "http" {
					done <- server.HTTP(ctx, "127.0.0.1:0", http.NewServeMux())
				} else {
					done <- server.GRPC(ctx, "127.0.0.1:0", grpc.NewServer())
				}
			}()
			cancel()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				t.Fatal("сервер не остановился")
			}
		})
	}
}
