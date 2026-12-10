package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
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
type MerkleBatch struct {
	WindowStart time.Time  `json:"windowStart"`
	WindowEnd   time.Time  `json:"windowEnd"`
	ID          uint64     `json:"id"`
	MerkleRoot  string     `json:"merkleRoot"`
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
	LeafCount   int        `json:"leafCount"`
	Created     time.Time  `json:"createdAt"`
	Expires     *time.Time `json:"expiresAt,omitempty"`
	Cost        string     `json:"costWei,omitempty"`
}
type Status struct {
	Hash      string        `json:"hash"`
	State     string        `json:"status"`
	Submitted *time.Time    `json:"submittedAt,omitempty"`
	Next      *time.Time    `json:"nextBatchAt,omitempty"`
	StatusURL string        `json:"statusUrl"`
	ProofURL  string        `json:"proofUrl"`
	Batches   []MerkleBatch `json:"batches"`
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

var buckets = []string{"pending", "fifo", "windows", "nodes", "leaves", "batches", "documents", "rates", "requests", "expiry", "jobs", "due", "settings", "stats", "costs", "recent", "included-fees"}

func openStore(c Config) (*Store, error) {
	if e := os.MkdirAll(filepath.Dir(c.DB), 0700); e != nil {
		return nil, e
	}
	db, e := bolt.Open(c.DB, 0600, &bolt.Options{Timeout: time.Second})
	if e != nil {
		return nil, e
	}
	e = db.Update(func(t *bolt.Tx) error {
		if bucket(t, "settings") == nil || string(bucket(t, "settings").Get([]byte("format"))) != commitmentAlgorithm {
			if first, _ := t.Cursor().First(); first != nil {
				return errors.New("database format mismatch; initialize an empty database")
			}
		}
		for _, n := range buckets {
			if _, e := t.CreateBucketIfNotExists([]byte(n)); e != nil {
				return e
			}
		}
		cfg := bucket(t, "settings")
		if e := cfg.Put([]byte("format"), []byte(commitmentAlgorithm)); e != nil {
			return e
		}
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
func matches(t *bolt.Tx, h []byte, fn func(MerkleBatch, int) bool) error {
	prefix := index(h, 0)[:len(h)+1]
	cur := bucket(t, "documents").Cursor()
	for k, v := cur.Seek(prefix); bytes.HasPrefix(k, prefix); k, v = cur.Next() {
		var m MerkleBatch
		if e := getJSON(bucket(t, "batches"), u64(^num(k[len(prefix):])), &m); e != nil {
			return e
		}
		if len(v) != 8 {
			return errors.New("invalid document index")
		}
		if !fn(m, int(num(v))) {
			break
		}
	}
	return nil
}

func statusIn(t *bolt.Tx, h []byte) (Status, error) {
	x := external(h)
	s := Status{Hash: x, State: "unknown", StatusURL: "/" + x + "/status", ProofURL: "/" + x + "/proof", Batches: []MerkleBatch{}}
	if e := matches(t, h, func(m MerkleBatch, _ int) bool { s.Batches = append(s.Batches, m); return true }); e != nil {
		return s, e
	}
	if ts := bucket(t, "pending").Get(h); ts != nil {
		at := time.Unix(0, int64(num(ts))).UTC()
		next := nextBatch(at)
		s.Submitted, s.Next, s.State = &at, &next, "pending"
	} else if len(s.Batches) != 0 {
		s.State = s.Batches[0].Status
	} else {
		return s, errMissing
	}
	return s, nil
}

func (s *Store) Status(h []byte) (st Status, err error) {
	err = s.db.View(func(t *bolt.Tx) error { var e error; st, e = statusIn(t, h); return e })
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
		st, e = statusIn(t, h)
		if e != nil && !errors.Is(e, errMissing) {
			return e
		}
		if st.State == "pending" || len(st.Batches) > 0 && now.Before(st.Batches[0].Created.Add(48*time.Hour)) {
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
		leaves, nodes, e := buildTree(hs)
		if e != nil {
			return e
		}
		id, e := bucket(t, "batches").NextSequence()
		if e != nil {
			return e
		}
		key := u64(id)
		start := time.Unix(int64(window), 0).UTC()
		m := MerkleBatch{WindowStart: start, WindowEnd: start.Add(time.Minute), ID: id, MerkleRoot: external(nodes[0][:]), Status: "batched", ChainID: s.c.ChainID, Network: s.c.Network, Contract: s.c.Contract, LeafCount: len(leaves), Created: now.UTC()}
		if e = storeTree(t, id, leaves, nodes); e != nil {
			return e
		}
		for i, h := range hs {
			if e = bucket(t, "fifo").Delete(keys[i]); e != nil {
				return e
			}
			if e = bucket(t, "pending").Delete(h); e != nil {
				return e
			}
		}
		more = true
		t.OnCommit(s.feed.notify)
		due := now.UnixNano()
		for _, op := range []error{bucket(t, "windows").Delete(u64(window)), bucket(t, "settings").Put([]byte("last-window"), u64(window)), putJSON(bucket(t, "batches"), key, m), putJSON(bucket(t, "jobs"), key, Job{Due: due}), bucket(t, "due").Put(pair(uint64(due), id), []byte{}), add(t, "pending", -len(hs)), add(t, "generated", 1), add(t, "leafCount", len(leaves)), add(t, "inclusionNodes", inclusionNodes(len(leaves)))} {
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
		var m MerkleBatch
		if e := getJSON(bucket(t, "batches"), u64(id), &m); e != nil {
			return e
		}
		if !m.Finalized {
			return errors.New("invalid expiry index")
		}
		key := u64(id)
		leaves := bucket(t, "leaves").Bucket(key)
		if leaves == nil {
			return errors.New("missing batch leaves")
		}
		if e := leaves.ForEach(func(h, _ []byte) error {
			return bucket(t, "documents").Delete(index(h, id))
		}); e != nil {
			return e
		}
		for _, op := range []error{bucket(t, "leaves").DeleteBucket(key), bucket(t, "nodes").DeleteBucket(key), bucket(t, "batches").Delete(key), bucket(t, "expiry").Delete(bytes.Clone(k))} {
			if op != nil {
				return op
			}
		}
		return nil
	})
}

func storeTree(t *bolt.Tx, id uint64, leaves [][]byte, nodes []merkleHash) error {
	key := u64(id)
	leafKeys, err := bucket(t, "leaves").CreateBucket(key)
	if err != nil {
		return err
	}
	tree, err := bucket(t, "nodes").CreateBucket(key)
	if err != nil {
		return err
	}
	for i, h := range leaves {
		if err = leafKeys.Put(h, nil); err != nil {
			return err
		}
		if err = bucket(t, "documents").Put(index(h, id), u64(uint64(i))); err != nil {
			return err
		}
	}
	for i := range nodes {
		if err = tree.Put(u64(uint64(i)), nodes[i][:]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ReadProof(h []byte, batch uint64) (p Proof, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		var chosen MerkleBatch
		var index int
		if err := matches(t, h, func(m MerkleBatch, i int) bool {
			if (batch == 0 || batch == m.ID) && (m.Status == "safe" || m.Finalized) {
				chosen, index = m, i
				return false
			}
			return true
		}); err != nil {
			return err
		}
		if chosen.ID == 0 {
			return errMissing
		}
		tree := bucket(t, "nodes").Bucket(u64(chosen.ID))
		if tree == nil {
			return errors.New("missing Merkle tree")
		}
		path, err := makePath(index, chosen.LeafCount, func(offset int) []byte {
			return tree.Get(u64(uint64(offset)))
		})
		if err != nil {
			return err
		}
		p = Proof{Version: 1, CommitmentAlgorithm: commitmentAlgorithm, DocumentHash: external(h), HashAlgorithm: hashAlgorithm(len(h)), MerkleRoot: chosen.MerkleRoot, LeafIndex: &index, LeafCount: chosen.LeafCount, MerkleProof: path, Transaction: chosen.Transaction, Contract: chosen.Contract, Chain: chosen.Network, ChainID: chosen.ChainID, BlockNumber: &chosen.BlockNumber, BlockHash: chosen.BlockHash, LogIndex: chosen.LogIndex, Timestamp: chosen.Timestamp}
		return nil
	})
	return
}

func (s *Store) Page(before uint64, limit int) (ms []MerkleBatch, err error) {
	err = s.db.View(func(t *bolt.Tx) error {
		ms, err = pageRecords(t, before, limit)
		return err
	})
	return
}

func pageRecords(t *bolt.Tx, before uint64, limit int) ([]MerkleBatch, error) {
	ms := []MerkleBatch{}
	c := bucket(t, "batches").Cursor()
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
		var m MerkleBatch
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
		v["averageLeavesPerBatch"] = 0.
		v["averageProofBytes"] = 0.
		if leaves := counter(t, "leafCount"); leaves > 0 {
			v["averageLeavesPerBatch"] = float64(leaves) / float64(counter(t, "generated"))
			v["averageProofBytes"] = 64 * float64(counter(t, "inclusionNodes")) / float64(leaves)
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
