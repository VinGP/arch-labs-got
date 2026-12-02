package sharding

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
)

func call(t *testing.T, c chat.Controller, q chat.Command) chat.Result {
	t.Helper()
	r, err := c.Execute(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSyncFailureStopsRequestsUntilRestart(t *testing.T) {
	n := nodes(t)
	path := filepath.Join(t.TempDir(), "topology.json")
	r, err := New(n, []string{"one"}, path)
	if err != nil {
		t.Fatal(err)
	}
	token := call(t, r, chat.Command{Op: "connect", Username: "alice"}).Token
	call(t, r, chat.Command{Op: "send", Token: token, Text: "before"})
	r.syncDir = func(string) error { return errors.New("sync failed") }
	if err = r.Rebalance(context.Background(), []string{"two"}); err == nil {
		t.Fatal("ожидалась ошибка синхронизации")
	}
	_, err = r.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: "must not commit"})
	if chat.ErrorCode(err) != chat.Unavailable {
		t.Fatalf("запись после неопределённого коммита: %v", err)
	}
	restarted, err := New(n, []string{"one"}, path)
	if err != nil {
		t.Fatal(err)
	}
	call(t, restarted, chat.Command{Op: "notifications", Token: token, Enabled: false})
	if len(call(t, restarted, chat.Command{Op: "history", Token: token}).Messages) != 1 {
		t.Fatal("неверная история после восстановления топологии")
	}
}
func nodes(t *testing.T) map[string]chat.Controller {
	t.Helper()
	n := map[string]chat.Controller{}
	for _, id := range []string{"one", "two", "three"} {
		e, err := service.New(repository.NewMemory(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.Close() })
		n[id] = e
	}
	return n
}
func TestRebalanceDuringRequests(t *testing.T) {
	n := nodes(t)
	r, err := New(n, []string{"one"}, filepath.Join(t.TempDir(), "topology.json"))
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	receivers := map[string]string{}
	for i := 0; i < 12; i++ {
		name := fmt.Sprint("room-", i)
		receivers[name] = call(t, r, chat.Command{Op: "connect", Room: name, Username: "offline"}).Token
		call(t, r, chat.Command{Op: "disconnect", Token: receivers[name]})
		tokens[name] = call(t, r, chat.Command{Op: "connect", Room: name, Username: "sender"}).Token
		call(t, r, chat.Command{Op: "notifications", Token: tokens[name], Enabled: false})
	}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	start := make(chan struct{})
	ready := make(chan struct{}, len(tokens))
	resume := make(chan struct{})
	for _, token := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 30; i++ {
				if _, err := r.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: fmt.Sprint(i)}); err != nil {
					errs <- err
					return
				}
				if i == 4 {
					ready <- struct{}{}
					<-resume
				}
			}
		}()
	}
	close(start)
	for range tokens {
		select {
		case <-ready:
		case err := <-errs:
			t.Fatal(err)
		case <-time.After(10 * time.Second):
			t.Fatal("send progress timeout")
		}
	}
	close(resume)
	for _, active := range [][]string{{"one", "two"}, {"one", "two", "three"}, {"two", "three"}, {"three"}} {
		if err := r.Rebalance(context.Background(), active); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for name, token := range tokens {
		h := call(t, r, chat.Command{Op: "history", Token: token}).Messages
		if len(h) != 30 {
			t.Fatalf("%s lost messages: %d", name, len(h))
		}
		for i, m := range h {
			if m.ID != int64(i+1) || m.Text != fmt.Sprint(i) {
				t.Fatalf("%s corrupt history", name)
			}
		}
		recipient := call(t, r, chat.Command{Op: "connect", Room: name, Username: "offline"}).Token
		msgs := call(t, r, chat.Command{Op: "poll", Token: recipient}).Messages
		if len(msgs) != 30 {
			t.Fatalf("%s lost pending notifications: %d", name, len(msgs))
		}
	}
	for _, id := range []string{"one", "two"} {
		if rooms := call(t, n[id], chat.Command{Op: "rooms"}).Rooms; len(rooms) != 0 {
			t.Fatalf("%s not evacuated: %v", id, rooms)
		}
	}
}
func TestDisconnectAllAndRestartTopology(t *testing.T) {
	n := nodes(t)
	path := filepath.Join(t.TempDir(), "topology.json")
	r, err := New(n, []string{"one", "two"}, path)
	if err != nil {
		t.Fatal(err)
	}
	a := call(t, r, chat.Command{Op: "connect", Room: "a", Username: "alice"}).Token
	b := call(t, r, chat.Command{Op: "connect", Room: "b", Username: "alice"}).Token
	bob := call(t, r, chat.Command{Op: "connect", Room: "a", Username: "bob"}).Token
	if err = r.Rebalance(context.Background(), []string{"three"}); err != nil {
		t.Fatal(err)
	}
	r, err = New(n, []string{"one"}, path)
	if err != nil {
		t.Fatal(err)
	}
	out := call(t, r, chat.Command{Op: "disconnectAll", Token: a})
	if out.Count != 2 {
		t.Fatalf("disconnected %d", out.Count)
	}
	for _, token := range []string{a, b} {
		if _, err := r.Execute(context.Background(), chat.Command{Op: "send", Token: token, Text: "stale"}); chat.ErrorCode(err) != chat.Unauthorized {
			t.Fatalf("still connected: %v", err)
		}
	}
	call(t, r, chat.Command{Op: "send", Token: bob, Text: "unaffected"})
}

type failingNode struct{ chat.Controller }

func (f failingNode) Execute(ctx context.Context, q chat.Command) (chat.Result, error) {
	if q.Op == "import" {
		return chat.Result{}, fmt.Errorf("disk full")
	}
	return f.Controller.Execute(ctx, q)
}
func TestFailedTransferKeepsSource(t *testing.T) {
	n := nodes(t)
	n["two"] = failingNode{n["two"]}
	r, err := New(n, []string{"one"}, "")
	if err != nil {
		t.Fatal(err)
	}
	token := call(t, r, chat.Command{Op: "connect", Username: "alice"}).Token
	call(t, r, chat.Command{Op: "send", Token: token, Text: "before"})
	if err := r.Rebalance(context.Background(), []string{"two"}); err == nil {
		t.Fatal("expected transfer failure")
	}
	call(t, r, chat.Command{Op: "send", Token: token, Text: "after"})
	call(t, r, chat.Command{Op: "notifications", Token: token, Enabled: false})
	if len(call(t, r, chat.Command{Op: "history", Token: token}).Messages) != 2 {
		t.Fatal("lost source state")
	}
}
