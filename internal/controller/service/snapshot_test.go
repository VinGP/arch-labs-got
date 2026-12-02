package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"

	"arch-labs/internal/controller/repository"
)

func TestSnapshotLimitRejectsWriteBeforeCommit(t *testing.T) {
	engine, err := New(repository.NewMemory(), time.Minute)
	require.NoError(t, err)
	defer engine.Close()
	token := connect(t, engine, "default", "alice")
	engine.snapshotLimit = 2048
	_, err = engine.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: strings.Repeat("x", 2048)})
	require.Equal(t, chat.Conflict, chat.ErrorCode(err))
	out := must(t, engine, chat.Command{Op: "export", Room: "default"})
	require.LessOrEqual(t, len(out.State), engine.snapshotLimit)
	must(t, engine, chat.Command{Op: "notifications", Token: token, Enabled: false})
	require.Empty(t, must(t, engine, chat.Command{Op: "history", Token: token}).Messages)
}
