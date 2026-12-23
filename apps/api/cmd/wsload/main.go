package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

type row struct {
	Ticket   string `json:"ticket"`
	ClientIP string `json:"client_ip"`
}

type result struct {
	opened     atomic.Int64
	hello      atomic.Int64
	errors     atomic.Int64
	unexpected atomic.Int64
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "wsload:", err)
		os.Exit(1)
	}
}

func run() error {
	base := flag.String("base", "ws://127.0.0.1:8080/v1/realtime", "WebSocket base URL")
	file := flag.String("file", "data/load/ws.jsonl", "ws.jsonl ticket file")
	n := flag.Int("n", 10000, "number of concurrent sockets")
	hold := flag.Duration("hold", 30*time.Second, "how long to hold sockets after hello")
	connectTimeout := flag.Duration("connect-timeout", 20*time.Second, "per-socket connect+hello timeout")
	ramp := flag.Int("ramp", 200, "connections started per batch")
	rampDelay := flag.Duration("ramp-delay", 100*time.Millisecond, "delay between ramp batches")
	flag.Parse()

	rows, err := loadRows(*file, *n)
	if err != nil {
		return err
	}
	if len(rows) < *n {
		return fmt.Errorf("need %d tickets, have %d", *n, len(rows))
	}
	rows = rows[:*n]

	var res result
	errCh := make(chan string, 200)
	var wg sync.WaitGroup
	start := time.Now()
	connectLat := make(chan time.Duration, *n)

	ctx, cancel := context.WithTimeout(context.Background(), *connectTimeout+*hold+2*time.Minute)
	defer cancel()

	for i := 0; i < len(rows); i++ {
		wg.Add(1)
		r := rows[i]
		go func() {
			defer wg.Done()
			t0 := time.Now()
			if err := runOne(ctx, *base, r, *connectTimeout, *hold, &res); err != nil {
				res.errors.Add(1)
				select {
				case errCh <- err.Error():
				default:
				}
				return
			}
			connectLat <- time.Since(t0)
		}()
		if (i+1)%*ramp == 0 {
			time.Sleep(*rampDelay)
		}
	}

	wg.Wait()
	totalDur := time.Since(start)
	close(connectLat)
	close(errCh)

	lats := make([]time.Duration, 0, *n)
	for d := range connectLat {
		lats = append(lats, d)
	}
	sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
	pct := func(p float64) time.Duration {
		if len(lats) == 0 {
			return 0
		}
		idx := int(float64(len(lats)-1) * p)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(lats) {
			idx = len(lats) - 1
		}
		return lats[idx]
	}

	errs := map[string]int{}
	for e := range errCh {
		errs[e]++
	}
	type kv struct {
		K string `json:"error"`
		V int    `json:"count"`
	}
	var top []kv
	for k, v := range errs {
		top = append(top, kv{K: k, V: v})
	}
	sort.Slice(top, func(i, j int) bool { return top[i].V > top[j].V })
	if len(top) > 10 {
		top = top[:10]
	}

	out := map[string]any{
		"target":           *n,
		"opened":           res.opened.Load(),
		"hello":            res.hello.Load(),
		"errors":           res.errors.Load(),
		"unexpected_close": res.unexpected.Load(),
		"duration_ms":      totalDur.Milliseconds(),
		"connect_latency_ms": map[string]any{
			"p50":   pct(0.50).Milliseconds(),
			"p95":   pct(0.95).Milliseconds(),
			"p99":   pct(0.99).Milliseconds(),
			"max":   pct(1.00).Milliseconds(),
			"count": len(lats),
		},
		"top_errors": top,
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(b))
	if res.errors.Load() > 0 || res.unexpected.Load() > 0 || res.hello.Load() != int64(*n) {
		return fmt.Errorf(
			"load run failed: opened=%d hello=%d errors=%d unexpected_close=%d (target=%d)",
			res.opened.Load(), res.hello.Load(), res.errors.Load(), res.unexpected.Load(), *n,
		)
	}
	return nil
}

func loadRows(path string, n int) ([]row, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	rows := make([]row, 0, n)
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 0, 1024), 1024*1024)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			continue
		}
		var r row
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, err
		}
		if r.Ticket != "" {
			rows = append(rows, r)
		}
	}
	return rows, s.Err()
}

func runOne(ctx context.Context, base string, r row, connectTimeout, hold time.Duration, res *result) error {
	cctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	header := http.Header{}
	if r.ClientIP != "" {
		header.Set("X-Forwarded-For", r.ClientIP)
	}
	ws, resp, err := websocket.Dial(cctx, base+"?ticket="+r.Ticket, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		// coder/websocket consumes resp.Body on success (it is nil then), and
		// only leaves a readable body on the error path. Close that body here.
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return fmt.Errorf("dial: %w", err)
	}
	defer func() { _ = ws.Close(websocket.StatusNormalClosure, "done") }()
	res.opened.Add(1)

	_, data, err := ws.Read(cctx)
	if err != nil {
		return fmt.Errorf("read hello: %w", err)
	}
	var msg map[string]any
	if err := json.Unmarshal(data, &msg); err != nil {
		return fmt.Errorf("hello json: %w", err)
	}
	if t, _ := msg["type"].(string); t != "hello" {
		return fmt.Errorf("expected hello got %v", msg["type"])
	}
	res.hello.Add(1)

	holdCtx, holdCancel := context.WithTimeout(ctx, hold)
	defer holdCancel()
	_, _, err = ws.Read(holdCtx)
	if err == nil {
		<-holdCtx.Done()
		_ = ws.Close(websocket.StatusNormalClosure, "hold done")
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		_ = ws.Close(websocket.StatusNormalClosure, "hold done")
		return nil
	}
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		res.unexpected.Add(1)
		return fmt.Errorf("unexpected close: %d %s", ce.Code, ce.Reason)
	}
	if holdCtx.Err() != nil {
		return nil
	}
	res.unexpected.Add(1)
	return fmt.Errorf("read: %w", err)
}
