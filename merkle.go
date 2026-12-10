package main

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"math/bits"
	"slices"
)

const commitmentAlgorithm = "blocktsa-merkle-sha512-v1"
const maxLeaves = 1 << 20

type merkleHash = [sha512.Size]byte

type Sibling struct {
	Side string `json:"side"`
	Hash string `json:"hash"`
}

func hashAlgorithm(size int) string {
	switch size {
	case 32:
		return "sha256"
	case 64:
		return "sha512"
	default:
		return ""
	}
}

func leafHash(h []byte) merkleHash {
	var buf [2 + sha512.Size]byte
	buf[1] = byte(len(h) / 32)
	copy(buf[2:], h)
	return sha512.Sum512(buf[:2+len(h)])
}

func nodeHash(left, right merkleHash) merkleHash {
	var buf [1 + sha512.Size*2]byte
	buf[0] = 1
	copy(buf[1:], left[:])
	copy(buf[1+sha512.Size:], right[:])
	return sha512.Sum512(buf[:])
}

func splitTree(n int) int { return 1 << (bits.Len(uint(n-1)) - 1) }

// A subtree occupies 2*n-1 adjacent nodes in preorder. Its children start at
// offset+1 and offset+2*k, so no tree pointers or repeated paths are needed.
func buildTree(hashes [][]byte) ([][]byte, []merkleHash, error) {
	if len(hashes) == 0 || len(hashes) > maxLeaves {
		return nil, nil, errors.New("invalid number of leaves")
	}
	ordered := slices.Clone(hashes)
	for _, h := range ordered {
		if hashAlgorithm(len(h)) == "" {
			return nil, nil, errors.New("invalid document hash length")
		}
	}
	// The hexadecimal alphabet preserves byte order, including prefix order.
	slices.SortFunc(ordered, bytes.Compare)
	ordered = slices.CompactFunc(ordered, bytes.Equal)
	nodes := make([]merkleHash, 2*len(ordered)-1)
	var build func(int, [][]byte) merkleHash
	build = func(offset int, leaves [][]byte) merkleHash {
		var hash merkleHash
		if len(leaves) == 1 {
			hash = leafHash(leaves[0])
		} else {
			k := splitTree(len(leaves))
			hash = nodeHash(build(offset+1, leaves[:k]), build(offset+2*k, leaves[k:]))
		}
		nodes[offset] = hash
		return hash
	}
	build(0, ordered)
	return ordered, nodes, nil
}

type proofStep struct {
	offset int
	side   string
}

// Steps are initially collected from the root to the leaf.
func proofSteps(index, count int) ([]proofStep, error) {
	if count < 1 || count > maxLeaves || index < 0 || index >= count {
		return nil, errors.New("invalid leaf index or count")
	}
	steps := make([]proofStep, 0, bits.Len(uint(count-1)))
	offset := 0
	for count > 1 {
		k := splitTree(count)
		if index < k {
			steps = append(steps, proofStep{offset + 2*k, "right"})
			offset++
			count = k
		} else {
			steps = append(steps, proofStep{offset + 1, "left"})
			offset += 2 * k
			index -= k
			count -= k
		}
	}
	slices.Reverse(steps)
	return steps, nil
}

func makePath(index, count int, get func(int) []byte) ([]Sibling, error) {
	steps, err := proofSteps(index, count)
	if err != nil {
		return nil, err
	}
	path := make([]Sibling, 0, len(steps))
	for _, step := range steps {
		hash := get(step.offset)
		if len(hash) != sha512.Size {
			return nil, errors.New("missing Merkle node")
		}
		path = append(path, Sibling{Side: step.side, Hash: external(hash)})
	}
	return path, nil
}

func proofRoot(h []byte, index, count int, path []Sibling) (merkleHash, error) {
	if hashAlgorithm(len(h)) == "" {
		return merkleHash{}, errors.New("invalid document hash length")
	}
	steps, err := proofSteps(index, count)
	if err != nil {
		return merkleHash{}, err
	}
	if path == nil || len(path) != len(steps) {
		return merkleHash{}, errors.New("invalid Merkle path length")
	}
	root := leafHash(h)
	for i, sibling := range path {
		raw, err := parseHash(sibling.Hash)
		if err != nil || len(raw) != sha512.Size || sibling.Hash != external(raw) || sibling.Side != steps[i].side {
			return merkleHash{}, errors.New("invalid Merkle path step")
		}
		if sibling.Side == "left" {
			root = nodeHash(merkleHash(raw), root)
		} else {
			root = nodeHash(root, merkleHash(raw))
		}
	}
	return root, nil
}

// Sum of leaf depths for the canonical tree, independent of submitted hashes.
func inclusionNodes(count int) int {
	total := 0
	for count > 1 {
		k := splitTree(count)
		total += count + k*(bits.Len(uint(k))-1)
		count -= k
	}
	return total
}
