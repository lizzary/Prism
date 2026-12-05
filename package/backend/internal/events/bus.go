package events

import (
	"slices"
	"sync"
	"time"
)

var liveTopics = [...]string{"tasks", "models", "gpuInference", "index", "reminder", "settings", "access", "snapshotLoading"}

// Values passed to Publish must be immutable snapshots.
type Event struct {
	Topic string
	Value any
}

type Bus struct {
	mu      sync.Mutex
	current map[string]any
	subs    map[*Subscription]struct{}
	domain  map[*DomainSubscription]struct{}
	library *LibraryChange
}

func New() *Bus {
	return &Bus{current: make(map[string]any), subs: make(map[*Subscription]struct{})}
}

func (b *Bus) Publish(topic string, value any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if slices.Contains(liveTopics[:], topic) {
		b.current[topic] = value
	}
	b.broadcast(Event{topic, value})
}

func (b *Bus) broadcast(event Event) {
	for sub := range b.subs {
		sub.enqueue(event)
	}
}

type LibraryChange struct {
	GroupIDs []string `json:"groupIds"`
}

// An empty group set invalidates the entire gallery and absorbs narrower changes.
func mergeGroups(a, b []string) []string {
	if len(a) == 0 || len(b) == 0 {
		return []string{}
	}
	ids := append(slices.Clone(a), b...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (b *Bus) InvalidateLibrary(groupIDs ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.library != nil {
		b.library.GroupIDs = mergeGroups(b.library.GroupIDs, groupIDs)
		return
	}
	ids := append([]string{}, groupIDs...)
	slices.Sort(ids)
	b.library = &LibraryChange{GroupIDs: slices.Compact(ids)}
	time.AfterFunc(300*time.Millisecond, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.broadcast(Event{"library", *b.library})
		b.library = nil
	})
}

// Subscription stores at most one pending value for each topic. The first
// update of a topic fixes its position in the batch.
type Subscription struct {
	bus     *Bus
	ready   chan struct{}
	pending []Event
}

func (b *Bus) Subscribe() *Subscription {
	b.mu.Lock()
	defer b.mu.Unlock()
	sub := &Subscription{bus: b, ready: make(chan struct{}, 1)}
	b.subs[sub] = struct{}{}
	for _, topic := range liveTopics {
		if value, ok := b.current[topic]; ok {
			sub.enqueue(Event{topic, value})
		}
	}
	return sub
}

// enqueue is called with the bus lock held and never waits for consumers.
func (s *Subscription) enqueue(e Event) {
	for i, old := range s.pending {
		if old.Topic != e.Topic {
			continue
		}
		if change, ok := e.Value.(LibraryChange); ok && e.Topic == "library" {
			if previous, ok := old.Value.(LibraryChange); ok {
				change.GroupIDs = mergeGroups(previous.GroupIDs, change.GroupIDs)
				e.Value = change
			}
		}
		s.pending[i] = e
		return
	}
	s.pending = append(s.pending, e)
	select {
	case s.ready <- struct{}{}:
	default:
	}
}

func (s *Subscription) Ready() <-chan struct{} { return s.ready }

func (s *Subscription) Drain() []Event {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	select {
	case <-s.ready:
	default:
	}
	pending := s.pending
	s.pending = nil
	return pending
}

func (s *Subscription) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	delete(s.bus.subs, s)
	s.pending = nil
}
