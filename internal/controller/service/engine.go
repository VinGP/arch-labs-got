package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
)

type session struct {
	Username   string
	LastActive time.Time
}
type state struct {
	Users    map[string]chat.UserState
	Messages []chat.Message
	Pending  map[string][]chat.Message
	Sessions map[string]session
}

func emptyState() state {
	return state{Users: map[string]chat.UserState{}, Messages: []chat.Message{}, Pending: map[string][]chat.Message{}, Sessions: map[string]session{}}
}

type room struct {
	mu      sync.Mutex
	state   state
	changed chan struct{}
	polling map[string]bool
	closed  bool
}

func newRoom(s state) *room {
	return &room{state: s, changed: make(chan struct{}), polling: map[string]bool{}}
}
func (r *room) notify() { close(r.changed); r.changed = make(chan struct{}) }

type Engine struct {
	mu            sync.RWMutex
	rooms         map[string]*room
	store         repository.Store
	storeMu       sync.Mutex
	ttl           time.Duration
	closed        bool
	stop          chan struct{}
	done          chan struct{}
	Metrics       *Metrics
	snapshotLimit int
}

func New(store repository.Store, ttl time.Duration) (*Engine, error) {
	if ttl <= 0 {
		return nil, chat.Fail(chat.Invalid, "Positive session timeout required")
	}
	e := &Engine{rooms: map[string]*room{}, store: store, ttl: ttl, stop: make(chan struct{}), done: make(chan struct{}), Metrics: NewMetrics(), snapshotLimit: chat.MaxSnapshotBytes}
	all, err := store.Load()
	if err != nil {
		return nil, err
	}
	for name, b := range all {
		var s state
		if err = json.Unmarshal(b, &s); err != nil {
			return nil, fmt.Errorf("load room %s: %w", name, err)
		}
		if err = validateState(name, s); err != nil {
			return nil, err
		}
		s.Sessions = map[string]session{}
		for name, u := range s.Users {
			u.Online = false
			s.Users[name] = u
		}
		b, err = json.Marshal(s)
		if err != nil {
			return nil, err
		}
		if err = store.Save(name, b); err != nil {
			return nil, err
		}
		e.rooms[name] = newRoom(s)
	}
	go e.expire()
	return e, nil
}

// shortcut: запись растёт с историей; для больших чатов нужны отдельные таблицы.
func (e *Engine) update(name string, r *room, fn func(*state) (chat.Result, error)) (chat.Result, error) {
	b, err := json.Marshal(r.state)
	if err != nil {
		return chat.Result{}, err
	}
	var next state
	if err = json.Unmarshal(b, &next); err != nil {
		return chat.Result{}, err
	}
	out, err := fn(&next)
	if err != nil {
		return chat.Result{}, err
	}
	b, err = json.Marshal(next)
	if err != nil {
		return chat.Result{}, err
	}
	if len(b) > e.snapshotLimit {
		return chat.Result{}, chat.Fail(chat.Conflict, "Room snapshot exceeds migration limit")
	}
	e.storeMu.Lock()
	err = e.store.Save(name, b)
	e.storeMu.Unlock()
	if err != nil {
		return chat.Result{}, err
	}
	e.Metrics.Active.Add(float64(len(next.Sessions) - len(r.state.Sessions)))
	r.state = next
	r.notify()
	return out, nil
}
func validText(s string) bool { return strings.TrimSpace(s) != "" }
func (e *Engine) Execute(ctx context.Context, q chat.Command) (out chat.Result, err error) {
	start := time.Now()
	defer func() {
		e.Metrics.Duration.WithLabelValues(q.Op).Observe(time.Since(start).Seconds())
		if err != nil {
			e.Metrics.Errors.WithLabelValues(q.Op).Inc()
		} else {
			e.Metrics.Requests.Inc()
		}
	}()
	if err = ctx.Err(); err != nil {
		return out, err
	}
	if q.Op == "disconnectAll" && q.Token != "" {
		user, lookupErr := e.Execute(ctx, chat.Command{Op: "username", Token: q.Token})
		if lookupErr != nil {
			return out, lookupErr
		}
		q.Username = user.Username
	}
	if q.Op == "rooms" || q.Op == "export" || q.Op == "import" || q.Op == "drop" || q.Op == "disconnectAll" {
		return e.manage(q)
	}
	name := chat.RoomName(q.Room)
	if q.Op != "connect" {
		name, err = chat.TokenRoom(q.Token)
		if err != nil {
			return out, err
		}
	}
	if !validText(name) || len(name) > 128 {
		return out, chat.Fail(chat.Invalid, "Room must contain 1..128 bytes")
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return out, chat.Fail(chat.Unavailable, "chat.Controller is closed")
	}
	r := e.rooms[name]
	if r == nil && q.Op == "connect" {
		r = newRoom(emptyState())
		e.rooms[name] = r
	}
	e.mu.Unlock()
	if r == nil {
		return out, chat.Fail(chat.Unauthorized, "Session is missing or expired")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return out, chat.Fail(chat.Unavailable, "Room is closed")
	}
	if q.Op == "connect" {
		if !validText(q.Username) || len(q.Username) > 4096 {
			return out, chat.Fail(chat.Invalid, "Username must contain 1..4096 bytes")
		}
		return e.update(name, r, func(s *state) (chat.Result, error) {
			u, exists := s.Users[q.Username]
			if exists && u.Online {
				return chat.Result{}, chat.Fail(chat.Conflict, "User is already connected")
			}
			if !exists {
				u = chat.UserState{Name: q.Username, NotificationsEnabled: true}
			}
			u.Online = true
			u.LastConnected = time.Now().UTC()
			s.Users[u.Name] = u
			var secret [16]byte
			if _, err := rand.Read(secret[:]); err != nil {
				return chat.Result{}, err
			}
			token := base64.RawURLEncoding.EncodeToString([]byte(name)) + "." + hex.EncodeToString(secret[:])
			s.Sessions[token] = session{u.Name, time.Now()}
			return chat.Result{Token: token, User: &u}, nil
		})
	}
	sess, ok := r.state.Sessions[q.Token]
	if !ok || time.Since(sess.LastActive) >= e.ttl {
		return out, chat.Fail(chat.Unauthorized, "Session is missing or expired")
	}
	sess.LastActive = time.Now()
	r.state.Sessions[q.Token] = sess
	switch q.Op {
	case "username":
		return chat.Result{Username: sess.Username}, nil
	case "user":
		if !validText(q.Username) {
			return out, chat.Fail(chat.Invalid, "Username must not be blank")
		}
		u, ok := r.state.Users[q.Username]
		if !ok {
			return out, chat.Fail(chat.NotFound, "Unknown user")
		}
		return chat.Result{User: &u}, nil
	case "history":
		if r.state.Users[sess.Username].NotificationsEnabled {
			return out, chat.Fail(chat.Conflict, "Disable notifications before requesting history")
		}
		return chat.Result{Messages: append([]chat.Message{}, r.state.Messages...)}, nil
	case "send":
		if !validText(q.Text) || len(q.Text) > 64*1024 {
			return out, chat.Fail(chat.Invalid, "chat.Message must contain 1..65536 bytes")
		}
		return e.update(name, r, func(s *state) (chat.Result, error) {
			m := chat.Message{ID: int64(len(s.Messages) + 1), Sender: sess.Username, Text: q.Text, SentAt: time.Now().UTC()}
			s.Messages = append(s.Messages, m)
			for name, u := range s.Users {
				if u.NotificationsEnabled {
					s.Pending[name] = append(s.Pending[name], m)
				}
			}
			return chat.Result{}, nil
		})
	case "notifications":
		return e.update(name, r, func(s *state) (chat.Result, error) {
			u := s.Users[sess.Username]
			u.NotificationsEnabled = q.Enabled
			s.Users[u.Name] = u
			return chat.Result{}, nil
		})
	case "disconnect":
		return e.update(name, r, func(s *state) (chat.Result, error) { disconnect(s, q.Token); return chat.Result{}, nil })
	case "poll":
		return e.poll(ctx, name, r, q, sess.Username)
	default:
		return out, chat.Fail(chat.Invalid, "Unknown operation")
	}
}
func disconnect(s *state, token string) {
	sess := s.Sessions[token]
	delete(s.Sessions, token)
	u := s.Users[sess.Username]
	u.Online = false
	u.LastConnected = time.Now().UTC()
	s.Users[u.Name] = u
}
func (e *Engine) poll(ctx context.Context, name string, r *room, q chat.Command, username string) (chat.Result, error) {
	if q.Timeout < 0 || q.Timeout > 30*time.Second {
		return chat.Result{}, chat.Fail(chat.Invalid, "Poll timeout must be between zero and 30 seconds")
	}
	if r.polling[q.Token] {
		return chat.Result{}, chat.Fail(chat.Conflict, "A notification poll is already pending")
	}
	r.polling[q.Token] = true
	defer delete(r.polling, q.Token)
	timer := time.NewTimer(q.Timeout)
	defer timer.Stop()
	for {
		if r.closed {
			return chat.Result{}, chat.Fail(chat.Unavailable, "Room is closed")
		}
		if _, ok := r.state.Sessions[q.Token]; !ok {
			return chat.Result{}, chat.Fail(chat.Unauthorized, "Session is missing or expired")
		}
		if err := ctx.Err(); err != nil {
			return chat.Result{}, err
		}
		queue := r.state.Pending[username]
		if r.state.Users[username].NotificationsEnabled && len(queue) > 0 {
			count, bytes := 0, 0
			for _, m := range queue {
				size := len(m.Text) + len(m.Sender) + 64
				if bytes+size > 1024*1024 {
					break
				}
				count++
				bytes += size
			}
			if count == 0 {
				return chat.Result{}, chat.Fail(chat.Conflict, "Notification exceeds response limit")
			}
			out, err := e.update(name, r, func(s *state) (chat.Result, error) {
				batch := append([]chat.Message{}, s.Pending[username][:count]...)
				s.Pending[username] = s.Pending[username][count:]
				return chat.Result{Messages: batch}, nil
			})
			if err == nil {
				e.Metrics.Notifications.Add(float64(count))
			}
			return out, err
		}
		if q.Timeout == 0 {
			return chat.Result{Messages: []chat.Message{}}, nil
		}
		signal := r.changed
		r.mu.Unlock()
		var err error
		timeout := false
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-timer.C:
			timeout = true
		case <-signal:
		}
		r.mu.Lock()
		if err != nil {
			return chat.Result{}, err
		}
		if timeout {
			return chat.Result{Messages: []chat.Message{}}, nil
		}
	}
}
func (e *Engine) expire() {
	defer close(e.done)
	tick := time.NewTicker(max(time.Millisecond, min(e.ttl/2, 250*time.Millisecond)))
	defer tick.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-tick.C:
			e.mu.RLock()
			for name, r := range e.rooms {
				r.mu.Lock()
				expired := false
				for _, s := range r.state.Sessions {
					if time.Since(s.LastActive) >= e.ttl {
						expired = true
						break
					}
				}
				if expired {
					_, err := e.update(name, r, func(s *state) (chat.Result, error) {
						for token, sess := range s.Sessions {
							if time.Since(sess.LastActive) >= e.ttl {
								disconnect(s, token)
							}
						}
						return chat.Result{}, nil
					})
					if err != nil {
						e.Metrics.Errors.WithLabelValues("expire").Inc()
					}
				}
				r.mu.Unlock()
			}
			e.mu.RUnlock()
		}
	}
}
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	close(e.stop)
	e.mu.Unlock()
	<-e.done
	e.mu.Lock()
	defer e.mu.Unlock()
	var failure error
	for name, r := range e.rooms {
		r.mu.Lock()
		_, err := e.update(name, r, func(s *state) (chat.Result, error) {
			for token := range s.Sessions {
				disconnect(s, token)
			}
			return chat.Result{}, nil
		})
		if err != nil {
			failure = err
		}
		r.closed = true
		r.notify()
		r.mu.Unlock()
	}
	if err := e.store.Close(); err != nil {
		failure = err
	}
	return failure
}
func validateState(name string, s state) error {
	if s.Users == nil || s.Sessions == nil || s.Pending == nil {
		return chat.Fail(chat.Invalid, "Invalid room snapshot")
	}
	for i, m := range s.Messages {
		if m.ID != int64(i+1) || !validText(m.Text) || s.Users[m.Sender].Name != m.Sender {
			return chat.Fail(chat.Invalid, "Corrupt message history")
		}
	}
	for user, queue := range s.Pending {
		if _, ok := s.Users[user]; !ok {
			return chat.Fail(chat.Invalid, "Unknown notification recipient")
		}
		var prev int64
		for _, m := range queue {
			if m.ID <= prev || m.ID > int64(len(s.Messages)) || s.Messages[m.ID-1] != m {
				return chat.Fail(chat.Invalid, "Corrupt notification queue")
			}
			prev = m.ID
		}
	}
	for token, sess := range s.Sessions {
		room, err := chat.TokenRoom(token)
		u, ok := s.Users[sess.Username]
		if err != nil || room != name || !ok || !u.Online {
			return chat.Fail(chat.Invalid, "Corrupt session")
		}
	}
	return nil
}
func (e *Engine) manage(q chat.Command) (chat.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return chat.Result{}, chat.Fail(chat.Unavailable, "chat.Controller is closed")
	}
	if q.Op == "rooms" {
		names := make([]string, 0, len(e.rooms))
		for name := range e.rooms {
			names = append(names, name)
		}
		sort.Strings(names)
		return chat.Result{Rooms: names}, nil
	}
	if q.Op == "disconnectAll" {
		count := 0
		for name, r := range e.rooms {
			r.mu.Lock()
			n := 0
			for _, s := range r.state.Sessions {
				if s.Username == q.Username {
					n++
				}
			}
			if n > 0 {
				_, err := e.update(name, r, func(s *state) (chat.Result, error) {
					for token, sess := range s.Sessions {
						if sess.Username == q.Username {
							disconnect(s, token)
						}
					}
					return chat.Result{}, nil
				})
				if err != nil {
					r.mu.Unlock()
					return chat.Result{}, err
				}
				count += n
			}
			r.mu.Unlock()
		}
		return chat.Result{Count: count}, nil
	}
	name := chat.RoomName(q.Room)
	r := e.rooms[name]
	switch q.Op {
	case "export":
		if r == nil {
			return chat.Result{}, chat.Fail(chat.NotFound, "Unknown room")
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		b, err := json.Marshal(r.state)
		return chat.Result{State: b}, err
	case "import":
		if len(q.State) > e.snapshotLimit {
			return chat.Result{}, chat.Fail(chat.Conflict, "Room snapshot exceeds migration limit")
		}
		var s state
		if err := json.Unmarshal(q.State, &s); err != nil {
			return chat.Result{}, chat.Fail(chat.Invalid, "Invalid snapshot JSON")
		}
		if err := validateState(name, s); err != nil {
			return chat.Result{}, err
		}
		if r != nil {
			r.mu.Lock()
			defer r.mu.Unlock()
		}
		e.storeMu.Lock()
		err := e.store.Save(name, q.State)
		e.storeMu.Unlock()
		if err != nil {
			return chat.Result{}, err
		}
		if r == nil {
			e.rooms[name] = newRoom(s)
			e.Metrics.Active.Add(float64(len(s.Sessions)))
		} else {
			e.Metrics.Active.Add(float64(len(s.Sessions) - len(r.state.Sessions)))
			r.state = s
			r.notify()
		}
		return chat.Result{}, nil
	case "drop":
		if r == nil {
			return chat.Result{}, nil
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		e.storeMu.Lock()
		err := e.store.Delete(name)
		e.storeMu.Unlock()
		if err != nil {
			return chat.Result{}, err
		}
		e.Metrics.Active.Sub(float64(len(r.state.Sessions)))
		r.state = emptyState()
		r.closed = true
		r.notify()
		delete(e.rooms, name)
		return chat.Result{}, nil
	}
	return chat.Result{}, chat.Fail(chat.Invalid, "Unknown operation")
}
