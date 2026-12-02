package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
	"arch-labs/internal/facade/router"
	rpc "arch-labs/pkg/rpc"
)

func startRPC(t testing.TB, c chat.Controller, workers int) *rpc.Client {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := rpc.NewServer(c, workers)
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(s.Stop)
	client, err := rpc.Dial(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}
func engine(t testing.TB) *service.Engine {
	t.Helper()
	e, err := service.New(repository.NewMemory(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}
func request(t testing.TB, client *http.Client, url, method, path, body string, status int) []byte {
	t.Helper()
	req, err := http.NewRequest(method, url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status {
		t.Fatalf("%s %s: %d expected %d: %s", method, path, resp.StatusCode, status, b)
	}
	return b
}
func TestSharedSessionsAcrossFacades(t *testing.T) {
	e := engine(t)
	remote := startRPC(t, e, 4)
	h1, h2 := router.New(remote), router.New(remote)
	h1.PollTimeout = 10 * time.Millisecond
	h2.PollTimeout = 10 * time.Millisecond
	f1, f2 := httptest.NewServer(h1), httptest.NewServer(h2)
	defer f1.Close()
	defer f2.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	request(t, c, f1.URL, "POST", "/connect", `{"username":"alice"}`, 201)
	request(t, c, f2.URL, "POST", "/messages", `{"text":"hello Привет"}`, 204)
	data := request(t, c, f1.URL, "GET", "/notifications", "", 200)
	var messages []chat.Message
	if err := json.Unmarshal(data, &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].Text != "hello Привет" {
		t.Fatalf("%s", data)
	}
	request(t, c, f2.URL, "GET", "/notifications", "", 204)
	request(t, c, f2.URL, "GET", "/history", "", 409)
	request(t, c, f1.URL, "PUT", "/notifications", `{"enabled":false}`, 204)
	request(t, c, f2.URL, "GET", "/history", "", 200)
	request(t, c, f2.URL, "POST", "/disconnect", "", 204)
	request(t, c, f1.URL, "POST", "/messages", `{"text":"stale"}`, 401)
	request(t, c, f1.URL, "GET", "/swagger/", "", 200)
	request(t, c, f1.URL, "GET", "/swagger/doc.json", "", 200)
	metrics := httptest.NewServer(h1.Metrics())
	defer metrics.Close()
	data = request(t, c, metrics.URL, "GET", "/metrics", "", 200)
	if !bytes.Contains(data, []byte("facade_requests_total")) {
		t.Fatal("no facade metrics")
	}
}
func TestFacadeValidation(t *testing.T) {
	h := router.New(engine(t))
	h.PollTimeout = time.Millisecond
	s := httptest.NewServer(h)
	defer s.Close()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: time.Second}
	request(t, c, s.URL, "POST", "/messages", `{}`, 401)
	for _, body := range []string{`null`, `[]`, `{"username":1}`, `{"username":" "}`, `{"username":"a"} {}`, `{"username":"a","room":null}`} {
		request(t, c, s.URL, "POST", "/connect", body, 400)
	}
	request(t, c, s.URL, "POST", "/connect", fmt.Sprintf(`{"username":"%s"}`, strings.Repeat("x", 65536)), 413)
	request(t, c, s.URL, "GET", "/connect", "", 405)
	request(t, c, s.URL, "GET", "/missing", "", 404)
	request(t, c, s.URL, "POST", "/connect", `{"username":"a"}`, 201)
	request(t, c, s.URL, "POST", "/connect", `{"username":"b"}`, 409)
	request(t, c, s.URL, "PUT", "/notifications", `{"enabled":"false"}`, 400)
	request(t, c, s.URL, "GET", "/users?username=missing", "", 404)
	request(t, c, s.URL, "GET", "/users?username=", "", 400)
	request(t, c, s.URL, "POST", "/messages", `{"text":"  "}`, 400)
	request(t, c, s.URL, "POST", "/messages", `{"text":"ok"} trailing`, 400)
}
func TestRPCErrorAndPollDoNotBlockCommands(t *testing.T) {
	c := startRPC(t, engine(t), 1)
	ctx := context.Background()
	a, err := c.Execute(ctx, chat.Command{Op: "connect", Username: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		r, pollErr := c.Execute(ctx, chat.Command{Op: "poll", Token: a.Token, Timeout: 2 * time.Second})
		if pollErr == nil && (len(r.Messages) != 1 || r.Messages[0].Text != "wake") {
			pollErr = fmt.Errorf("unexpected poll: %+v", r)
		}
		done <- pollErr
	}()
	if _, err = c.Execute(ctx, chat.Command{Op: "send", Token: a.Token, Text: "wake"}); err != nil {
		t.Fatal(err)
	}
	select {
	case pollErr := <-done:
		if pollErr != nil {
			t.Fatal(pollErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll occupied command worker")
	}
	if _, err = c.Execute(ctx, chat.Command{Op: "history", Token: a.Token}); chat.ErrorCode(err) != chat.Conflict {
		t.Fatalf("error mapping %v", err)
	}
}
