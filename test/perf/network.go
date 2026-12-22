package perf

import (
	"bytes"
	"io"
	"net/http"
	"sync"
	"time"
)

// profile is the network between a person's device and the registry.
type profile struct {
	Name     string
	RTT      time.Duration
	Down, Up int64 // bytes per second
}

// profiles are the networks the tests model. home is a household line far
// from the registry; mobile a tethered phone.
var profiles = map[string]profile{
	"home":   {Name: "home", RTT: 120 * time.Millisecond, Down: 50 << 20 / 8, Up: 10 << 20 / 8},
	"mobile": {Name: "mobile", RTT: 250 * time.Millisecond, Down: 10 << 20 / 8, Up: 2 << 20 / 8},
	"office": {Name: "office", RTT: 40 * time.Millisecond, Down: 500 << 20 / 8, Up: 100 << 20 / 8},
}

// link is an http.RoundTripper that counts what crosses it and charges each
// request a round trip and its transfer over a shared line. With sleep set
// it waits that long, so the wall time is what a person would wait; without
// it the cost is only added up, which keeps pull request runs fast.
//
// A round is a wave of requests: a request that starts while another is in
// flight shares that wave's round trip, so parallel fetches count once.
type link struct {
	next  http.RoundTripper
	net   profile
	sleep bool
	trace func(method, path string) // optional, for finding which requests repeat

	mu                sync.Mutex
	inFlight          int
	requests, rounds  int64
	up, down          int64
	downFree, upFree  time.Time // when each direction of the line is free
	waited, transfers time.Duration
}

func (l *link) RoundTrip(req *http.Request) (*http.Response, error) {
	sent, err := bodyLen(req)
	if err != nil {
		return nil, err
	}
	if l.trace != nil {
		l.trace(req.Method, req.URL.Path)
	}
	l.begin(sent)
	defer l.end()
	resp, err := l.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	l.wait(l.charge(int64(len(body))))
	return resp, nil
}

func bodyLen(req *http.Request) (int64, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return 0, nil
	}
	if req.ContentLength >= 0 && req.GetBody != nil {
		return req.ContentLength, nil
	}
	body, err := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if err != nil {
		return 0, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	return int64(len(body)), nil
}

// begin opens a request: a new wave pays the round trip, and the upload
// queues behind whatever else is using the uplink.
func (l *link) begin(sent int64) {
	l.mu.Lock()
	l.requests++
	l.up += sent
	wave := l.inFlight == 0
	l.inFlight++
	delay := l.queue(&l.upFree, sent, l.net.Up)
	if wave {
		l.rounds++
		delay += l.net.RTT
		l.waited += l.net.RTT
	}
	l.mu.Unlock()
	l.wait(delay)
}

func (l *link) charge(received int64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.down += received
	return l.queue(&l.downFree, received, l.net.Down)
}

// queue reserves the line for n bytes and returns how long until they are
// through, counting the wait for transfers already on it. Without sleep
// nothing waits, so the line is free again at once.
func (l *link) queue(free *time.Time, n, rate int64) time.Duration {
	if n == 0 || rate == 0 {
		return 0
	}
	took := time.Duration(n * int64(time.Second) / rate)
	l.transfers += took
	if !l.sleep {
		return 0
	}
	now := time.Now()
	if free.Before(now) {
		*free = now
	}
	*free = free.Add(took)
	return free.Sub(now)
}

func (l *link) wait(d time.Duration) {
	if l.sleep && d > 0 {
		time.Sleep(d)
	}
}

func (l *link) end() {
	l.mu.Lock()
	l.inFlight--
	l.mu.Unlock()
}

func (l *link) snapshot() usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	return usage{Requests: l.requests, Up: l.up, Down: l.down, Rounds: l.rounds, Network: l.waited + l.transfers}
}
