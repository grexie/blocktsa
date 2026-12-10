package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sampleProof(t testing.TB, h []byte, leaves [][]byte) Proof {
	t.Helper()
	ordered, nodes, err := buildTree(leaves)
	must(t, err)
	for i, leaf := range ordered {
		if bytes.Equal(h, leaf) {
			path, err := makePath(i, len(ordered), func(n int) []byte { return nodes[n][:] })
			must(t, err)
			now := time.Unix(1, 0).UTC()
			logIndex := uint(0)
			block := uint64(1)
			return Proof{1, commitmentAlgorithm, external(h), hashAlgorithm(len(h)), external(nodes[0][:]), &i, len(ordered), path, "0x" + strings.Repeat("12", 32), "0x" + strings.Repeat("ab", 20), "base", 8453, &block, "0x" + strings.Repeat("34", 32), &logIndex, &now, "", ""}
		}
	}
	t.Fatal("document missing from fixture")
	return Proof{}
}

func TestArmoredProof(t *testing.T) {
	h := bytes.Repeat([]byte{1}, 32)
	p := sampleProof(t, h, [][]byte{h})
	p.Hashing, p.Salt = "blocktsa-salted-v1", strings.Repeat("ab", 32)
	var out bytes.Buffer
	must(t, writeProof(&out, p))
	path := filepath.Join(t.TempDir(), "saved.txt")
	for _, text := range []string{out.String(), strings.ReplaceAll(out.String(), "\n", "\r\n"), strings.TrimSuffix(out.String(), "\n")} {
		must(t, os.WriteFile(path, []byte(text), 0600))
		got, err := readProof(path)
		must(t, err)
		if got.MerkleProof == nil || len(got.MerkleProof) != 0 || got.MerkleRoot != p.MerkleRoot || got.Salt != p.Salt {
			t.Fatal(got)
		}
	}
	raw, err := json.Marshal(p)
	must(t, err)
	for _, bad := range []string{
		`{"version":1,` + string(raw[1:]),
		`{"unknown":1,` + string(raw[1:]),
		strings.Replace(string(raw), `"leafIndex":0`, `"leafIndex":null`, 1),
		strings.Replace(string(raw), `"leafIndex":0`, `"leafIndex":"0"`, 1),
		strings.Replace(string(raw), `"merkleProof":[]`, `"merkleProof":null`, 1),
		strings.Replace(string(raw), `"leafCount":1`, `"leafCount":1048577`, 1),
		strings.Replace(string(raw), `"hashing":"blocktsa-salted-v1"`, `"hashing":""`, 1),
		strings.Repeat(" ", maxProofPayload+1) + string(raw),
	} {
		if _, err := decodeProof([]byte(bad)); err == nil {
			t.Fatal("accepted malformed proof data")
		}
	}
	for _, bad := range []string{string(raw), strings.Replace(out.String(), proofEnd, "", 1), strings.Replace(out.String(), "\n", "\nZ\n", 1)} {
		must(t, os.WriteFile(path, []byte(bad), 0600))
		if _, err := readProof(path); err == nil {
			t.Fatal("accepted malformed envelope")
		}
	}
}
