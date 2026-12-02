package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"arch-labs/internal/controller/service"
	"arch-labs/test/contract"
	"arch-labs/test/mocks"
)

func TestRepositoryFailureDoesNotPublishMessage(t *testing.T) {
	mock := mocks.NewMockStore(gomock.NewController(t))
	mock.EXPECT().Load().Return(map[string][]byte{}, nil)
	diskFull := errors.New("disk full")
	writes := 0
	mock.EXPECT().Save("default", gomock.Any()).DoAndReturn(func(_ string, _ []byte) error {
		writes++
		if writes == 2 {
			return diskFull
		}
		return nil
	}).AnyTimes()
	mock.EXPECT().Close().Return(nil)
	engine, err := service.New(mock, time.Minute)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	token := contract.Connect(t, engine, "default", "alice")
	_, err = engine.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: "uncommitted"})
	require.ErrorIs(t, err, diskFull)
	contract.Execute(t, engine, chat.Command{Op: "notifications", Token: token, Enabled: false})
	require.Empty(t, contract.Execute(t, engine, chat.Command{Op: "history", Token: token}).Messages)
}
