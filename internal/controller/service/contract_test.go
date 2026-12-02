package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
)

func must(t *testing.T, c chat.Controller, q chat.Command) chat.Result {
	t.Helper()
	r, err := c.Execute(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func connect(t *testing.T, c chat.Controller, room, name string) string {
	t.Helper()
	return must(t, c, chat.Command{Op: "connect", Room: room, Username: name}).Token
}
func TestSQLiteRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.db")
	s, err := repository.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(s, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	a := connect(t, c, "default", "alice")
	b := connect(t, c, "default", "bob")
	must(t, c, chat.Command{Op: "disconnect", Token: a})
	must(t, c, chat.Command{Op: "send", Token: b, Text: "persisted"})
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = repository.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err = New(s, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a = connect(t, c, "default", "alice")
	r := must(t, c, chat.Command{Op: "poll", Token: a})
	if len(r.Messages) != 1 || r.Messages[0].Text != "persisted" {
		t.Fatalf("restart: %+v", r)
	}
	u := must(t, c, chat.Command{Op: "user", Token: a, Username: "bob"}).User
	if u.Online {
		t.Fatal("stale online state")
	}
}
