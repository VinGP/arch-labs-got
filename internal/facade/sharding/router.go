package sharding

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"arch-labs/pkg/chat"
)

type Topology struct {
	Active []string          `json:"shards"`
	Owners map[string]string `json:"owners"`
}
type Router struct {
	mu       sync.RWMutex
	nodes    map[string]chat.Controller
	topology Topology
	path     string
	syncDir  func(string) error
	failure  error
}

func New(nodes map[string]chat.Controller, active []string, path string) (*Router, error) {
	r := &Router{nodes: nodes, path: path, syncDir: syncDir, topology: Topology{Active: append([]string{}, active...), Owners: map[string]string{}}}
	if path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			if err = json.Unmarshal(b, &r.topology); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := r.validate(r.topology.Active); err != nil {
		return nil, err
	}
	if r.topology.Owners == nil {
		return nil, chat.Fail(chat.Invalid, "Missing room owners")
	}
	for _, node := range r.topology.Owners {
		if nodes[node] == nil {
			return nil, fmt.Errorf("unknown persisted shard %q", node)
		}
	}
	if err := r.save(r.topology); err != nil {
		return nil, err
	}
	return r, nil
}
func (r *Router) validate(active []string) error {
	if len(active) == 0 {
		return chat.Fail(chat.Invalid, "At least one shard is required")
	}
	seen := map[string]bool{}
	for _, id := range active {
		if r.nodes[id] == nil || seen[id] {
			return chat.Fail(chat.Invalid, "Unknown or duplicate shard: "+id)
		}
		seen[id] = true
	}
	return nil
}
func Owner(room string, nodes []string) string {
	best := ""
	var score uint64
	for _, id := range nodes {
		sum := sha256.Sum256([]byte(room + "\x00" + id))
		v := binary.BigEndian.Uint64(sum[:8])
		if best == "" || v > score || (v == score && id < best) {
			best = id
			score = v
		}
	}
	return best
}
func clone(t Topology) Topology {
	out := Topology{Active: append([]string{}, t.Active...), Owners: map[string]string{}}
	for room, id := range t.Owners {
		out.Owners[room] = id
	}
	return out
}
func (r *Router) save(t Topology) error {
	if r.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(r.path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(r.path), "topology-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, r.path); err != nil {
		return err
	}
	if err = r.syncDir(filepath.Dir(r.path)); err != nil {
		// После rename владелец на диске уже мог измениться.
		r.failure = chat.Fail(chat.Unavailable, "Не удалось синхронизировать топологию; перезапустите фасад")
		return r.failure
	}
	return nil
}
func (r *Router) Topology() Topology { r.mu.RLock(); defer r.mu.RUnlock(); return clone(r.topology) }
func (r *Router) Execute(ctx context.Context, q chat.Command) (chat.Result, error) {
	name := chat.RoomName(q.Room)
	var err error
	if q.Op == "connect" && (strings.TrimSpace(name) == "" || len(name) > 128 || strings.TrimSpace(q.Username) == "" || len(q.Username) > 4096) {
		return chat.Result{}, chat.Fail(chat.Invalid, "Invalid room or username")
	}
	if q.Op != "connect" {
		name, err = chat.TokenRoom(q.Token)
		if err != nil {
			return chat.Result{}, err
		}
	}
	r.mu.RLock()
	if r.failure != nil {
		r.mu.RUnlock()
		return chat.Result{}, r.failure
	}
	_, exists := r.topology.Owners[name]
	r.mu.RUnlock()
	if !exists {
		if q.Op != "connect" {
			return chat.Result{}, chat.Fail(chat.Unauthorized, "Session is missing or expired")
		}
		r.mu.Lock()
		if r.failure != nil {
			r.mu.Unlock()
			return chat.Result{}, r.failure
		}
		if _, ok := r.topology.Owners[name]; !ok {
			next := clone(r.topology)
			next.Owners[name] = Owner(name, next.Active)
			if err = r.save(next); err != nil {
				r.mu.Unlock()
				return chat.Result{}, err
			}
			r.topology = next
		}
		r.mu.Unlock()
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.failure != nil {
		return chat.Result{}, r.failure
	}
	id := r.topology.Owners[name]
	if q.Op == "disconnectAll" {
		user, err := r.nodes[id].Execute(ctx, chat.Command{Op: "username", Token: q.Token})
		if err != nil {
			return chat.Result{}, err
		}
		type reply struct {
			r chat.Result
			e error
		}
		live := map[string]chat.Controller{}
		for _, id := range r.topology.Active {
			live[id] = r.nodes[id]
		}
		for _, id := range r.topology.Owners {
			live[id] = r.nodes[id]
		}
		replies := make(chan reply, len(live))
		for _, node := range live {
			go func() {
				out, e := node.Execute(ctx, chat.Command{Op: "disconnectAll", Username: user.Username})
				replies <- reply{out, e}
			}()
		}
		count := 0
		var failures []error
		for range live {
			out := <-replies
			if out.e != nil {
				failures = append(failures, out.e)
			} else {
				count += out.r.Count
			}
		}
		return chat.Result{Count: count}, errors.Join(failures...)
	}
	switch q.Op {
	case "connect", "send", "notifications", "history", "user", "poll", "disconnect", "username":
		return r.nodes[id].Execute(ctx, q)
	default:
		return chat.Result{}, chat.Fail(chat.Invalid, "Unknown public operation")
	}
}
func (r *Router) Rebalance(ctx context.Context, active []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil {
		return r.failure
	}
	if err := r.validate(active); err != nil {
		return err
	}
	rooms := make([]string, 0, len(r.topology.Owners))
	for name := range r.topology.Owners {
		rooms = append(rooms, name)
	}
	sort.Strings(rooms)
	for _, name := range rooms {
		source := r.topology.Owners[name]
		target := Owner(name, active)
		if source == target {
			continue
		}
		snapshot, err := r.nodes[source].Execute(ctx, chat.Command{Op: "export", Room: name})
		if chat.ErrorCode(err) == chat.NotFound {
			next := clone(r.topology)
			next.Owners[name] = target
			if err = r.save(next); err != nil {
				return err
			}
			r.topology = next
			continue
		}
		if err != nil {
			return fmt.Errorf("export %s: %w", name, err)
		}
		if _, err = r.nodes[target].Execute(ctx, chat.Command{Op: "import", Room: name, State: snapshot.State}); err != nil {
			return fmt.Errorf("import %s: %w", name, err)
		}
		next := clone(r.topology)
		next.Owners[name] = target
		if err = r.save(next); err != nil {
			return err
		}
		r.topology = next
		if _, err = r.nodes[source].Execute(ctx, chat.Command{Op: "drop", Room: name}); err != nil {
			return fmt.Errorf("owner committed; cleanup %s on %s: %w", name, source, err)
		}
	}
	next := clone(r.topology)
	next.Active = append([]string{}, active...)
	if err := r.save(next); err != nil {
		return err
	}
	r.topology = next
	return nil
}
