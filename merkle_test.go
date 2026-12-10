package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

type merkleVector struct {
	Name   string
	Root   string
	Nodes  []string
	Leaves []struct {
		DocumentHex   string
		HashAlgorithm string
		AlgorithmID   int
		DocumentHash  string
		LeafHash      string
		Index         int
		Count         int
		Path          []Sibling
		Valid         bool
	}
}

func TestMerkleVectors(t *testing.T) {
	raw, err := os.ReadFile("docs/merkle-vectors.json")
	must(t, err)
	var vectors []merkleVector
	must(t, json.Unmarshal(raw, &vectors))
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			var inputs [][]byte
			for i := len(v.Leaves) - 1; i >= 0; i-- {
				leaf := v.Leaves[i]
				text, err := hex.DecodeString(leaf.DocumentHex)
				must(t, err)
				doc, err := document(bytes.NewReader(text), leaf.HashAlgorithm, nil)
				must(t, err)
				hash := leafHash(doc)
				if external(doc) != leaf.DocumentHash || external(hash[:]) != leaf.LeafHash || int(byte(len(doc)/32)) != leaf.AlgorithmID {
					t.Fatal("document and leaf hash do not match vector")
				}
				inputs = append(inputs, doc, doc)
			}
			ordered, nodes, err := buildTree(inputs)
			must(t, err)
			if len(ordered) != len(v.Leaves) || len(nodes) != len(v.Nodes) || external(nodes[0][:]) != v.Root {
				t.Fatal("unexpected Merkle tree")
			}
			for i, node := range nodes {
				if external(node[:]) != v.Nodes[i] {
					t.Fatalf("node %d differs", i)
				}
			}
			for i, leaf := range v.Leaves {
				path, err := makePath(i, len(ordered), func(n int) []byte { return nodes[n][:] })
				must(t, err)
				if !reflect.DeepEqual(path, leaf.Path) || external(ordered[i]) != leaf.DocumentHash || i != leaf.Index || len(ordered) != leaf.Count {
					t.Fatal("path differs from vector")
				}
				root, err := proofRoot(ordered[i], leaf.Index, leaf.Count, path)
				if (err == nil && external(root[:]) == v.Root) != leaf.Valid {
					t.Fatal("unexpected proof result")
				}
			}
		})
	}
}

func TestMerkleTampering(t *testing.T) {
	a := sha256.Sum256([]byte("a"))
	b := sha512.Sum512([]byte("b"))
	c := sha512.Sum512([]byte("c"))
	p := sampleProof(t, c[:], [][]byte{b[:], c[:], a[:]})
	t.Run("bad shape and path", func(t *testing.T) {
		bad := []Proof{p, p, p, p, p, p, p}
		bad[0].LeafCount = 0
		wrongIndex := p.LeafCount
		bad[1].LeafIndex = &wrongIndex
		bad[2].MerkleProof = p.MerkleProof[:len(p.MerkleProof)-1]
		bad[3].MerkleProof = append(append([]Sibling{}, p.MerkleProof...), p.MerkleProof[0])
		bad[4].MerkleProof = append([]Sibling{}, p.MerkleProof...)
		bad[4].MerkleProof[0].Side = "up"
		bad[5].MerkleProof = append([]Sibling{}, p.MerkleProof...)
		bad[5].MerkleProof[0].Hash = external(make([]byte, 64))
		bad[6].DocumentHash = external(b[:])
		for i, p := range bad {
			if err := p.validate(); err == nil {
				t.Fatalf("accepted mutation %d", i)
			}
		}
	})
	t.Run("incorrect salt", func(t *testing.T) {
		doc := []byte("private")
		salt := bytes.Repeat([]byte{92}, 32)
		h, err := document(bytes.NewReader(doc), "sha512", salt)
		must(t, err)
		p := sampleProof(t, h, [][]byte{h})
		p.Hashing, p.Salt = "blocktsa-salted-v1", hex.EncodeToString(bytes.Repeat([]byte{18}, 32))
		path := filepath.Join(t.TempDir(), "saved.proof")
		f, err := os.Create(path)
		must(t, err)
		must(t, writeProof(f, p))
		must(t, f.Close())
		input := filepath.Join(t.TempDir(), "document")
		must(t, os.WriteFile(input, doc, 0600))
		if err = fileCommand(t.Context(), defaults(), []string{"verify", input, "--proof", path}); err == nil || err.Error() != "document hash mismatch" {
			t.Fatal(err)
		}
	})
}

func TestIndexedSafeProofAndRollback(t *testing.T) {
	s := testStore(t)
	s.c.Contract = "0x" + hex.EncodeToString(make([]byte, 20))
	at := time.Now().UTC().Truncate(time.Minute)
	a := sha256.Sum256([]byte("first"))
	b := sha512.Sum512([]byte("second"))
	for i, h := range [][]byte{a[:], b[:]} {
		_, _, err := s.Submit(h, string(rune('a'+i)), at)
		must(t, err)
	}
	nodesBucket := []byte("nodes")
	must(t, s.db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket(nodesBucket) }))
	// A colliding tree bucket forces a write failure after the batch ID is allocated.
	must(t, s.db.Update(func(tx *bolt.Tx) error {
		root, e := tx.CreateBucket(nodesBucket)
		if e != nil {
			return e
		}
		_, e = root.CreateBucket(u64(1))
		return e
	}))
	if err := s.Batch(at.Add(time.Minute)); err == nil {
		t.Fatal("expected colliding node bucket to abort batch")
	}
	state, err := s.Status(a[:])
	must(t, err)
	if state.State != "pending" {
		t.Fatal(state)
	}
	must(t, s.db.Update(func(tx *bolt.Tx) error { return bucket(tx, "nodes").DeleteBucket(u64(1)) }))
	must(t, s.Batch(at.Add(time.Minute)))
	if _, err := s.ReadProof(a[:], 0); !errors.Is(err, errMissing) {
		t.Fatal("proof served before safe inclusion", err)
	}
	job, batch, err := s.loadJob(1)
	must(t, err)
	ts := at.Add(time.Minute)
	logIndex := uint(1)
	batch.Status, batch.Timestamp, batch.LogIndex = "safe", &ts, &logIndex
	batch.BlockNumber, batch.BlockHash, batch.Transaction = 20, external(a[:]), external(a[:])
	must(t, s.record(job, batch, ts))
	rec := httptest.NewRecorder()
	handler(s).ServeHTTP(rec, httptest.NewRequest("GET", "/"+external(a[:])+"/proof?batch=1", nil))
	if rec.Code != http.StatusOK || bytes.Contains(rec.Body.Bytes(), []byte(external(b[:]))) {
		t.Fatal("incorrect or privacy-violating response", rec.Code)
	}
	proof, err := decodeProof(rec.Body.Bytes())
	must(t, err)
	if proof.DocumentHash != external(a[:]) || len(proof.MerkleProof) != 1 || proof.Salt != "" {
		t.Fatal(proof)
	}
}
