package service

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
)

func TestPollCancellationExpiryAndBatching(t *testing.T) {
	c, err := New(repository.NewMemory(), 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a := connect(t, c, "default", "a")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, pollErr := c.Execute(ctx, chat.Command{Op: "poll", Token: a, Timeout: time.Second})
		done <- pollErr
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.RLock()
		r := c.rooms["default"]
		c.mu.RUnlock()
		r.mu.Lock()
		waiting := r.polling[a]
		r.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("poll did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if _, err = c.Execute(context.Background(), chat.Command{Op: "poll", Token: a}); chat.ErrorCode(err) != chat.Conflict {
		t.Fatalf("duplicate poll: %v", err)
	}
	cancel()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	_, err = c.Execute(context.Background(), chat.Command{Op: "poll", Token: a, Timeout: time.Second})
	if chat.ErrorCode(err) != chat.Unauthorized {
		t.Fatalf("expiration: %v", err)
	}
	c2, err := New(repository.NewMemory(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	a = connect(t, c2, "default", "a")
	must(t, c2, chat.Command{Op: "disconnect", Token: a})
	b := connect(t, c2, "default", "b")
	must(t, c2, chat.Command{Op: "notifications", Token: b, Enabled: false})
	for i := 0; i < 40; i++ {
		must(t, c2, chat.Command{Op: "send", Token: b, Text: strings.Repeat("x", 32768)})
	}
	a = connect(t, c2, "default", "a")
	count := 0
	for count < 40 {
		r := must(t, c2, chat.Command{Op: "poll", Token: a})
		if len(r.Messages) == 0 || len(r.Messages) == 40 {
			t.Fatal("queue not batched")
		}
		for _, m := range r.Messages {
			count++
			if m.ID != int64(count) {
				t.Fatal("unordered batch")
			}
		}
	}
}

func TestCrashProcess(t *testing.T) {
	if path := os.Getenv("CHAT_CRASH_TEST_DB"); path != "" {
		s, err := repository.OpenSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		c, err := New(s, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		a := connect(t, c, "default", "offline")
		must(t, c, chat.Command{Op: "disconnect", Token: a})
		b := connect(t, c, "default", "sender")
		must(t, c, chat.Command{Op: "send", Token: b, Text: "committed before kill"})
		if _, err = os.Stdout.WriteString("READY\n"); err != nil {
			t.Fatal(err)
		}
		select {}
	}
	path := filepath.Join(t.TempDir(), "crash.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashProcess$")
	cmd.Env = append(os.Environ(), "CHAT_CRASH_TEST_DB="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		scan := bufio.NewScanner(out)
		for scan.Scan() {
			if scan.Text() == "READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("child failed before commit")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("child commit timeout")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	s, err := repository.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(s, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a := connect(t, c, "default", "offline")
	r := must(t, c, chat.Command{Op: "poll", Token: a})
	if len(r.Messages) != 1 || r.Messages[0].Text != "committed before kill" {
		t.Fatalf("crash recovery: %+v", r)
	}
}
