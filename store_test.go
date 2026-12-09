package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func must(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func testStore(t testing.TB) *Store {
	t.Helper()
	c := defaults()
	c.DB = filepath.Join(t.TempDir(), "state.db")
	s, e := openStore(c)
	must(t, e)
	t.Cleanup(func() { s.db.Close() })
	return s
}
func TestProtocol(t *testing.T) {
	a := sha256.Sum256(nil)
	b := sha512.Sum512(nil)
	expected := "cf83e1357eefb8bdf1542850d66d8007d620e4050b5715dc83f4a921d36ce9ce47d0d13c5d85f2b0ff8318d2877eec2f63b931bd47417a81a538327af927da3e\ne3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855\n"
	data := canonical([][]byte{a[:], b[:], b[:]})
	if string(data) != expected {
		t.Fatal("canonical bytes differ")
	}
	d, e := checkManifest(data, b[:])
	must(t, e)
	want := sha512.Sum512([]byte(expected))
	if !bytes.Equal(d, want[:]) {
		t.Fatal("manifest digest")
	}
	for _, bad := range []string{"", "0x1", "0x" + strings.Repeat("x", 64), hex.EncodeToString(a[:])} {
		if _, e := parseHash(bad); e == nil {
			t.Fatal("accepted", bad)
		}
	}
	h, e := parseHash(strings.ToUpper(external(b[:])))
	must(t, e)
	if !bytes.Equal(h, b[:]) {
		t.Fatal("case normalization")
	}
	for _, m := range []string{strings.TrimSpace(expected), strings.ReplaceAll(expected, "\n", "\r\n"), "\ufeff" + expected, expected + expected, strings.ToUpper(expected)} {
		if _, e := checkManifest([]byte(m), a[:]); e == nil {
			t.Fatal("accepted malformed manifest")
		}
	}
	salt := bytes.Repeat([]byte{0x42}, 32)
	got, e := document(strings.NewReader("archive"), "sha512", salt)
	must(t, e)
	if hex.EncodeToString(got) != saltVector {
		t.Fatal("salted digest", hex.EncodeToString(got))
	}
}
func TestWindowAndAmbiguity(t *testing.T) {
	s := testStore(t)
	now := time.Now().UTC()
	h := make([]byte, 64)
	_, _, e := s.Submit(h, "first", now.Add(-time.Minute))
	must(t, e)
	must(t, s.Batch(now))
	st, fresh, e := s.Submit(h, "other", now.Add(48*time.Hour-time.Nanosecond))
	must(t, e)
	if fresh || st.State != "batched" {
		t.Fatal("deduplication inside 48 hours")
	}
	_, fresh, e = s.Submit(h, "other", now.Add(48*time.Hour))
	must(t, e)
	if !fresh {
		t.Fatal("boundary resubmission")
	}
	must(t, s.Batch(nextBatch(now.Add(48*time.Hour))))
	st, e = s.Status(h, "document")
	must(t, e)
	if len(st.Manifests) != 2 || st.Manifests[0].ID == st.Manifests[1].ID || st.Manifests[0].Digest != st.Manifests[1].Digest {
		t.Fatal(st)
	}
	d, e := parseHash(st.Manifests[0].Digest)
	must(t, e)
	_, _, e = s.Submit(d, "third", now.Add(49*time.Hour))
	must(t, e)
	auto, e := s.Status(d, "")
	must(t, e)
	doc, e := s.Status(d, "document")
	must(t, e)
	if auto.State != "batched" || doc.State != "pending" {
		t.Fatal("ambiguous roles")
	}
	must(t, s.Prune(now.AddDate(2, 0, 0)))
	auto, e = s.Status(d, "manifest")
	must(t, e)
	if len(auto.Manifests) != 2 {
		t.Fatal("expired unfinalized records")
	}
}
func TestHTTPRateAndPrivacy(t *testing.T) {
	s := testStore(t)
	s.c.Proxy = "127.0.0.0/8"
	s.c.IPv6Bits = 64
	serve := handler(s)
	call := func(d, remote, xff, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://example.test/submit/"+d, nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		serve.ServeHTTP(w, r)
		return w
	}
	a := external(bytes.Repeat([]byte{1}, 32))
	b := external(bytes.Repeat([]byte{2}, 32))
	if call(a, "127.0.0.1:12", "2001:db8::1", "").Code != 202 {
		t.Fatal("submit")
	}
	w := call(b, "127.0.0.1:12", "1.2.3.4, 2001:db8::2", "")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("IPv6 rotation")
	}
	if call(a, "192.0.2.1:12", "203.0.113.1", "").Code != 202 || call(b, "192.0.2.1:12", "203.0.113.2", "").Code != 202 {
		t.Fatal("duplicate consumed quota")
	}
	if call(external(make([]byte, 32)), "192.0.2.1:12", "203.0.113.3", "").Code != 429 {
		t.Fatal("spoofed header")
	}
	if call(a, "192.0.2.1:12", "", "https://other.example").Code != 403 {
		t.Fatal("origin")
	}
	if call("0xdead", "192.0.2.1:12", "", "").Code != 400 {
		t.Fatal("malformed hash")
	}
	must(t, s.db.View(func(tx *bolt.Tx) error {
		return bucket(tx, "rates").ForEach(func(k, v []byte) error {
			if len(k) != 40 {
				return fmt.Errorf("raw identifier")
			}
			return nil
		})
	}))
	must(t, s.Batch(time.Now().Add(2*time.Minute)))
	r := httptest.NewRequest("GET", "/"+a+"/status", nil)
	out := httptest.NewRecorder()
	serve.ServeHTTP(out, r)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "batched") {
		t.Fatal(out.Body.String())
	}
}
func TestConcurrentAndRollback(t *testing.T) {
	s := testStore(t)
	now := time.Now()
	var count atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, fresh, e := s.Submit(make([]byte, 32), "ip", now)
			if e != nil {
				t.Error(e)
			}
			if fresh {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	sentinel := fmt.Errorf("abort")
	e := s.db.Update(func(tx *bolt.Tx) error {
		if e := bucket(tx, "pending").Delete(make([]byte, 32)); e != nil {
			return e
		}
		return sentinel
	})
	if e != sentinel {
		t.Fatal(e)
	}
	_, e = s.Status(make([]byte, 32), "document")
	must(t, e)
}
func TestLimitsAndEmpty(t *testing.T) {
	s := testStore(t)
	s.c.Global = 1
	s.c.Queue = 2
	s.c.Batch = 1
	now := time.Now()
	must(t, s.Batch(now))
	ms, e := s.Page(0, 10)
	must(t, e)
	if len(ms) != 0 {
		t.Fatal(ms)
	}
	for i := 0; i < 3; i++ {
		h := sha256.Sum256([]byte{byte(i)})
		_, _, e = s.Submit(h[:], fmt.Sprint(i), now.Add(time.Duration(i)*time.Minute))
		if i == 2 {
			if e != errFull {
				t.Fatal(e)
			}
		} else {
			must(t, e)
		}
		if i == 0 {
			_, _, e = s.Submit(make([]byte, 32), "other", now)
			if e != errLimit {
				t.Fatal(e)
			}
		}
	}
	must(t, s.Batch(now.Add(time.Hour)))
	ms, e = s.Page(0, 10)
	must(t, e)
	if len(ms) != 2 || ms[0].Entries != 1 {
		t.Fatal(ms)
	}
}
func BenchmarkConcurrentHTTP(b *testing.B) {
	s := testStore(b)
	s.c.PerIP = 100000
	s.c.Global = 100000
	s.c.Queue = 100000
	s.c.Batch = 10000
	h := handler(s)
	var seq atomic.Uint64
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			n := seq.Add(1)
			method, path := "GET", "/stats"
			if n%4 == 0 {
				sum := sha256.Sum256(u64(n))
				method, path = "POST", "/submit/"+external(sum[:])
			}
			r := httptest.NewRequest(method, path, nil)
			r.RemoteAddr = fmt.Sprintf("[2001:db8::%x]:1234", n)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK && w.Code != http.StatusAccepted {
				b.Fatal(w.Code)
			}
		}
	})
}
func BenchmarkBatch(b *testing.B) {
	s := testStore(b)
	s.c.PerIP = 100000
	s.c.Global = 100000
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		now := time.Now().Add(time.Duration(i) * time.Minute)
		for j := 0; j < 100; j++ {
			h := sha256.Sum256(pair(uint64(i), uint64(j)))
			_, _, e := s.Submit(h[:], "local", now)
			must(b, e)
		}
		b.StartTimer()
		must(b, s.Batch(nextBatch(now)))
	}
}
func TestCompact(t *testing.T) {
	s := testStore(t)
	h := make([]byte, 32)
	_, _, e := s.Submit(h, "local", time.Now())
	must(t, e)
	must(t, s.db.Close())
	p := filepath.Join(t.TempDir(), "compact.db")
	must(t, compact(s.c.DB, p))
	if _, e = os.Stat(p); e != nil {
		t.Fatal(e)
	}
	c := s.c
	c.DB = p
	re, e := openStore(c)
	must(t, e)
	defer re.db.Close()
	_, e = re.Status(h, "document")
	must(t, e)
	if e = compact(s.c.DB, p); e == nil {
		t.Fatal("overwrote destination")
	}
}

const saltVector = "7a21c092c056782fa24bfa5c962231e08e7383ec2bb92a09daeab8cab45ca09c60d9a5abfb7ce320682954ea61cc6cb8b5a8ccd91a088d6eab0ae10bd266f97c"

func TestExactUTCMinutesAndEmptyRecovery(t *testing.T) {
	s := testStore(t)
	end := time.Date(2026, 12, 9, 10, 31, 0, 0, time.FixedZone("UTC+1", 3600)).UTC()
	a, b, c := sha256.Sum256([]byte("before")), sha256.Sum256([]byte("at")), sha256.Sum256([]byte("after gap"))
	for i, rec := range []struct {
		h  []byte
		at time.Time
	}{{a[:], end.Add(-time.Nanosecond)}, {b[:], end}, {c[:], end.Add(2 * time.Minute)}} {
		_, fresh, e := s.Submit(rec.h, fmt.Sprint(i), rec.at)
		must(t, e)
		if !fresh {
			t.Fatal("unaccepted input")
		}
	}
	must(t, s.Batch(end.Add(-time.Nanosecond)))
	ms, e := s.Page(0, 10)
	must(t, e)
	if len(ms) != 0 {
		t.Fatal("published open minute")
	}
	must(t, s.Batch(end))
	ms, e = s.Page(0, 10)
	must(t, e)
	if len(ms) != 1 || !ms[0].WindowEnd.Equal(end) {
		t.Fatal(ms)
	}
	cfg := s.c
	must(t, s.db.Close())
	s, e = openStore(cfg)
	must(t, e)
	defer s.db.Close()
	must(t, s.Batch(end.Add(5*time.Minute+time.Second)))
	must(t, s.Batch(end.Add(24*time.Hour)))
	ms, e = s.Page(0, 10)
	must(t, e)
	if len(ms) != 3 {
		t.Fatal(ms)
	}
	for i, expected := range []struct {
		h     []byte
		start time.Time
	}{{c[:], end.Add(2 * time.Minute)}, {b[:], end}, {a[:], end.Add(-time.Minute)}} {
		m := ms[i]
		if m.WindowStart != expected.start || m.WindowEnd != expected.start.Add(time.Minute) || m.Entries != 1 {
			t.Fatal(m)
		}
		data, _, e := s.ReadManifest(expected.h, "document", m.Digest)
		must(t, e)
		if string(data) != hex.EncodeToString(expected.h)+"\n" {
			t.Fatal("mixed UTC windows")
		}
	}
	e = s.db.View(func(tx *bolt.Tx) error {
		for _, n := range []string{"meta", "bytes", "digest", "jobs", "due"} {
			if bucket(tx, n).Stats().KeyN != 3 {
				return fmt.Errorf("unexpected %s for an empty minute", n)
			}
		}
		return nil
	})
	must(t, e)
}

func TestOneNewHashPerIPPerUTCMinute(t *testing.T) {
	s := testStore(t)
	end := time.Date(2026, 12, 9, 9, 31, 0, 0, time.UTC)
	before := end.Add(-time.Nanosecond)
	a := sha256.Sum256([]byte("A"))
	b := sha512.Sum512([]byte("B"))
	c := sha512.Sum512([]byte("C"))
	d := sha256.Sum256([]byte("D"))
	submit := func(h []byte, ip string, at time.Time, wantFresh bool, wantErr error) {
		t.Helper()
		_, fresh, e := s.Submit(h, ip, at)
		if fresh != wantFresh || e != wantErr {
			t.Fatalf("fresh=%v err=%v, expected %v %v", fresh, e, wantFresh, wantErr)
		}
	}
	submit(a[:], "2001:db8::1", before, true, nil)
	submit(b[:], "2001:db8::1", before, false, errLimit)
	submit(a[:], "2001:db8::2", before, false, nil)
	submit(c[:], "2001:db8::2", before, true, nil)
	submit(b[:], "2001:db8::1", end, true, nil)
	submit(d[:], "2001:db8::1", end.Add(59*time.Second), false, errLimit)
	submit(d[:], "2001:db8::1", end.Add(time.Minute), true, nil)
}

func TestSharedEndpointLimitSurvivesRestart(t *testing.T) {
	s := testStore(t)
	at := time.Now().UTC().Truncate(time.Minute)
	for i := 0; i < 15; i++ {
		must(t, s.request("fixed", at.Add(time.Minute-time.Nanosecond)))
	}
	if e := s.request("fixed", at.Add(time.Minute-time.Nanosecond)); e != errRequests {
		t.Fatal(e)
	}
	c := s.c
	must(t, s.db.Close())
	s, e := openStore(c)
	must(t, e)
	defer s.db.Close()
	if e := s.request("fixed", at); e != errRequests {
		t.Fatal("restart reset quota")
	}
	must(t, s.request("fixed", at.Add(time.Minute)))
	h := handler(s)
	for i := 0; i < 16; i++ {
		paths := []string{"/stats", "/readyz", "/manifests", "/healthz", "/openapi.json", "/stats/events", "/manifests/events"}
		path := paths[i%len(paths)]
		r := httptest.NewRequest("HEAD", path, nil)
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if i < 15 && out.Code != 200 || i == 15 && (out.Code != 429 || out.Header().Get("Retry-After") == "") {
			t.Fatal(i, out.Code)
		}
	}
}

func TestVerifiedProxyHop(t *testing.T) {
	trusted, _ := prefixes("10.0.0.5/32")
	edges, _ := prefixes("203.0.113.0/24")
	for _, row := range []struct{ peer, xff, want string }{{"10.0.0.5", "203.0.113.2", "198.51.100.3"}, {"10.0.0.5", "203.0.113.2, 192.0.2.9", "192.0.2.9"}, {"192.0.2.4", "203.0.113.2", "192.0.2.4"}} {
		r := httptest.NewRequest("GET", "/stats", nil)
		r.RemoteAddr = row.peer + ":1234"
		r.Header.Set("X-Forwarded-For", row.xff)
		r.Header.Set("CF-Connecting-IP", "198.51.100.3")
		ip, e := clientID(r, trusted, edges, 128)
		must(t, e)
		if ip != row.want {
			t.Fatal(ip, row.want)
		}
	}
}
func TestServedSkill(t *testing.T) {
	s := testStore(t)
	want, e := os.ReadFile("skills/blocktsa/SKILL.md")
	must(t, e)
	for _, path := range []string{"/SKILL.md", "/skills/blocktsa/SKILL.md"} {
		r := httptest.NewRequest("GET", path, nil)
		out := httptest.NewRecorder()
		handler(s).ServeHTTP(out, r)
		if out.Code != 200 || !strings.HasPrefix(out.Header().Get("Content-Type"), "text/markdown") || !bytes.Equal(want, out.Body.Bytes()) {
			t.Fatal(path, out.Code)
		}
	}
}

func TestReservationRollsBackWhenOverBudget(t *testing.T) {
	s := testStore(t)
	s.c.DayFee = s.c.MaxFee
	now := time.Now()
	first := Job{}
	must(t, s.db.Update(func(tx *bolt.Tx) error { return s.reserve(tx, &first, now) }))
	if first.Reserve != s.c.MaxFee {
		t.Fatal(first.Reserve)
	}
	e := s.db.Update(func(tx *bolt.Tx) error { return s.reserve(tx, &Job{}, now) })
	if e == nil {
		t.Fatal("exceeded daily limit")
	}
	must(t, s.db.View(func(tx *bolt.Tx) error {
		if amount(bucket(tx, "costs"), "reserved").Int64() != first.Reserve {
			return fmt.Errorf("changed reservation after rejection")
		}
		return nil
	}))
}
