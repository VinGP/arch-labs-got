package testutil

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/facade/router"
)

type HTTPClient struct {
	url    string
	client *http.Client
}

func HTTP(t testing.TB, c chat.Controller) *HTTPClient {
	t.Helper()
	handler := router.New(c)
	handler.PollTimeout = time.Millisecond
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	return &HTTPClient{server.URL, client}
}
func (c *HTTPClient) Execute(ctx context.Context, q chat.Command) (chat.Result, error) {
	method, path := http.MethodPost, ""
	var payload any
	switch q.Op {
	case "connect":
		path = "/connect"
		payload = router.ConnectRequest{Username: q.Username, Room: q.Room}
	case "send":
		path = "/messages"
		payload = router.MessageRequest{Text: q.Text}
	case "notifications":
		method = http.MethodPut
		path = "/notifications"
		payload = router.NotificationsRequest{Enabled: q.Enabled}
	case "poll":
		method = http.MethodGet
		path = "/notifications"
	case "history":
		method = http.MethodGet
		path = "/history"
	case "user":
		method = http.MethodGet
		path = "/users?username=" + url.QueryEscape(q.Username)
	case "disconnect":
		path = "/disconnect"
	case "disconnectAll":
		path = "/disconnect-all"
	default:
		return chat.Result{}, fmt.Errorf("unsupported HTTP test operation: %s", q.Op)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return chat.Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, bytes.NewReader(body))
	if err != nil {
		return chat.Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if q.Token != "" {
		req.AddCookie(&http.Cookie{Name: "JSESSIONID", Value: q.Token})
	}
	response, err := c.client.Do(req)
	if err != nil {
		return chat.Result{}, err
	}
	defer response.Body.Close()
	if response.StatusCode >= 400 {
		var message router.ErrorResponse
		if err = json.NewDecoder(response.Body).Decode(&message); err != nil {
			return chat.Result{}, err
		}
		return chat.Result{}, chat.Fail(chat.Code(response.StatusCode), message.Error)
	}
	out := chat.Result{}
	switch q.Op {
	case "connect":
		for _, cookie := range response.Cookies() {
			if cookie.Name == "JSESSIONID" {
				out.Token = cookie.Value
			}
		}
		out.User = &chat.UserState{}
		err = json.NewDecoder(response.Body).Decode(out.User)
	case "user":
		out.User = &chat.UserState{}
		err = json.NewDecoder(response.Body).Decode(out.User)
	case "history", "poll":
		out.Messages = []chat.Message{}
		if response.StatusCode == 200 {
			err = json.NewDecoder(response.Body).Decode(&out.Messages)
		}
	case "disconnectAll":
		var body router.DisconnectResponse
		err = json.NewDecoder(response.Body).Decode(&body)
		out.Count = body.Disconnected
	}
	return out, err
}
