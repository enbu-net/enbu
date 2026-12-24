package main

import "time"

// Store is the storage backend: immutable objects by ID (blobs) and names
// (OCI tags) that point at a manifest object. It keeps sizes only.
type Store struct {
	next  int64
	sizes map[int64]int
	tags  map[string]int64
}

func newStore() *Store {
	return &Store{sizes: map[int64]int{}, tags: map[string]int64{}}
}

// object stores a new immutable object of the given size and returns its ID.
func (s *Store) object(size int) int64 {
	s.next++
	s.sizes[s.next] = size
	return s.next
}

// Request kinds, as performance.md's Reporting section counts them.
const (
	reqManifest = "GET manifest"
	reqMiss     = "GET manifest (404)"
	reqBlob     = "GET blob"
	reqPut      = "PUT"
	reqList     = "LIST page"
	reqDelete   = "DELETE"
)

// Meter counts one operation: requests by kind, bytes and round trips. A
// round is one batch of requests issued in parallel.
type Meter struct {
	Requests map[string]int
	Down, Up int
	Rounds   int
}

func newMeter() *Meter { return &Meter{Requests: map[string]int{}} }

// Total is the number of requests of every kind.
func (m *Meter) Total() int {
	n := 0
	for _, c := range m.Requests {
		n += c
	}
	return n
}

// Time is the operation's duration over a link with the given round-trip
// time and bandwidths (bytes per second).
func (m *Meter) Time(rtt time.Duration, down, up float64) time.Duration {
	t := time.Duration(m.Rounds) * rtt
	t += time.Duration(float64(m.Down) / down * float64(time.Second))
	t += time.Duration(float64(m.Up) / up * float64(time.Second))
	return t
}

// Round is one parallel batch.
type Round struct {
	m    *Meter
	used bool
}

// A device bounds the requests it has outstanding at once, separately for
// name probes (small manifest GETs, many over one HTTP/2 connection) and for
// object transfers (ciphertext, held in memory until verified; main reads
// them in pairs or waves of four, #1017 and #1044). A batch then takes the
// larger of ⌈probes / probeConcurrency⌉ and ⌈transfers / fetchConcurrency⌉
// round trips; 0 means unbounded.
var (
	probeConcurrency = 16
	fetchConcurrency = 4
)

func waves(n, limit int) int {
	if n == 0 {
		return 0
	}
	if limit <= 0 {
		return 1
	}
	return (n + limit - 1) / limit
}

func (m *Meter) probes() int {
	return m.Requests[reqManifest] + m.Requests[reqMiss] + m.Requests[reqList]
}

func (m *Meter) round(f func(r *Round)) {
	probes, total := m.probes(), m.Total()
	r := &Round{m: m}
	f(r)
	if !r.used {
		return
	}
	p := m.probes() - probes
	m.Rounds += max(1, waves(p, probeConcurrency), waves(m.Total()-total-p, fetchConcurrency))
}

// Cache is a device's local object cache: immutable objects are never
// fetched twice.
type Cache map[int64]bool

// fetch gets an object by ID unless the cache holds it; it reports whether
// a request was made.
func (r *Round) fetch(s *Store, c Cache, id int64) bool {
	if id == 0 || c[id] {
		return false
	}
	r.used = true
	r.m.Requests[reqBlob]++
	r.m.Down += s.sizes[id]
	c[id] = true
	return true
}

// probe reads a name (GET manifest by tag); it returns the manifest ID or 0.
func (r *Round) probe(s *Store, name string) int64 {
	r.used = true
	id, ok := s.tags[name]
	if !ok {
		r.m.Requests[reqMiss]++
		return 0
	}
	r.m.Requests[reqManifest]++
	r.m.Down += s.sizes[id]
	return id
}

// put uploads an object (a blob or a manifest).
func (r *Round) put(s *Store, size int) int64 {
	r.used = true
	r.m.Requests[reqPut]++
	r.m.Up += size
	return s.object(size)
}

// list reads one tags/list page of n entries.
func (r *Round) list(n int) {
	r.used = true
	r.m.Requests[reqList]++
	r.m.Down += listBase + n*listEntry
}
