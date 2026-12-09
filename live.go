package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// A zero limit selects statistics. A positive limit selects one manifest page.
type liveView struct {
	html   bool
	before uint64
	limit  int
}
type subscription struct {
	ip      string
	view    liveView
	updates chan []byte
	last    []byte // accessed only by the publisher
}
type liveFeed struct {
	mu        sync.Mutex
	listeners map[*subscription]struct{}
	changed   chan struct{}
}

func (f *liveFeed) notify() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}
func (f *liveFeed) subscribe(ip string, view liveView) (*subscription, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.listeners) >= 48 {
		return nil, false
	}
	count := 0
	for listener := range f.listeners {
		if listener.ip == ip {
			count++
		}
	}
	if count >= 4 {
		return nil, false
	}
	sub := &subscription{ip: ip, view: view, updates: make(chan []byte, 1)}
	f.listeners[sub] = struct{}{}
	f.notify()
	return sub, true
}
func (f *liveFeed) unsubscribe(sub *subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.listeners, sub)
}

func (s *Store) snapshot(v liveView) ([]byte, error) {
	if v.html {
		return s.viewUpdate(v)
	}
	if v.limit > 0 {
		records, err := s.Page(v.before, v.limit)
		if err != nil {
			return nil, err
		}
		return json.Marshal(records)
	}
	stats, err := s.Stats(time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return json.Marshal(stats)
}
func (s *Store) publish(changed bool) {
	f := &s.feed
	f.mu.Lock()
	var listeners []*subscription
	for sub := range f.listeners {
		if changed || sub.view.limit == 0 {
			listeners = append(listeners, sub)
		}
	}
	f.mu.Unlock()
	// Fetch each distinct view once. Snapshot reads hold no connection or feed locks.
	pages := make(map[liveView][]byte)
	for _, sub := range listeners {
		data, ok := pages[sub.view]
		if !ok {
			var err error
			data, err = s.snapshot(sub.view)
			if err != nil {
				continue
			}
			pages[sub.view] = data
		}
		if bytes.Equal(data, sub.last) {
			continue
		}
		sub.last = data
		// A full new snapshot supersedes any unread snapshot on a slow connection.
		select {
		case <-sub.updates:
		default:
		}
		sub.updates <- data
	}
}
func (s *Store) streamUpdates(ctx context.Context) {
	clock := time.NewTicker(time.Second)
	defer clock.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-clock.C:
			s.publish(false)
		case <-s.feed.changed:
			s.publish(true)
		}
	}
}
func (s *Store) events(w http.ResponseWriter, r *http.Request, ip string, view liveView) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		return
	}
	sub, ok := s.feed.subscribe(ip, view)
	if !ok {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusServiceUnavailable, "live streams at capacity")
		return
	}
	defer s.feed.unsubscribe(sub)
	controller := http.NewResponseController(w)
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	var delivered map[string]string
	for {
		var data []byte
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
		case data = <-sub.updates:
		}
		if controller.SetWriteDeadline(time.Now().Add(8*time.Second)) != nil {
			return
		}
		var err error
		if view.html && data != nil {
			// Compare with the last delivered snapshot. Slow clients can skip queued updates.
			var next map[string]string
			if json.Unmarshal(data, &next) != nil {
				return
			}
			delta := make(map[string]string)
			for key, value := range next {
				if old, ok := delivered[key]; !ok || old != value {
					delta[key] = value
				}
			}
			delivered = next
			data, err = json.Marshal(delta)
			if err != nil {
				return
			}
		}
		if data == nil {
			_, err = fmt.Fprint(w, ": keepalive\n\n")
		} else {
			_, err = fmt.Fprintf(w, "retry: 15000\ndata: %s\n\n", data)
		}
		if err != nil || controller.Flush() != nil {
			return
		}
		if controller.SetWriteDeadline(time.Time{}) != nil {
			return
		}
	}
}
