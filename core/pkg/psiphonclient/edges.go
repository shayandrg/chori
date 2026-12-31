package psiphonclient

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	edgeCandidates = 48
	edgeWorkers    = 12
	edgesWanted    = 4
	edgeTimeout    = 6 * time.Second
	edgeRest       = 5 * time.Second // after a scan that found nothing
)

// edgeScan looks for Fastly addresses that reach Psiphon on this network. Any
// edge can forward Psiphon's hostnames, so it is enough that one is not blocked.
type edgeScan struct {
	ctx        context.Context
	dial       DialFunc
	host       string
	candidates func() []string
	onLog      func(string)

	mu    sync.Mutex
	good  []string // fastest first
	next  int
	first chan struct{} // closed once good has an entry or the scan ended
	began time.Time     // the latest scan
	ended time.Time     // zero while it runs
}

func (s *edgeScan) start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startLocked(false)
}

// startLocked scans in the background. A repeated scan only logs a success.
func (s *edgeScan) startLocked(repeated bool) {
	first := make(chan struct{})
	s.first = first
	s.began, s.ended = time.Now(), time.Time{}
	var once sync.Once
	ctx, cancel := context.WithCancel(s.ctx)
	candidates := s.candidates()
	jobs := make(chan string, len(candidates))
	for _, c := range candidates {
		jobs <- c
	}
	close(jobs)
	var wg sync.WaitGroup
	for range edgeWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for edge := range jobs {
				if ctx.Err() != nil {
					return
				}
				if probeEdge(ctx, s.dial, edge, s.host) != nil {
					continue
				}
				s.mu.Lock()
				s.good = append(s.good, edge)
				enough := len(s.good) >= edgesWanted
				s.mu.Unlock()
				once.Do(func() { close(first) })
				if enough {
					cancel()
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		cancel()
		s.mu.Lock()
		n := len(s.good)
		if s.first == first { // otherwise a newer scan is running
			s.ended = time.Now()
		}
		s.mu.Unlock()
		once.Do(func() { close(first) })
		if s.ctx.Err() == nil && (n > 0 || !repeated) {
			s.onLog(fmt.Sprintf("Psiphon CDN scan: %d working Fastly addresses", n))
		}
	}()
}

// pick waits for the first working edge and then takes turns between them, so
// one that stops working does not block every attempt.
func (s *edgeScan) pick(ctx context.Context) string {
	s.mu.Lock()
	// The last scan may have run without a network. Resting as long as it took
	// leaves time to try Psiphon's own address where every edge is blocked.
	if len(s.good) == 0 && !s.ended.IsZero() && s.ctx.Err() == nil &&
		time.Since(s.ended) > max(edgeRest, s.ended.Sub(s.began)) {
		s.startLocked(true)
	}
	first := s.first
	s.mu.Unlock()
	select {
	case <-first:
	case <-ctx.Done():
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.good) == 0 {
		return ""
	}
	edge := s.good[s.next%len(s.good)]
	s.next++
	return edge
}

// drop forgets an edge that refused a connection and scans again when none is
// left, for example after moving to another network.
func (s *edgeScan) drop(edge string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.Index(s.good, edge)
	if i < 0 || s.ctx.Err() != nil {
		return
	}
	s.good = slices.Delete(s.good, i, i+1)
	if len(s.good) == 0 {
		s.startLocked(false)
	}
}

// probeEdge asks an edge for one of Psiphon's hostnames. Fastly answers for a
// hostname it does not serve with 421 or 500, and some edges belong to a
// single customer and answer 403.
func probeEdge(ctx context.Context, dial DialFunc, edge, host string) error {
	ctx, cancel := context.WithTimeout(ctx, edgeTimeout)
	defer cancel()
	raw, err := dial(ctx, net.JoinHostPort(edge, "443"))
	if err != nil {
		return err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	// The certificate does not matter here: Psiphon authenticates its servers
	// inside the connection. A made-up name keeps the handshake like Psiphon's.
	conn := tls.Client(raw, &tls.Config{
		ServerName:         "www." + strings.ToLower(rand.Text()[:12]) + ".com",
		InsecureSkipVerify: true,
	})
	if err := conn.HandshakeContext(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return err
	}
	req.Close = true
	if err := req.Write(conn); err != nil {
		return err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusForbidden, http.StatusMisdirectedRequest, http.StatusInternalServerError:
		return fmt.Errorf("edge answered %s", resp.Status)
	}
	if resp.Header.Get("X-Served-By") == "" {
		return fmt.Errorf("not a Fastly edge")
	}
	return nil
}

// fastlyCandidates starts with addresses that worked in Iran and fills up with
// random ones from Fastly's shared ranges.
func fastlyCandidates() []string {
	out := []string{"151.101.1.6", "151.101.66.133", "146.75.33.10"}
	for len(out) < edgeCandidates {
		prefix := []string{"151.101", "151.101", "146.75", "199.232"}[mrand.IntN(4)]
		third := mrand.IntN(256)
		if prefix == "146.75" {
			third = mrand.IntN(128)
		}
		out = append(out, fmt.Sprintf("%s.%d.%d", prefix, third, 1+mrand.IntN(254)))
	}
	return out
}
