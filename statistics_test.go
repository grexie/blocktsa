package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestStatisticsEvents(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.streamUpdates(ctx) }()
	defer func() { cancel(); <-done }()
	ch, ok := s.feed.subscribe("client", liveView{})
	if !ok {
		t.Fatal("initial subscription failed")
	}
	defer s.feed.unsubscribe(ch)
	expect := func(accepted, pending, generated int) {
		t.Helper()
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-timer.C:
				t.Fatalf("missing snapshot with accepted=%d pending=%d generated=%d", accepted, pending, generated)
			case data := <-ch.updates:
				var snapshot struct{ Accepted, Pending, Generated int }
				must(t, json.Unmarshal(data, &snapshot))
				if snapshot.Accepted == accepted && snapshot.Pending == pending && snapshot.Generated == generated {
					return
				}
			}
		}
	}
	expect(0, 0, 0)
	now := time.Now().UTC().Truncate(time.Minute)
	_, _, err := s.Submit(bytes.Repeat([]byte{7}, 32), "client", now)
	must(t, err)
	expect(1, 1, 0)
	must(t, s.Batch(now.Add(time.Minute)))
	expect(1, 0, 1)
	for i := 0; i < 3; i++ {
		c, ok := s.feed.subscribe("client", liveView{})
		if !ok {
			t.Fatal("stream capacity exhausted early")
		}
		defer s.feed.unsubscribe(c)
	}
	if _, ok := s.feed.subscribe("client", liveView{}); ok {
		t.Fatal("per-IP stream capacity exceeded")
	}
}

func TestLiveManifestCursorAndStatus(t *testing.T) {
	s := testStore(t)
	older, ok := s.feed.subscribe("reader", liveView{before: 2, limit: 1})
	if !ok {
		t.Fatal("failed to subscribe")
	}
	first, _ := s.feed.subscribe("reader", liveView{limit: 1})
	defer s.feed.unsubscribe(older)
	defer s.feed.unsubscribe(first)
	read := func(sub *subscription) []Manifest {
		t.Helper()
		select {
		case raw := <-sub.updates:
			var records []Manifest
			must(t, json.Unmarshal(raw, &records))
			return records
		case <-time.After(time.Second):
			t.Fatal("missing manifest page update")
		}
		return nil
	}
	now := time.Now().UTC().Truncate(time.Minute)
	for i := 0; i < 2; i++ {
		_, _, err := s.Submit(bytes.Repeat([]byte{byte(i + 1)}, 32), "sender", now)
		must(t, err)
		now = now.Add(time.Minute)
		must(t, s.Batch(now))
	}
	s.publish(true)
	if read(first)[0].ID != 2 || read(older)[0].ID != 1 {
		t.Fatal("wrong cursor")
	}
	job, manifest, err := s.loadJob(1)
	must(t, err)
	manifest.Status = "broadcast"
	manifest.Transaction = "0x" + strings.Repeat("a", 64)
	must(t, s.record(job, manifest, now))
	s.publish(true)
	if got := read(older)[0]; got.Transaction != manifest.Transaction || got.Status != "broadcast" {
		t.Fatal("stale manifest")
	}
	select {
	case <-first.updates:
		t.Fatal("unchanged page republished")
	default:
	}
}
