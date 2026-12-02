package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"arch-labs/pkg/chat"

	"arch-labs/internal/controller/repository"
	"arch-labs/internal/controller/service"
	"arch-labs/internal/facade/router"
	"arch-labs/internal/facade/sharding"
)

func BenchmarkScaling(b *testing.B) {
	for _, cfg := range []struct{ shards, facades, workers int }{{1, 1, 4}, {2, 1, 4}, {4, 1, 4}} {
		b.Run(fmt.Sprintf("shards=%d/facades=%d/workers=%d", cfg.shards, cfg.facades, cfg.workers), func(b *testing.B) {
			for run := 0; run < b.N; run++ {
				b.StopTimer()
				nodes := map[string]chat.Controller{}
				ids := []string{}
				for i := 0; i < cfg.shards; i++ {
					id := fmt.Sprint(i)
					s, err := repository.OpenSQLite(filepath.Join(b.TempDir(), "service.db"))
					if err != nil {
						b.Fatal(err)
					}
					e, err := service.New(s, time.Minute)
					if err != nil {
						b.Fatal(err)
					}
					b.Cleanup(func() { e.Close() })
					nodes[id] = startRPC(b, e, cfg.workers)
					ids = append(ids, id)
				}
				cluster, err := sharding.New(nodes, ids, "")
				if err != nil {
					b.Fatal(err)
				}
				upstream := cluster
				urls := []string{}
				for i := 0; i < cfg.facades; i++ {
					h := router.New(upstream)
					h.PollTimeout = time.Millisecond
					s := httptest.NewServer(h)
					b.Cleanup(s.Close)
					urls = append(urls, s.URL)
				}
				client := &http.Client{Timeout: 10 * time.Second}
				b.Cleanup(client.CloseIdleConnections)
				probe, err := cluster.Execute(context.Background(), chat.Command{Op: "connect", Room: "probe", Username: "probe"})
				if err != nil {
					b.Fatal(err)
				}
				if _, err = cluster.Execute(context.Background(), chat.Command{Op: "send", Token: probe.Token, Text: "probe"}); err != nil {
					b.Fatal(err)
				}
				if out, err := cluster.Execute(context.Background(), chat.Command{Op: "poll", Token: probe.Token}); err != nil || len(out.Messages) != 1 {
					b.Fatalf("notification check: %+v %v", out, err)
				}
				var measured []time.Duration
				for _, phase := range []string{"warmup", "measure"} {
					tokens := []string{}
					readers := []string{}
					for room := 0; room < 16; room++ {
						for user := 0; user < 3; user++ {
							out, err := cluster.Execute(context.Background(), chat.Command{Op: "connect", Room: fmt.Sprintf("%s-%d", phase, room), Username: fmt.Sprint(user)})
							if err != nil {
								b.Fatal(err)
							}
							tokens = append(tokens, out.Token)
							if user == 0 {
								readers = append(readers, out.Token)
							}
							if _, err = cluster.Execute(context.Background(), chat.Command{Op: "notifications", Token: out.Token, Enabled: false}); err != nil {
								b.Fatal(err)
							}
						}
					}
					jobs := make(chan int, 960)
					for i := 0; i < 960; i++ {
						jobs <- i
					}
					close(jobs)
					durations := make(chan time.Duration, 960)
					errs := make(chan error, 32)
					var wg sync.WaitGroup
					if phase == "measure" {
						b.StartTimer()
					}
					start := time.Now()
					for worker := 0; worker < 32; worker++ {
						wg.Add(1)
						go func() {
							defer wg.Done()
							for i := range jobs {
								req, err := http.NewRequest("POST", urls[i%len(urls)]+"/messages", strings.NewReader(`{"text":"payload"}`))
								if err != nil {
									errs <- err
									return
								}
								req.AddCookie(&http.Cookie{Name: "JSESSIONID", Value: tokens[i%48]})
								req.Header.Set("Content-Type", "application/json")
								sent := time.Now()
								res, err := client.Do(req)
								if err != nil {
									errs <- err
									return
								}
								io.Copy(io.Discard, res.Body)
								res.Body.Close()
								if res.StatusCode != 204 {
									errs <- fmt.Errorf("send status %d", res.StatusCode)
									return
								}
								durations <- time.Since(sent)
							}
						}()
					}
					wg.Wait()
					elapsed := time.Since(start)
					if phase == "measure" {
						b.StopTimer()
					}
					close(errs)
					for err := range errs {
						b.Fatal(err)
					}
					close(durations)
					if phase == "measure" {
						measured = measured[:0]
						for d := range durations {
							measured = append(measured, d)
						}
						sort.Slice(measured, func(i, j int) bool { return measured[i] < measured[j] })
						b.ReportMetric(960/elapsed.Seconds(), "send/s")
						b.ReportMetric(float64(measured[len(measured)*95/100].Microseconds())/1000, "p95_ms")
					}
					for _, reader := range readers {
						out, err := cluster.Execute(context.Background(), chat.Command{Op: "history", Token: reader})
						if err != nil || len(out.Messages) != 60 {
							b.Fatalf("history integrity: %d %v", len(out.Messages), err)
						}
						for i, m := range out.Messages {
							if m.ID != int64(i+1) {
								b.Fatal("history IDs")
							}
						}
					}
				}
			}
		})
	}
}
