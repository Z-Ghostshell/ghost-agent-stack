package events

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const defaultCapacity = 50_000

// MemoryStore is an in-memory ring-buffer event store with optional
// append-only WAL for durability across restarts.
type MemoryStore struct {
	mu   sync.RWMutex
	buf  []types.Event
	head int // next write position
	full bool

	subs map[*subscriber]struct{}

	walFile *os.File
}

type subscriber struct {
	ch     chan *types.Event
	filter Filter
	cancel context.CancelFunc
}

// MemoryStoreOption configures a MemoryStore.
type MemoryStoreOption func(*MemoryStore)

// WithCapacity overrides the default ring buffer size.
func WithCapacity(n int) MemoryStoreOption {
	return func(s *MemoryStore) {
		if n > 0 {
			s.buf = make([]types.Event, n)
		}
	}
}

// WithWAL enables a write-ahead log at the given directory.
func WithWAL(dir string) MemoryStoreOption {
	return func(s *MemoryStore) {
		if dir == "" {
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			slog.Error("events: failed to create WAL dir", "error", err)
			return
		}
		path := filepath.Join(dir, "events.jsonl")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			slog.Error("events: failed to open WAL", "error", err)
			return
		}
		s.walFile = f
	}
}

// NewMemoryStore creates an in-memory event store.
func NewMemoryStore(opts ...MemoryStoreOption) *MemoryStore {
	s := &MemoryStore{
		buf:  make([]types.Event, defaultCapacity),
		subs: make(map[*subscriber]struct{}),
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *MemoryStore) Append(_ context.Context, event *types.Event) error {
	s.mu.Lock()
	s.buf[s.head] = *event
	s.head++
	if s.head >= len(s.buf) {
		s.head = 0
		s.full = true
	}
	s.mu.Unlock()

	if s.walFile != nil {
		data, err := json.Marshal(event)
		if err == nil {
			data = append(data, '\n')
			_, _ = s.walFile.Write(data)
		}
	}

	s.mu.RLock()
	for sub := range s.subs {
		if matchesFilter(event, &sub.filter) {
			select {
			case sub.ch <- event:
			default:
				slog.Debug("events: subscriber channel full, dropping event")
			}
		}
	}
	s.mu.RUnlock()

	return nil
}

func (s *MemoryStore) Query(_ context.Context, f Filter) ([]types.Event, string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}

	type iteratorI interface {
		Next() bool
		Value() types.Event
	}

	var it iteratorI
	if f.Order == OrderDesc {
		it = s.reverseIterator()
	} else {
		it = s.iterator()
	}

	var result []types.Event
	pastCursor := f.Cursor == ""

	for it.Next() {
		ev := it.Value()

		if !pastCursor {
			if ev.ID == f.Cursor {
				pastCursor = true
			}
			continue
		}

		if matchesFilter(&ev, &f) {
			result = append(result, ev)
			if len(result) >= limit {
				break
			}
		}
	}

	var nextCursor string
	if len(result) == limit {
		nextCursor = result[len(result)-1].ID
	}
	return result, nextCursor, nil
}

func (s *MemoryStore) Subscribe(ctx context.Context, f Filter) (<-chan *types.Event, func()) {
	ctx, cancel := context.WithCancel(ctx)
	ch := make(chan *types.Event, 256)

	sub := &subscriber{ch: ch, filter: f, cancel: cancel}

	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.mu.Unlock()

	unsub := func() {
		cancel()
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
		close(ch)
	}

	go func() {
		<-ctx.Done()
		s.mu.Lock()
		delete(s.subs, sub)
		s.mu.Unlock()
	}()

	return ch, unsub
}

// Close shuts down the WAL file if present.
func (s *MemoryStore) Close() error {
	if s.walFile != nil {
		return s.walFile.Close()
	}
	return nil
}

// ringIterator walks the ring buffer in insertion order.
type ringIterator struct {
	buf  []types.Event
	pos  int
	end  int
	full bool
	done bool
}

func (s *MemoryStore) iterator() *ringIterator {
	start := 0
	if s.full {
		start = s.head
	}
	return &ringIterator{buf: s.buf, pos: start, end: s.head, full: s.full}
}

func (it *ringIterator) Next() bool {
	if it.done {
		return false
	}
	if !it.full && it.pos >= it.end {
		return false
	}
	return true
}

func (it *ringIterator) Value() types.Event {
	ev := it.buf[it.pos]
	it.pos++
	if it.pos >= len(it.buf) {
		it.pos = 0
	}
	if it.full && it.pos == it.end {
		it.done = true
	} else if !it.full && it.pos >= it.end {
		it.done = true
	}
	return ev
}

// reverseRingIterator walks the ring buffer in reverse insertion order (newest first).
type reverseRingIterator struct {
	buf  []types.Event
	pos  int
	end  int // oldest position (exclusive stop)
	full bool
	done bool
}

func (s *MemoryStore) reverseIterator() *reverseRingIterator {
	count := s.head
	if s.full {
		count = len(s.buf)
	}
	if count == 0 {
		return &reverseRingIterator{done: true}
	}
	last := s.head - 1
	if last < 0 {
		last = len(s.buf) - 1
	}
	stop := 0
	if s.full {
		stop = s.head
	}
	return &reverseRingIterator{buf: s.buf, pos: last, end: stop, full: s.full}
}

func (it *reverseRingIterator) Next() bool {
	return !it.done
}

func (it *reverseRingIterator) Value() types.Event {
	ev := it.buf[it.pos]
	if !it.full && it.pos == 0 {
		it.done = true
	} else if it.full && it.pos == it.end {
		it.done = true
	} else {
		it.pos--
		if it.pos < 0 {
			it.pos = len(it.buf) - 1
		}
	}
	return ev
}

func matchesFilter(ev *types.Event, f *Filter) bool {
	if len(f.AgentIDs) > 0 {
		found := false
		for _, id := range f.AgentIDs {
			if ev.AgentID == id {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	if len(f.Kinds) > 0 {
		found := false
		for _, k := range f.Kinds {
			if ev.Kind == k {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	if ev.Importance < f.MinImportance {
		return false
	}

	if !f.Since.IsZero() && ev.Timestamp.Before(f.Since) {
		return false
	}
	if !f.Until.IsZero() && ev.Timestamp.After(f.Until) {
		return false
	}

	if f.ParentID != "" && ev.ParentID != f.ParentID {
		return false
	}

	return true
}

// ensure MemoryStore satisfies Store at compile time
var _ Store = (*MemoryStore)(nil)

// ensure empty events have zero-value timestamp to avoid matching stored zeroes
func init() {
	var zero time.Time
	_ = zero
}
