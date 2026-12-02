package rpc_test

import (
	"context"
	"net"
	"testing"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	rpc "arch-labs/pkg/rpc"
	"arch-labs/test/mocks"
)

func TestControllerDelegatesAndPreservesBusinessError(t *testing.T) {
	backend := mocks.NewMockController(gomock.NewController(t))
	command := chat.Command{Op: "send", Token: "token", Text: "hello"}
	backend.EXPECT().Execute(gomock.Any(), command).Return(chat.Result{}, chat.Fail(chat.Conflict, "Session conflict"))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := rpc.NewServer(backend, 1)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	client, err := rpc.Dial(listener.Addr().String())
	require.NoError(t, err)
	defer client.Close()
	_, err = client.Execute(context.Background(), command)
	require.Equal(t, chat.Conflict, chat.ErrorCode(err))
}
