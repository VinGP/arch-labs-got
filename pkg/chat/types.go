package chat

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

type Message struct {
	ID     int64     `json:"id"`
	Sender string    `json:"sender"`
	Text   string    `json:"text"`
	SentAt time.Time `json:"sentAt"`
}
type UserState struct {
	Name                 string    `json:"name"`
	Online               bool      `json:"online"`
	LastConnected        time.Time `json:"lastConnected"`
	NotificationsEnabled bool      `json:"notificationsEnabled"`
}
type Command struct {
	Op, Room, Token, Username, Text string
	Enabled                         bool
	Timeout                         time.Duration
	State                           []byte
}
type Result struct {
	Token, Username string
	User            *UserState
	Messages        []Message
	Rooms           []string
	State           []byte
	Count           int
}

//go:generate go run go.uber.org/mock/mockgen -source=types.go -destination=../../test/mocks/controller.go -package=mocks Controller

type Controller interface {
	Execute(context.Context, Command) (Result, error)
}

const MaxSnapshotBytes = 48 * 1024 * 1024

type Code int

const (
	Invalid      Code = 400
	Unauthorized Code = 401
	NotFound     Code = 404
	Conflict     Code = 409
	Unavailable  Code = 503
)

type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string          { return e.Message }
func Fail(code Code, text string) error { return &Error{code, text} }
func ErrorCode(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return 500
}
func RoomName(room string) string {
	if room == "" {
		return "default"
	}
	return room
}
func TokenRoom(token string) (string, error) {
	p, secret, ok := strings.Cut(token, ".")
	b, err := base64.RawURLEncoding.DecodeString(p)
	if !ok || err != nil || len(b) == 0 || len(secret) != 32 {
		return "", Fail(Unauthorized, "Session is missing or expired")
	}
	return string(b), nil
}
