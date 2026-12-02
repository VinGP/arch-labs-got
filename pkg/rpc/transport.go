package rpc

import (
	"context"
	"errors"
	"time"

	"arch-labs/pkg/chat"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"arch-labs/pkg/proto/pb"
)

const MaxMessageBytes = 64 * 1024 * 1024

type server struct {
	pb.UnimplementedControllerServer
	controller chat.Controller
	slots      chan struct{}
}

func NewServer(c chat.Controller, workers int) *grpc.Server {
	if workers < 1 {
		workers = 32
	}
	s := grpc.NewServer(grpc.MaxRecvMsgSize(MaxMessageBytes), grpc.MaxSendMsgSize(MaxMessageBytes))
	pb.RegisterControllerServer(s, &server{controller: c, slots: make(chan struct{}, workers)})
	return s
}
func (s *server) Execute(ctx context.Context, q *pb.Command) (*pb.Result, error) {
	if q.Operation != "poll" {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	if q.TimeoutMillis < 0 || q.TimeoutMillis > 30000 {
		return nil, status.Error(codes.InvalidArgument, "Poll timeout must be between zero and 30 seconds")
	}
	r, err := s.controller.Execute(ctx, chat.Command{Op: q.Operation, Room: q.Room, Token: q.Token, Username: q.Username, Text: q.Text, Enabled: q.Enabled, Timeout: time.Duration(q.TimeoutMillis) * time.Millisecond, State: q.State})
	if err != nil {
		return nil, toStatus(err)
	}
	out := &pb.Result{Token: r.Token, Username: r.Username, Rooms: r.Rooms, State: r.State, Count: int32(r.Count)}
	if r.User != nil {
		out.User = &pb.UserState{Name: r.User.Name, Online: r.User.Online, LastConnected: timestamppb.New(r.User.LastConnected), NotificationsEnabled: r.User.NotificationsEnabled}
	}
	for _, m := range r.Messages {
		out.Messages = append(out.Messages, &pb.ChatMessage{Id: m.ID, Sender: m.Sender, Text: m.Text, SentAt: timestamppb.New(m.SentAt)})
	}
	return out, nil
}
func toStatus(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	code := codes.Internal
	switch chat.ErrorCode(err) {
	case chat.Invalid:
		code = codes.InvalidArgument
	case chat.Unauthorized:
		code = codes.Unauthenticated
	case chat.NotFound:
		code = codes.NotFound
	case chat.Conflict:
		code = codes.FailedPrecondition
	case chat.Unavailable:
		code = codes.Unavailable
	}
	if code == codes.Internal {
		return status.Error(code, "Internal controller error")
	}
	return status.Error(code, err.Error())
}

type Client struct {
	conn   *grpc.ClientConn
	client pb.ControllerClient
}

func Dial(address string) (*Client, error) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(MaxMessageBytes), grpc.MaxCallSendMsgSize(MaxMessageBytes)))
	if err != nil {
		return nil, err
	}
	return &Client{conn, pb.NewControllerClient(conn)}, nil
}
func (c *Client) Close() error { return c.conn.Close() }
func (c *Client) Execute(ctx context.Context, q chat.Command) (chat.Result, error) {
	timeout := 10 * time.Second
	if q.Op == "poll" {
		timeout += q.Timeout
	}
	if q.Op == "export" || q.Op == "import" {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := c.client.Execute(ctx, &pb.Command{Operation: q.Op, Room: q.Room, Token: q.Token, Username: q.Username, Text: q.Text, Enabled: q.Enabled, TimeoutMillis: q.Timeout.Milliseconds(), State: q.State})
	if err != nil {
		if ctx.Err() != nil {
			return chat.Result{}, ctx.Err()
		}
		code := chat.Unavailable
		switch status.Code(err) {
		case codes.InvalidArgument:
			code = chat.Invalid
		case codes.Unauthenticated:
			code = chat.Unauthorized
		case codes.NotFound:
			code = chat.NotFound
		case codes.FailedPrecondition:
			code = chat.Conflict
		}
		return chat.Result{}, chat.Fail(code, status.Convert(err).Message())
	}
	out := chat.Result{Token: r.Token, Username: r.Username, Rooms: r.Rooms, State: r.State, Count: int(r.Count), Messages: []chat.Message{}}
	if r.User != nil {
		out.User = &chat.UserState{Name: r.User.Name, Online: r.User.Online, LastConnected: r.User.LastConnected.AsTime(), NotificationsEnabled: r.User.NotificationsEnabled}
	}
	for _, m := range r.Messages {
		out.Messages = append(out.Messages, chat.Message{ID: m.Id, Sender: m.Sender, Text: m.Text, SentAt: m.SentAt.AsTime()})
	}
	return out, nil
}
