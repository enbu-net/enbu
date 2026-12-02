package app

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// Whether a Control lets a device write an environment depends only on the
// Control, which its digest names, the device and the environment: the
// policy is deterministic. Accepting a revision checks it for every Control
// since the one the revision names, so without a cache each operation would
// evaluate the policy of the whole Control history again, for every
// environment (about 7 seconds at 300 members). The answers are kept in
// memory for the process and on disk beside the checkpoints, one small file
// per Control, so each is evaluated once per device. Like the checkpoints,
// the files are trusted as written.
//
// writersDir carries a version: a change to how policies evaluate must
// start a new one.
const writersDir = "writers-v2"

type writerAnswer struct {
	device   signing.DeviceID
	resource string
}

// writerMemory mirrors the answer files in memory (Memory). It is keyed by
// directory as well, so it answers exactly what that directory would. A nil
// writerMemory reads the file for every question.
type writerMemory struct {
	mu      sync.Mutex
	answers map[writerFile]map[writerAnswer]bool
	loaded  map[writerFile]bool
	entries int
}

func newWriterMemory() *writerMemory {
	return &writerMemory{answers: map[writerFile]map[writerAnswer]bool{}, loaded: map[writerFile]bool{}}
}

type writerFile struct {
	dir     string
	control digest.Digest
}

// maxWriterAnswers bounds a writerMemory; when full it starts over.
const maxWriterAnswers = 1 << 20

// mayWriteAt reports whether Control c lets device write resource. Every
// environment c does not list is answered alike, as policy.UnlistedEnv, so
// the answer is kept under that name.
func (s *session) mayWriteAt(c *wsp.Verified, device signing.DeviceID, resource string) bool {
	dir := filepath.Join(s.app.CheckpointDir(), writersDir)
	if _, listed := c.Env(resource); !listed {
		resource = policy.UnlistedEnv
	}
	key := writerAnswer{device, resource}
	memory := s.app.Memory.writerMemory()
	if may, ok := memory.lookup(dir, c.Digest, key); ok {
		return may
	}
	// Evaluated here and not kept: a device that has not seen the history
	// walks every Control, and a decision is as large as the team.
	d, err := c.Decision()
	if err != nil {
		return false // not cached: an error is not a decision
	}
	may := d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: resource})
	if s.diagnostic {
		return may // a diagnosis writes nothing
	}
	// The same decision answers for every environment, which the walks of
	// the other environments ask next.
	answers := map[writerAnswer]bool{}
	for _, e := range append(slices.Clone(c.Envs), wsp.Env{Resource: policy.UnlistedEnv}) {
		answers[writerAnswer{device, e.Resource}] = d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: e.Resource})
	}
	memory.store(dir, c.Digest, answers)
	return may
}

func (m *writerMemory) lookup(dir string, control digest.Digest, key writerAnswer) (bool, bool) {
	if m == nil {
		may, ok := readWriters(dir, control)[key]
		return may, ok
	}
	f := writerFile{dir, control}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load(f)
	may, ok := m.answers[f][key]
	return may, ok
}

// load reads the file of f into m once.
func (m *writerMemory) load(f writerFile) {
	if m.loaded[f] {
		return
	}
	m.loaded[f] = true
	for k, v := range readWriters(f.dir, f.control) {
		m.remember(f, k, v)
	}
}

func (m *writerMemory) remember(f writerFile, key writerAnswer, may bool) {
	if m.entries >= maxWriterAnswers {
		clear(m.answers)
		clear(m.loaded)
		m.entries = 0
	}
	a := m.answers[f]
	if a == nil {
		a = map[writerAnswer]bool{}
		m.answers[f] = a
	}
	if _, ok := a[key]; !ok {
		m.entries++
	}
	a[key] = may
}

// store adds answers to the file of control in dir, and to m.
func (m *writerMemory) store(dir string, control digest.Digest, answers map[writerAnswer]bool) {
	var all map[writerAnswer]bool
	if m != nil {
		f := writerFile{dir, control}
		m.mu.Lock()
		m.load(f)
		for key, may := range answers {
			m.remember(f, key, may)
		}
		all = maps.Clone(m.answers[f])
		m.mu.Unlock()
	} else {
		all = map[writerAnswer]bool{}
		maps.Copy(all, readWriters(dir, control))
		maps.Copy(all, answers)
	}
	file := writersFile{}
	for k, v := range all {
		file.Answers = append(file.Answers, writerEntry{Device: k.device, Resource: k.resource, May: v})
	}
	// Best effort: a lost write only means evaluating again.
	if b, err := json.Marshal(file); err == nil && os.MkdirAll(dir, 0o700) == nil {
		_ = fsutil.WriteFileAtomic(filepath.Join(dir, control.Encoded()), b, 0o600)
	}
}

type writersFile struct {
	Answers []writerEntry `json:"answers"`
}

type writerEntry struct {
	Device   signing.DeviceID `json:"device"`
	Resource string           `json:"resource"`
	May      bool             `json:"may"`
}

func readWriters(dir string, control digest.Digest) map[writerAnswer]bool {
	if control.Validate() != nil {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, control.Encoded()))
	if err != nil {
		return nil // none yet, or unreadable: evaluate again
	}
	var file writersFile
	if json.Unmarshal(b, &file) != nil {
		return nil
	}
	out := map[writerAnswer]bool{}
	for _, e := range file.Answers {
		out[writerAnswer{e.Device, e.Resource}] = e.May
	}
	return out
}

// ClearCaches forgets wsp's process-wide caches, as a new process starts,
// for tests and measurements. An App's own Memory goes with the App: a new
// App stands for a new process. What is on disk stays, as it does for a new
// process.
func ClearCaches() {
	wsp.ClearCaches()
}
