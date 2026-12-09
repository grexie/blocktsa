package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	errLimit   = errors.New("submission rate limit reached")
	errFull    = errors.New("submission capacity reached")
	errMissing = errors.New("no matching record")
)

type Store struct {
	db      *bolt.DB
	c       Config
	started time.Time
	feed    liveFeed
}
type Manifest struct {
	WindowStart time.Time  `json:"windowStart"`
	WindowEnd   time.Time  `json:"windowEnd"`
	ID          uint64     `json:"id"`
	Digest      string     `json:"digest"`
	Algorithm   string     `json:"algorithm"`
	Status      string     `json:"status"`
	ChainID     int64      `json:"chainId"`
	Network     string     `json:"network"`
	Contract    string     `json:"contract"`
	Transaction string     `json:"transaction,omitempty"`
	LogIndex    *uint      `json:"logIndex,omitempty"`
	BlockNumber uint64     `json:"blockNumber,omitempty"`
	BlockHash   string     `json:"blockHash,omitempty"`
	Timestamp   *time.Time `json:"timestamp,omitempty"`
	Finalized   bool       `json:"finalized"`
	Entries     int        `json:"entries"`
	Size        int        `json:"size"`
	URL         string     `json:"manifestUrl"`
	Created     time.Time  `json:"createdAt"`
	Expires     *time.Time `json:"expiresAt,omitempty"`
	Cost        string     `json:"costWei,omitempty"`
}
type Status struct {
	Hash        string     `json:"hash"`
	State       string     `json:"status"`
	Submitted   *time.Time `json:"submittedAt,omitempty"`
	Next        *time.Time `json:"nextBatchAt,omitempty"`
	StatusURL   string     `json:"statusUrl"`
	ManifestURL string     `json:"manifestUrl"`
	Manifests   []Manifest `json:"manifests"`
}
type Job struct {
	IncludedFee *includedCost `json:",omitempty"`
	ScanFrom    uint64
	Reserve     int64
	Signed      []byte
	Hashes      []string
	Nonce       uint64
	LastSigned  time.Time
	Attempts    int
	Due         int64
	Observed    bool
}

var buckets = []string{"pending", "fifo", "windows", "bytes", "meta", "doc", "digest", "rates", "requests", "expiry", "jobs", "due", "settings", "stats", "costs", "recent", "included-fees"}

func openStore(c Config) (*Store, error) {
	if e := os.MkdirAll(filepath.Dir(c.DB), 0700); e != nil {
		return nil, e
	}
	db, e := bolt.Open(c.DB, 0600, &bolt.Options{Timeout: time.Second})
	if e != nil {
		return nil, e
	}
	e = db.Update(func(t *bolt.Tx) error {
		for _, n := range buckets {
			if _, e := t.CreateBucketIfNotExists([]byte(n)); e != nil {
				return e
			}
		}
		cfg := bucket(t, "settings")
		if cfg.Get([]byte("ip-key")) == nil {
			k := make([]byte, 32)
			if _, e := rand.Read(k); e != nil {
				return e
			}
			return cfg.Put([]byte("ip-key"), k)
		}
		return nil
	})
	if e != nil {
		db.Close()
		return nil, e
	}
	return &Store{db: db, c: c, started: time.Now(), feed: liveFeed{changed: make(chan struct{}, 1), listeners: make(map[*subscription]struct{})}}, nil
}
func bucket(t *bolt.Tx, n string) *bolt.Bucket { return t.Bucket([]byte(n)) }
func u64(n uint64) []byte                      { return binary.BigEndian.AppendUint64(nil, n) }
func num(b []byte) uint64 {
	if len(b) != 8 {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}
func pair(a, b uint64) []byte { return append(u64(a), u64(b)...) }
func index(h []byte, id uint64) []byte {
	k := append([]byte{byte(len(h))}, h...)
	return append(k, u64(^id)...)
}
func putJSON(b *bolt.Bucket, k []byte, v any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	return b.Put(k, raw)
}
func getJSON(b *bolt.Bucket, k []byte, v any) error {
	raw := b.Get(k)
	if raw == nil {
		return errMissing
	}
	return json.Unmarshal(raw, v)
}
func counter(t *bolt.Tx, k string) uint64 { return num(bucket(t, "stats").Get([]byte(k))) }
func add(t *bolt.Tx, k string, n int) error {
	return bucket(t, "stats").Put([]byte(k), u64(counter(t, k)+uint64(n)))
}
func matches(t *bolt.Tx, table string, h []byte, fn func(Manifest) bool) error {
	prefix := index(h, 0)[:len(h)+1]
	cur := bucket(t, table).Cursor()
	for k, _ := cur.Seek(prefix); bytes.HasPrefix(k, prefix); k, _ = cur.Next() {
		var m Manifest
		if e := getJSON(bucket(t, "meta"), u64(^num(k[len(prefix):])), &m); e != nil {
			return e
		}
		if !fn(m) {
			break
		}
	}
	return nil
}
func statusIn(t *bolt.Tx, h []byte, kind string) (Status, error) {
	x := external(h)
	s := Status{Hash: x, State: "unknown", StatusURL: "/" + x + "/status", ManifestURL: "/" + x + "/manifest", Manifests: []Manifest{}}
	if kind != "document" && len(h) == 64 {
		if e := matches(t, "digest", h, func(m Manifest) bool { s.Manifests = append(s.Manifests, m); return true }); e != nil {
			return s, e
		}
	}
	if kind == "document" || len(s.Manifests) == 0 && kind != "manifest" {
		if e := matches(t, "doc", h, func(m Manifest) bool { s.Manifests = append(s.Manifests, m); return true }); e != nil {
			return s, e
		}
		if ts := bucket(t, "pending").Get(h); ts != nil {
			at := time.Unix(0, int64(num(ts))).UTC()
			next := nextBatch(at)
			s.Submitted = &at
			s.Next = &next
			s.State = "pending"
		}
	}
	if s.State == "unknown" {
		if len(s.Manifests) == 0 {
			return s, errMissing
		}
		s.State = s.Manifests[0].Status
	}
	return s, nil
}
func (s *Store) Status(h []byte, kind string) (st Status, err error) {
	err = s.db.View(func(t *bolt.Tx) error { var e error; st, e = statusIn(t, h, kind); return e })
	return
}
func expireRates(t *bolt.Tx, now time.Time) error {
	cutoff := uint64(now.UTC().Truncate(time.Minute).Unix())
	for _, table := range []string{"rates", "requests"} {
		cur := bucket(t, table).Cursor()
		for i := 0; i < 2048; i++ {
			key, _ := cur.First()
			if key == nil || num(key[:8]) >= cutoff {
				break
			}
			if e := cur.Delete(); e != nil {
				return e
			}
		}
	}
	return nil
}

const requestLimit = 15

var errRequests = errors.New("15 requests per UTC minute allowed")

func ipKey(t *bolt.Tx, window uint64, ip string) []byte {
	mac := hmac.New(sha256.New, bucket(t, "settings").Get([]byte("ip-key")))
	mac.Write(u64(window))
	mac.Write([]byte(ip))
	return append(u64(window), mac.Sum(nil)...)
}
func (s *Store) request(ip string, now time.Time) error {
	return s.db.Update(func(t *bolt.Tx) error {
		if now.IsZero() {
			now = time.Now()
		}
		minute := uint64(now.UTC().Truncate(time.Minute).Unix())
		b := bucket(t, "requests")
		key := ipKey(t, minute, ip)
		n := num(b.Get(key))
		if n >= requestLimit {
			return errRequests
		}
		// Bound the number of short-lived identities even during distributed traffic.
		if n == 0 {
			if err := expireRates(t, now); err != nil {
				return err
			}
			cfg := bucket(t, "settings")
			k := []byte("request-window")
			v := cfg.Get(k)
			var total uint64
			if len(v) == 16 && num(v[:8]) == minute {
				total = num(v[8:])
			}
			if total >= 20000 {
				return errFull
			}
			if e := cfg.Put(k, pair(minute, total+1)); e != nil {
				return e
			}
		}
		return b.Put(key, u64(n+1))
	})
}
func (s *Store) Submit(h []byte, ip string, now time.Time) (st Status, accepted bool, err error) {
	err = s.db.Update(func(t *bolt.Tx) error {
		if now.IsZero() {
			now = time.Now()
		}
		now = now.UTC()
		var e error
		st, e = statusIn(t, h, "document")
		if e != nil && !errors.Is(e, errMissing) {
			return e
		}
		if st.State == "pending" || len(st.Manifests) > 0 && now.Before(st.Manifests[0].Created.Add(48*time.Hour)) {
			return nil
		}
		if counter(t, "pending") >= uint64(s.c.Queue) || t.Size() >= s.c.MaxDB {
			return errFull
		}
		if e = expireRates(t, now); e != nil {
			return e
		}
		window := uint64(now.Truncate(time.Minute).Unix())
		id := ipKey(t, window, ip)
		rates := bucket(t, "rates")
		n := num(rates.Get(id))
		slots := bucket(t, "windows")
		used := num(slots.Get(u64(window)))
		if n >= uint64(s.c.PerIP) || used >= uint64(s.c.Global) || used >= uint64(s.c.Batch) {
			return errLimit
		}
		if closed := bucket(t, "settings").Get([]byte("last-window")); closed != nil && window <= num(closed) {
			return errFull
		}
		seq, e := bucket(t, "fifo").NextSequence()
		if e != nil {
			return e
		}
		for _, op := range []error{rates.Put(id, u64(n+1)), slots.Put(u64(window), u64(used+1)), bucket(t, "fifo").Put(pair(window, seq), h), bucket(t, "pending").Put(h, u64(uint64(now.UnixNano()))), add(t, "pending", 1), add(t, "accepted", 1)} {
			if op != nil {
				return op
			}
		}
		st.State = "pending"
		st.Submitted = &now
		next := nextBatch(now)
		st.Next = &next
		accepted = true
		t.OnCommit(s.feed.notify)
		return nil
	})
	return
}
func (s *Store) Batch(now time.Time) error {
	for {
		more, err := s.batchOne(now)
		if err != nil || !more {
			return err
		}
	}
}
func (s *Store) batchOne(now time.Time) (more bool, err error) {
	err = s.db.Update(func(t *bolt.Tx) error {
		if err := expireRates(t, now); err != nil {
			return err
		}
		cur := bucket(t, "fifo").Cursor()
		var hs, keys [][]byte
		first, _ := cur.First()
		if first == nil {
			return nil
		}
		window := num(first[:8])
		if window >= uint64(now.UTC().Truncate(time.Minute).Unix()) {
			return nil
		}
		for k, h := cur.First(); k != nil && num(k[:8]) == window; k, h = cur.Next() {
			hs = append(hs, bytes.Clone(h))
			keys = append(keys, bytes.Clone(k))
		}
		if len(hs) == 0 {
			return nil
		}
		data := canonical(hs)
		d := sha512.Sum512(data)
		id, e := bucket(t, "meta").NextSequence()
		if e != nil {
			return e
		}
		digest := external(d[:])
		start := time.Unix(int64(window), 0).UTC()
		m := Manifest{WindowStart: start, WindowEnd: start.Add(time.Minute), ID: id, Digest: digest, Algorithm: "sha512", Status: "batched", ChainID: s.c.ChainID, Network: s.c.Network, Contract: s.c.Contract, Entries: len(hs), Size: len(data), Created: now.UTC(), URL: "/" + digest + "/manifest"}
		for i, h := range hs {
			for _, op := range []error{bucket(t, "fifo").Delete(keys[i]), bucket(t, "pending").Delete(h), bucket(t, "doc").Put(index(h, id), []byte{})} {
				if op != nil {
					return op
				}
			}
		}
		more = true
		t.OnCommit(s.feed.notify)
		due := now.UnixNano()
		for _, op := range []error{bucket(t, "windows").Delete(u64(window)), bucket(t, "settings").Put([]byte("last-window"), u64(window)), bucket(t, "bytes").Put(u64(id), data), putJSON(bucket(t, "meta"), u64(id), m), bucket(t, "digest").Put(index(d[:], id), []byte{}), putJSON(bucket(t, "jobs"), u64(id), Job{Due: due}), bucket(t, "due").Put(pair(uint64(due), id), []byte{}), add(t, "pending", -len(hs)), add(t, "generated", 1), add(t, "manifestBytes", len(data))} {
			if op != nil {
				return op
			}
		}
		return nil
	})
	return
}
func (s *Store) Prune(now time.Time) error {
	var due bool
	if err := s.db.View(func(t *bolt.Tx) error {
		k, _ := bucket(t, "expiry").Cursor().First()
		due = k != nil && num(k[:8]) <= uint64(now.UnixNano())
		return nil
	}); err != nil || !due {
		return err
	}
	return s.db.Update(func(t *bolt.Tx) error {
		c := bucket(t, "expiry").Cursor()
		k, _ := c.First()
		if k == nil || num(k[:8]) > uint64(now.UnixNano()) {
			return nil
		}
		t.OnCommit(s.feed.notify)
		id := num(k[8:])
		var m Manifest
		if e := getJSON(bucket(t, "meta"), u64(id), &m); e != nil {
			return e
		}
		if !m.Finalized {
			return errors.New("invalid expiry index")
		}
		data := bucket(t, "bytes").Get(u64(id))
		if len(data) == 0 {
			return errors.New("missing manifest")
		}
		for _, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
			h, e := parseHash("0x" + string(line))
			if e != nil {
				return e
			}
			if e = bucket(t, "doc").Delete(index(h, id)); e != nil {
				return e
			}
		}
		d, e := parseHash(m.Digest)
		if e != nil {
			return e
		}
		for _, op := range []error{bucket(t, "digest").Delete(index(d, id)), bucket(t, "meta").Delete(u64(id)), bucket(t, "bytes").Delete(u64(id)), bucket(t, "expiry").Delete(bytes.Clone(k))} {
			if op != nil {
				return op
			}
		}
		return nil
	})
}
func (s *Store) ReadManifest(h []byte, kind, specific string) (data []byte, m Manifest, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		digestMatched := false
		resolve := func(table string, final bool) error {
			return matches(t, table, h, func(v Manifest) bool {
				if table == "digest" {
					digestMatched = true
				}
				if specific != "" && v.Digest != specific || final && specific == "" && !v.Finalized {
					return true
				}
				m = v
				data = bytes.Clone(bucket(t, "bytes").Get(u64(m.ID)))
				return false
			})
		}
		if kind != "document" && len(h) == 64 {
			if e := resolve("digest", false); e != nil {
				return e
			}
			if digestMatched {
				if m.ID == 0 {
					return errMissing
				}
				return nil
			}
		}
		if kind != "manifest" {
			if e := resolve("doc", true); e != nil {
				return e
			}
		}
		if m.ID == 0 {
			return errMissing
		}
		return nil
	})
	return
}
func (s *Store) Page(before uint64, limit int) (ms []Manifest, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		ms, err = pageRecords(t, before, limit)
		return err
	})
	return
}

func pageRecords(t *bolt.Tx, before uint64, limit int) ([]Manifest, error) {
	ms := []Manifest{}
	c := bucket(t, "meta").Cursor()
	k, v := c.Last()
	if before != 0 {
		k, _ = c.Seek(u64(before))
		if k == nil {
			k, v = c.Last()
		} else {
			k, v = c.Prev()
		}
	}
	for ; k != nil && len(ms) < limit; k, v = c.Prev() {
		var m Manifest
		if e := json.Unmarshal(v, &m); e != nil {
			return nil, e
		}
		ms = append(ms, m)
	}
	return ms, nil
}

func (s *Store) Stats(now time.Time) (map[string]any, error) {
	info, e := os.Stat(s.c.DB)
	if e != nil {
		return nil, e
	}
	v := map[string]any{"anchoring": s.c.AnchorMode, "network": s.c.Network, "chainId": s.c.ChainID, "contract": s.c.Contract, "databaseBytes": info.Size(), "uptimeSeconds": int64(time.Since(s.started).Seconds()), "nextBatchAt": nextBatch(now)}
	e = s.db.View(func(t *bolt.Tx) error {
		for _, k := range []string{"accepted", "generated", "anchored", "finalized", "pending"} {
			v[k] = counter(t, k)
		}
		v["averageManifestBytes"] = 0.
		if n := counter(t, "generated"); n > 0 {
			v["averageManifestBytes"] = float64(counter(t, "manifestBytes")) / float64(n)
		}
		deployment, err := storedDeployment(t)
		if err != nil {
			return err
		}
		for _, p := range []struct{ name, layout string }{{"daily", "2006-01-02"}, {"monthly", "2006-01"}, {"annual", "2006"}} {
			key := now.UTC().Format(p.layout)
			b := bucket(t, "costs")
			total := amount(b, key)
			total.Add(total, amount(b, "included:"+key))
			if deployment != nil && deployment.Timestamp.UTC().Format(p.layout) == key {
				value, ok := new(big.Int).SetString(deployment.Wei, 10)
				if !ok || value.Sign() < 0 {
					return errors.New("invalid deployment cost")
				}
				total.Add(total, value)
			}
			v[p.name+"Wei"] = total.String()
			v[p.name+"Eth"] = displayETH(total)
		}
		recent, err := recentFees(t, deployment)
		v["recentCosts"] = recent
		return err
	})
	return v, e
}
func (s *Store) pin(key, identity string) error {
	return s.db.Update(func(t *bolt.Tx) error {
		b := bucket(t, "settings")
		old := b.Get([]byte(key))
		if old != nil && string(old) != identity {
			return fmt.Errorf("database belongs to another chain, contract or wallet")
		}
		return b.Put([]byte(key), []byte(identity))
	})
}
