// The merkle example verifies document inclusion using only the Go standard library.
package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/bits"
	"os"
)

type Step struct{ Side, Hash string }

type Inclusion struct {
	DocumentHex, DocumentHash, HashAlgorithm string
	Index, Count                             int
	Path                                     []Step
	Valid                                    bool
}

func decode(value string, size int) ([]byte, bool) {
	if len(value) != 2+2*size || value[:2] != "0x" {
		return nil, false
	}
	raw, err := hex.DecodeString(value[2:])
	return raw, err == nil && value[2:] == hex.EncodeToString(raw)
}

func verify(doc []byte, p Inclusion, root string) bool {
	var h []byte
	switch p.HashAlgorithm {
	case "sha256":
		digest := sha256.Sum256(doc)
		h = digest[:]
	case "sha512":
		digest := sha512.Sum512(doc)
		h = digest[:]
	default:
		return false
	}
	want, ok := decode(p.DocumentHash, len(h))
	if !ok || !bytes.Equal(h, want) || p.Index < 0 || p.Index >= p.Count || p.Count > 1<<20 {
		return false
	}
	var directions []string
	for i, n := p.Index, p.Count; n > 1; {
		k := 1 << (bits.Len(uint(n-1)) - 1)
		if i < k {
			directions = append(directions, "right")
			n = k
		} else {
			directions = append(directions, "left")
			i, n = i-k, n-k
		}
	}
	if len(p.Path) != len(directions) {
		return false
	}
	acc := sha512.Sum512(append([]byte{0, byte(len(h) / 32)}, h...))
	for i, step := range p.Path {
		sibling, ok := decode(step.Hash, 64)
		if !ok || step.Side != directions[len(directions)-1-i] {
			return false
		}
		buf := []byte{1}
		if step.Side == "left" {
			buf = append(buf, sibling...)
			buf = append(buf, acc[:]...)
		} else {
			buf = append(buf, acc[:]...)
			buf = append(buf, sibling...)
		}
		acc = sha512.Sum512(buf)
	}
	expected, ok := decode(root, 64)
	return ok && bytes.Equal(acc[:], expected)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: merkle docs/merkle-vectors.json")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var batches []struct {
		Root   string
		Leaves []Inclusion
	}
	if err := json.Unmarshal(data, &batches); err != nil {
		panic(err)
	}
	for _, batch := range batches {
		for _, leaf := range batch.Leaves {
			doc, err := hex.DecodeString(leaf.DocumentHex)
			if err != nil || verify(doc, leaf, batch.Root) != leaf.Valid {
				panic("vector mismatch")
			}
		}
	}
	fmt.Println("Go vectors verified")
}
