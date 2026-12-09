package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProofEnvelope(t *testing.T) {
	doc := strings.Repeat("12", 32)
	manifest := doc + "\n"
	d := sha512.Sum512([]byte(manifest))
	fields := map[string]any{"version": 1, "manifest": manifest, "sha512sum": hex.EncodeToString(d[:]), "documentHash": "0x" + doc, "hashAlgorithm": "sha256", "chain": "base", "chainId": 8453,
		"contract": "0x" + strings.Repeat("ab", 20), "transaction": "0x" + doc, "blockHash": "0x" + strings.Repeat("34", 32), "blockNumber": 10, "logIndex": 0, "timestamp": "2026-01-01T10:00:00Z", "salt": doc, "hashing": "blocktsa-salted-v1"}
	armor := func(payload []byte) string {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		_, err := z.Write(payload)
		must(t, err)
		must(t, z.Close())
		encoded := base64.StdEncoding.EncodeToString(b.Bytes())
		lines := []string{proofBegin}
		for len(encoded) > 80 {
			lines = append(lines, encoded[:80])
			encoded = encoded[80:]
		}
		return strings.Join(append(lines, encoded, proofEnd, ""), "\n")
	}
	data, err := json.Marshal(fields)
	must(t, err)
	valid := armor(data)
	path := filepath.Join(t.TempDir(), "example.proof")
	for _, form := range []string{valid, strings.TrimSuffix(valid, "\n"), strings.ReplaceAll(valid, "\n", "\r\n")} {
		must(t, os.WriteFile(path, []byte(form), 0600))
		p, m, err := readProof(path)
		must(t, err)
		if string(m) != manifest || p.Network != "base" || p.ChainID != 8453 || p.Salt != doc || p.LogIndex == nil || *p.LogIndex != 0 {
			t.Fatal("lost proof metadata")
		}
	}
	fields["sha512sum"] = strings.Repeat("0", 128)
	wrong, err := json.Marshal(fields)
	must(t, err)
	for _, form := range []string{strings.Replace(valid, "\n", "\nZ\n", 1), strings.Replace(valid, proofEnd, "", 1), armor(wrong), armor(bytes.Repeat([]byte(" "), maxProofPayload+1))} {
		must(t, os.WriteFile(path, []byte(form), 0600))
		if _, _, err := readProof(path); err == nil {
			t.Fatal("accepted malformed proof")
		}
	}
}
