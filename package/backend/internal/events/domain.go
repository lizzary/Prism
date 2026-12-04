package events

import (
	"slices"
)

// DomainEvent describes a committed change for in-process consumers. Unlike
// browser invalidations, file counts and byte deltas must not be dropped.
type DomainEvent struct {
	Kind   string
	Groups []string
	Count  int
	Bytes  int64
}

type DomainSubscription struct {
	bus     *Bus
	ready   chan struct{}
	pending []DomainEvent
}

func (b *Bus) SubscribeDomain() *DomainSubscription {
	s := &DomainSubscription{bus: b, ready: make(chan struct{}, 1)}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.domain == nil {
		b.domain = make(map[*DomainSubscription]struct{})
	}
	b.domain[s] = struct{}{}
	return s
}

func (b *Bus) Emit(change DomainEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.domain) == 0 {
		return
	}
	change.Groups = slices.Clone(change.Groups)
	for sub := range b.domain {
		sub.pending = append(sub.pending, change)
		select {
		case sub.ready <- struct{}{}:
		default:
		}
	}
}

func (s *DomainSubscription) Ready() <-chan struct{} { return s.ready }

func (s *DomainSubscription) Drain() []DomainEvent {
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

func (s *DomainSubscription) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	delete(s.bus.domain, s)
}
