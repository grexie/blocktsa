package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// Each listener holds only the latest full snapshot, so a slow reader never blocks a writer.
type statsFeed struct {
	mu        sync.Mutex
	listeners map[chan []byte]string
	changed   chan struct{}
}

func (f *statsFeed) notify() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

func (f *statsFeed) subscribe(ip string) (chan []byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.listeners) >= 48 {
		return nil, false
	}
	count := 0
	for _, peer := range f.listeners {
		if peer == ip {
			count++
		}
	}
	if count >= 4 {
		return nil, false
	}
	ch := make(chan []byte, 1)
	f.listeners[ch] = ip
	f.notify()
	return ch, true
}

func (f *statsFeed) unsubscribe(ch chan []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.listeners, ch)
}

func (s *Store) publishStats() {
	f := &s.feed
	f.mu.Lock()
	hasListeners := len(f.listeners) > 0
	f.mu.Unlock()
	if !hasListeners {
		return
	}
	snapshot, err := s.Stats(time.Now().UTC())
	if err != nil {
		return
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.listeners {
		select {
		case <-ch:
		default:
		}
		ch <- data
	}
}

func (s *Store) streamStats(ctx context.Context) {
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-clock.C:
		case <-s.feed.changed:
		}
		s.publishStats()
	}
}

func (s *Store) statsEvents(w http.ResponseWriter, r *http.Request, ip string) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		return
	}
	ch, ok := s.feed.subscribe(ip)
	if !ok {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusServiceUnavailable, "statistics streams at capacity")
		return
	}
	defer s.feed.unsubscribe(ch)
	controller := http.NewResponseController(w)
	for {
		select {
		case <-r.Context().Done():
			return
		case data := <-ch:
			if controller.SetWriteDeadline(time.Now().Add(8*time.Second)) != nil {
				return
			}
			if _, err := fmt.Fprintf(w, "retry: 15000\ndata: %s\n\n", data); err != nil {
				return
			}
			if controller.Flush() != nil {
				return
			}
		}
	}
}
