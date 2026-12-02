package contract

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"arch-labs/pkg/chat"

	"github.com/stretchr/testify/require"
)

type Factory func(*testing.T) chat.Controller

func Execute(t *testing.T, c chat.Controller, q chat.Command) chat.Result {
	t.Helper()
	result, err := c.Execute(context.Background(), q)
	require.NoError(t, err)
	return result
}
func Connect(t *testing.T, c chat.Controller, room, name string) string {
	t.Helper()
	return Execute(t, c, chat.Command{Op: "connect", Room: room, Username: name}).Token
}

func Run(t *testing.T, factory Factory) {
	t.Helper()
	t.Run("connection state", func(t *testing.T) {
		c := factory(t)
		token := Connect(t, c, "default", "alice")
		user := Execute(t, c, chat.Command{Op: "user", Token: token, Username: "alice"}).User
		require.True(t, user.Online)
		require.True(t, user.NotificationsEnabled)
		require.False(t, user.LastConnected.IsZero())
		_, err := c.Execute(context.Background(), chat.Command{Op: "connect", Username: "alice"})
		require.Equal(t, chat.Conflict, chat.ErrorCode(err))
		Execute(t, c, chat.Command{Op: "disconnect", Token: token})
		_, err = c.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: "stale"})
		require.Equal(t, chat.Unauthorized, chat.ErrorCode(err))
		observer := Connect(t, c, "default", "observer")
		user = Execute(t, c, chat.Command{Op: "user", Token: observer, Username: "alice"}).User
		require.False(t, user.Online)
	})
	t.Run("broadcast includes sender", func(t *testing.T) {
		c := factory(t)
		a := Connect(t, c, "default", "alice")
		b := Connect(t, c, "default", "bob")
		Execute(t, c, chat.Command{Op: "send", Token: b, Text: "hello Привет"})
		for _, token := range []string{a, b} {
			out := Execute(t, c, chat.Command{Op: "poll", Token: token})
			require.Len(t, out.Messages, 1)
			require.Equal(t, "bob", out.Messages[0].Sender)
			require.Equal(t, "hello Привет", out.Messages[0].Text)
			require.Empty(t, Execute(t, c, chat.Command{Op: "poll", Token: token}).Messages)
		}
	})
	t.Run("offline replay without duplicates", func(t *testing.T) {
		c := factory(t)
		a := Connect(t, c, "default", "alice")
		b := Connect(t, c, "default", "bob")
		Execute(t, c, chat.Command{Op: "disconnect", Token: a})
		for _, text := range []string{"one", "two"} {
			Execute(t, c, chat.Command{Op: "send", Token: b, Text: text})
		}
		a = Connect(t, c, "default", "alice")
		out := Execute(t, c, chat.Command{Op: "poll", Token: a})
		require.Len(t, out.Messages, 2)
		require.Equal(t, []string{"one", "two"}, []string{out.Messages[0].Text, out.Messages[1].Text})
		Execute(t, c, chat.Command{Op: "disconnect", Token: a})
		a = Connect(t, c, "default", "alice")
		require.Empty(t, Execute(t, c, chat.Command{Op: "poll", Token: a}).Messages)
	})
	t.Run("disabled notifications and ordered history", func(t *testing.T) {
		c := factory(t)
		a := Connect(t, c, "default", "alice")
		b := Connect(t, c, "default", "bob")
		_, err := c.Execute(context.Background(), chat.Command{Op: "history", Token: a})
		require.Equal(t, chat.Conflict, chat.ErrorCode(err))
		Execute(t, c, chat.Command{Op: "notifications", Token: a, Enabled: false})
		for _, text := range []string{"one", "two"} {
			Execute(t, c, chat.Command{Op: "send", Token: b, Text: text})
		}
		require.Empty(t, Execute(t, c, chat.Command{Op: "poll", Token: a}).Messages)
		history := Execute(t, c, chat.Command{Op: "history", Token: a}).Messages
		require.Len(t, history, 2)
		require.Equal(t, int64(1), history[0].ID)
		require.Equal(t, int64(2), history[1].ID)
		Execute(t, c, chat.Command{Op: "notifications", Token: a, Enabled: true})
		require.Empty(t, Execute(t, c, chat.Command{Op: "poll", Token: a}).Messages)
	})
	t.Run("room isolation and global disconnect", func(t *testing.T) {
		c := factory(t)
		a := Connect(t, c, "a", "alice")
		b := Connect(t, c, "b", "alice")
		bob := Connect(t, c, "b", "bob")
		Execute(t, c, chat.Command{Op: "send", Token: a, Text: "only a"})
		require.Empty(t, Execute(t, c, chat.Command{Op: "poll", Token: b}).Messages)
		out := Execute(t, c, chat.Command{Op: "disconnectAll", Token: a})
		require.Equal(t, 2, out.Count)
		for _, token := range []string{a, b} {
			_, err := c.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: "stale"})
			require.Equal(t, chat.Unauthorized, chat.ErrorCode(err))
		}
		Execute(t, c, chat.Command{Op: "send", Token: bob, Text: "still online"})
	})
	t.Run("concurrent integrity", func(t *testing.T) {
		c := factory(t)
		reader := Connect(t, c, "default", "reader")
		Execute(t, c, chat.Command{Op: "notifications", Token: reader, Enabled: false})
		tokens := []string{}
		for i := 0; i < 4; i++ {
			token := Connect(t, c, "default", fmt.Sprint(i))
			Execute(t, c, chat.Command{Op: "notifications", Token: token, Enabled: false})
			tokens = append(tokens, token)
		}
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		start := make(chan struct{})
		for _, token := range tokens {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for i := 0; i < 25; i++ {
					if _, err := c.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: fmt.Sprint(i)}); err != nil {
						errs <- err
						return
					}
				}
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		history := Execute(t, c, chat.Command{Op: "history", Token: reader}).Messages
		require.Len(t, history, 100)
		for i, message := range history {
			require.Equal(t, int64(i+1), message.ID)
		}
	})
	t.Run("input validation", func(t *testing.T) {
		c := factory(t)
		_, err := c.Execute(context.Background(), chat.Command{Op: "connect", Username: " "})
		require.Equal(t, chat.Invalid, chat.ErrorCode(err))
		a := Connect(t, c, "default", "alice")
		_, err = c.Execute(context.Background(), chat.Command{Op: "send", Token: a, Text: " "})
		require.Equal(t, chat.Invalid, chat.ErrorCode(err))
		_, err = c.Execute(context.Background(), chat.Command{Op: "user", Token: a, Username: "missing"})
		require.Equal(t, chat.NotFound, chat.ErrorCode(err))
	})
}
