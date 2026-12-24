// Package localhist keeps the versions of a project's files that Penne
// saw: each save, each change made outside it (an agent, a checkout, a
// formatter) and the text before a multi-file edit, independent of git.
//
// A store is a folder: objects/ holds each content once, gzipped and
// named by its SHA-256; index.jsonl lists the versions, oldest first, one
// JSON line each. It is bounded by age and by size (the oldest versions
// go first) and skips binary and large files. A Store is safe for use by
// several goroutines; every method reads or writes the disk, so call it
// off the UI loop.
package localhist

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lunguini/penne/internal/workspace"
)

// Limits bound a store.
type Limits struct {
	MaxAge   time.Duration // versions older than this are pruned
	MaxBytes int64         // and the oldest, while the objects take more than this
	MaxFile  int64         // larger contents are not kept
}

// DefaultLimits keep two weeks, at most 200 MB a project, of files up to
// 5 MB.
var DefaultLimits = Limits{MaxAge: 14 * 24 * time.Hour, MaxBytes: 200 << 20, MaxFile: 5 << 20}

// pruneEvery is how many versions are recorded between prunes (a store
// is also pruned when first read).
const pruneEvery = 200

// Entry is one version of a file.
type Entry struct {
	Time   time.Time `json:"t"`
	Path   string    `json:"p"`           // the file, as the app names it
	Hash   string    `json:"h"`           // its content's SHA-256, hex
	Label  string    `json:"l"`           // why it was kept ("Saved", "Changed outside Penne"…)
	Size   int64     `json:"s"`           // the content's bytes
	Stored int64     `json:"z,omitempty"` // the object's bytes on disk
	// Baseline is the agent session the entry was kept for, so its changes
	// can be told from what was there (KeepBaseline): it is no version of
	// the file, and History and Latest leave it out. Gone: the file was not
	// there.
	Baseline string `json:"b,omitempty"`
	Gone     bool   `json:"g,omitempty"`
}

// Store is one project's history.
type Store struct {
	dir    string
	limits Limits
	now    func() time.Time

	mu        sync.Mutex
	loaded    bool
	indexSize int64   // the index's size when last read or written
	entries   []Entry // oldest first
	recorded  int     // versions recorded since the last prune
}

// Dir is the folder of root's history under stateDir.
func Dir(stateDir, root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(stateDir, "history", hex.EncodeToString(sum[:8]))
}

// Folder is where the store keeps the project's history.
func (s *Store) Folder() string { return s.dir }

// PruneStores removes the stores under stateDir (Dir's) whose index was
// last written more than MaxAge before now: every version in them is past
// its age, and a store is pruned only when opened, so a deleted or
// forgotten project's would stay forever. keep (a store in use) stays.
func PruneStores(stateDir string, limits Limits, now time.Time, keep string) error {
	root := filepath.Join(stateDir, "history")
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	cut := now.Add(-limits.MaxAge)
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() || len(e.Name()) != 16 || strings.Trim(e.Name(), "0123456789abcdef") != "" || filepath.Clean(dir) == filepath.Clean(keep) {
			continue // not a store (the shells' histories live here too)
		}
		fi, err := os.Stat(filepath.Join(dir, "index.jsonl"))
		if err != nil || fi.ModTime().After(cut) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

// Open is the store in dir; nothing is read until it is used. now is the
// clock (nil: time.Now).
func Open(dir string, limits Limits, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{dir: dir, limits: limits, now: now}
}

// ErrSkipped reports content the store does not keep: binary, or larger
// than Limits.MaxFile.
var ErrSkipped = errors.New("not kept: binary or too large")

// Record keeps content as path's newest version. It reports false when
// that is already path's newest version (nothing is written).
func (s *Store) Record(path string, content []byte, label string) (bool, error) {
	return s.record(time.Time{}, path, content, label, false)
}

// RecordAt is Record for a version as it was at a time already past (an
// agent's report): it goes in the history in its place by time, and is
// compared with the version before it.
func (s *Store) RecordAt(at time.Time, path string, content []byte, label string) (bool, error) {
	return s.record(at, path, content, label, false)
}

// MarkAt is Mark for a version as it was at a time already past.
func (s *Store) MarkAt(at time.Time, path string, content []byte, label string) error {
	_, err := s.record(at, path, content, label, true)
	return err
}

// Mark keeps content as path's newest version even when it is already
// (an event worth seeing in the history, such as the text before a
// rename); the content itself is still stored once.
func (s *Store) Mark(path string, content []byte, label string) error {
	_, err := s.record(time.Time{}, path, content, label, true)
	return err
}

// KeepBaseline keeps, for an agent session, content as what name was at a
// time (gone: it was not there). It is found with Baseline and pruned as
// any version is.
func (s *Store) KeepBaseline(at time.Time, session, name string, content []byte, gone bool) error {
	_, err := s.add(Entry{Time: at, Path: name, Label: "Baseline", Baseline: session, Gone: gone}, content, true)
	return err
}

// Baseline is the first content kept for session under name; ok is false
// when none is.
func (s *Store) Baseline(session, name string) (e Entry, ok bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return Entry{}, false, err
	}
	i := slices.IndexFunc(s.entries, func(e Entry) bool { return e.Baseline == session && e.Path == name })
	if session == "" || i < 0 {
		return Entry{}, false, nil
	}
	return s.entries[i], true, nil
}

// Baselines are the contents kept under name for every session, oldest
// first.
func (s *Store) Baselines(name string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range s.entries {
		if e.Baseline != "" && e.Path == name {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Store) record(at time.Time, path string, content []byte, label string, mark bool) (bool, error) {
	return s.add(Entry{Time: at, Path: path, Label: label}, content, mark)
}

// add keeps content as e, at e's time (zero: now); without mark, not when
// the file's version before it has the same.
func (s *Store) add(e Entry, content []byte, mark bool) (bool, error) {
	if !s.keeps(content) {
		return false, ErrSkipped
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return false, err
	}
	if e.Time.IsZero() {
		e.Time = s.now()
	}
	// Entries stay in time order: a version from the past goes before
	// those kept after it.
	at0 := len(s.entries)
	for at0 > 0 && s.entries[at0-1].Time.After(e.Time) {
		at0--
	}
	e.Hash = hashOf(content)
	if i := s.latestBefore(e.Path, at0); !mark && i >= 0 && s.entries[i].Hash == e.Hash {
		return false, nil
	}
	if err := s.keep(at0, []Entry{e}, [][]byte{content}, workspace.WriteAtomic); err != nil {
		return false, err
	}
	return true, nil
}

// Text is a file's content to keep with others (KeepAll).
type Text struct {
	Path    string
	Content []byte
	At      time.Time // zero: now
}

// KeepAll keeps texts, the files of one change, as the versions label
// names: as Mark does when mark is set, else as Record. Those the store
// does not keep are left out. It costs far less than one at a time: a
// power cut can lose them until the drive is next written through
// (workspace.WriteAtomicSoon).
func (s *Store) KeepAll(texts []Text, label string, mark bool) error {
	return s.keepAll(texts, Entry{Label: label}, mark)
}

// KeepBaselines is KeepBaseline for the files of one change, at the cost
// of KeepAll.
func (s *Store) KeepBaselines(texts []Text, session string) error {
	return s.keepAll(texts, Entry{Label: "Baseline", Baseline: session}, true)
}

// keepAll keeps texts, each as e with its path.
func (s *Store) keepAll(texts []Text, e Entry, mark bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	newest := map[string]string{} // by path: its newest version's hash
	if !mark {
		for _, had := range s.entries {
			if had.Baseline == "" {
				newest[had.Path] = had.Hash
			}
		}
	}
	now := s.now()
	texts = slices.Clone(texts)
	for i := range texts {
		if texts[i].At.IsZero() {
			texts[i].At = now
		}
	}
	slices.SortStableFunc(texts, func(a, b Text) int { return a.At.Compare(b.At) })
	var entries []Entry
	var contents [][]byte
	for _, t := range texts {
		if !s.keeps(t.Content) {
			continue
		}
		hash := hashOf(t.Content)
		if !mark && newest[t.Path] == hash {
			continue
		}
		newest[t.Path] = hash
		e.Time, e.Path, e.Hash = t.At, t.Path, hash
		entries, contents = append(entries, e), append(contents, t.Content)
	}
	if len(entries) == 0 {
		return nil
	}
	byTime := func(a, b Entry) int { return a.Time.Compare(b.Time) }
	if err := s.keep(len(s.entries), entries, contents, workspace.WriteAtomicSoon); err != nil {
		return err
	}
	if !slices.IsSortedFunc(s.entries, byTime) { // others were kept since the first of them
		slices.SortStableFunc(s.entries, byTime)
	}
	return nil
}

// keeps reports whether the store keeps content.
func (s *Store) keeps(content []byte) bool {
	return int64(len(content)) <= s.limits.MaxFile && workspace.Text(content)
}

func hashOf(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// keep writes contents, the objects of entries, with write, and puts the
// entries in the index at at.
func (s *Store) keep(at int, entries []Entry, contents [][]byte, write objectWriter) error {
	for i, content := range contents {
		stored, err := s.writeObject(entries[i].Hash, content, write)
		if err != nil {
			return err
		}
		entries[i].Size, entries[i].Stored = int64(len(content)), stored
	}
	if err := s.append(entries); err != nil {
		return err
	}
	s.entries = slices.Insert(s.entries, at, entries...)
	if s.recorded += len(entries); s.recorded >= pruneEvery {
		return s.prune()
	}
	return nil
}

// History is path's versions, newest first.
func (s *Store) History(path string) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	var out []Entry
	for i := len(s.entries) - 1; i >= 0; i-- {
		if s.entries[i].Path == path && s.entries[i].Baseline == "" {
			out = append(out, s.entries[i])
		}
	}
	return out, nil
}

// Latest is the newest version of each file in, newest first.
func (s *Store) Latest(in func(path string) bool) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Entry
	for i := len(s.entries) - 1; i >= 0; i-- {
		e := s.entries[i]
		if e.Baseline == "" && !seen[e.Path] && in(e.Path) {
			seen[e.Path] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// Content is a version's text.
func (s *Store) Content(e Entry) ([]byte, error) {
	f, err := os.Open(s.objectPath(e.Hash))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(z, s.limits.MaxFile+1))
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != e.Hash {
		return nil, errors.New("local history: a version is damaged")
	}
	return data, nil
}

// Prune drops versions past the limits, and objects no version names.
func (s *Store) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	return s.prune()
}

// Moved has the versions of the file from, or of the files in the folder
// from, be to's: it was renamed. What was kept for agent sessions stays
// under the old name, which their reviews compare.
func (s *Store) Moved(from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	entries, moved := slices.Clone(s.entries), false
	for i := range entries {
		e := &entries[i]
		rest, ok := strings.CutPrefix(e.Path, from)
		if e.Baseline != "" || !ok || rest != "" && !os.IsPathSeparator(rest[0]) {
			continue
		}
		e.Path, moved = to+rest, true
	}
	if !moved {
		return nil
	}
	if err := s.rewrite(entries); err != nil {
		return err
	}
	s.entries = entries
	return nil
}

// latestBefore is the index of path's newest entry before entry n, or -1.
func (s *Store) latestBefore(path string, n int) int {
	for i := n - 1; i >= 0; i-- {
		if s.entries[i].Path == path && s.entries[i].Baseline == "" {
			return i
		}
	}
	return -1
}

func (s *Store) indexPath() string { return filepath.Join(s.dir, "index.jsonl") }

func (s *Store) objectPath(hash string) string {
	return filepath.Join(s.dir, "objects", hash[:2], hash[2:]+".gz")
}

// load reads the index when it has not been, or when another process
// wrote to it since; a store read for the first time is pruned.
func (s *Store) load() error {
	fi, err := os.Stat(s.indexPath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.entries, s.indexSize, s.loaded = nil, 0, true
		return nil
	case err != nil:
		return err
	case s.loaded && fi.Size() == s.indexSize:
		return nil
	}
	data, err := os.ReadFile(s.indexPath())
	if err != nil {
		return err
	}
	s.entries = s.entries[:0]
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && len(e.Hash) == sha256.Size*2 && e.Path != "" {
			s.entries = append(s.entries, e) // a line cut short by a crash is skipped
		}
	}
	slices.SortStableFunc(s.entries, func(a, b Entry) int { return a.Time.Compare(b.Time) }) // a report from the past was appended after newer ones
	first := !s.loaded
	s.loaded, s.indexSize = true, int64(len(data))
	if first {
		return s.prune()
	}
	return nil
}

// objectWriter is workspace.WriteAtomic, or WriteAtomicSoon.
type objectWriter func(path string, data []byte, perm, dirPerm fs.FileMode) error

// writeObject stores content under its hash, unless it is there; it
// returns the object's size.
func (s *Store) writeObject(hash string, content []byte, write objectWriter) (int64, error) {
	path := s.objectPath(hash)
	if fi, err := os.Stat(path); err == nil {
		return fi.Size(), nil
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if _, err := z.Write(content); err != nil {
		return 0, err
	}
	if err := z.Close(); err != nil {
		return 0, err
	}
	if err := write(path, buf.Bytes(), 0o600, 0o700); err != nil {
		return 0, err
	}
	return int64(buf.Len()), nil
}

// append adds entries to the index file.
func (s *Store) append(entries []Entry) error {
	lines, err := indexLines(entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.indexPath(), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(lines); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	s.indexSize += int64(len(lines))
	return nil
}

// prune drops entries older than MaxAge, then the oldest while the
// objects they name take more than MaxBytes; it rewrites the index and
// removes objects no entry names.
func (s *Store) prune() error {
	s.recorded = 0
	cut := s.now().Add(-s.limits.MaxAge)
	keep := slices.DeleteFunc(slices.Clone(s.entries), func(e Entry) bool { return e.Time.Before(cut) })
	refs, total := map[string]int{}, int64(0)
	for _, e := range keep {
		if refs[e.Hash]++; refs[e.Hash] == 1 {
			total += e.Stored
		}
	}
	drop := 0
	for ; drop < len(keep) && total > s.limits.MaxBytes; drop++ {
		e := keep[drop]
		if refs[e.Hash]--; refs[e.Hash] == 0 {
			total -= e.Stored
		}
	}
	keep = keep[drop:]
	if len(keep) != len(s.entries) {
		if err := s.rewrite(keep); err != nil {
			return err
		}
		s.entries = keep
	}
	return s.removeUnnamed()
}

// rewrite replaces the index with entries.
func (s *Store) rewrite(entries []Entry) error {
	lines, err := indexLines(entries)
	if err != nil {
		return err
	}
	if err := workspace.WriteAtomic(s.indexPath(), lines, 0o600, 0o700); err != nil {
		return err
	}
	s.indexSize = int64(len(lines))
	return nil
}

// indexLines is entries as the index has them.
func indexLines(entries []Entry) ([]byte, error) {
	var buf bytes.Buffer
	for _, e := range entries {
		line, err := json.Marshal(e)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// removeUnnamed deletes the objects no entry names: pruned versions, and
// any a crash left behind.
func (s *Store) removeUnnamed() error {
	named := map[string]bool{}
	for _, e := range s.entries {
		named[e.Hash] = true
	}
	objects := filepath.Join(s.dir, "objects")
	dirs, err := os.ReadDir(objects)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	for _, d := range dirs {
		files, err := os.ReadDir(filepath.Join(objects, d.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			name, ok := strings.CutSuffix(f.Name(), ".gz")
			if ok && !named[d.Name()+name] { // a temporary file may be another process's write
				_ = os.Remove(filepath.Join(objects, d.Name(), f.Name()))
			}
		}
	}
	return nil
}
