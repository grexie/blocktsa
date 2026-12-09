package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestStatisticsEvents(t *testing.T) {
	s := testStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.streamStats(ctx) }()
	defer func() { cancel(); <-done }()
	ch, ok := s.feed.subscribe("client")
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
			case data := <-ch:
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
		c, ok := s.feed.subscribe("client")
		if !ok {
			t.Fatal("stream capacity exhausted early")
		}
		defer s.feed.unsubscribe(c)
	}
	if _, ok := s.feed.subscribe("client"); ok {
		t.Fatal("per-IP stream capacity exceeded")
	}
}
