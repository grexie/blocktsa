package main

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"strings"
)

const saltDomain = "BlockTSA:salted:v1\x00"

func parseHash(s string) ([]byte, error) {
	if len(s) != 66 && len(s) != 130 || !strings.EqualFold(s[:2], "0x") {
		return nil, errors.New("expected a 0x-prefixed SHA-256 or SHA-512 digest")
	}
	h, err := hex.DecodeString(s[2:])
	if err != nil {
		return nil, errors.New("invalid hexadecimal digest")
	}
	return h, nil
}
func external(b []byte) string { return "0x" + hex.EncodeToString(b) }
func document(r io.Reader, algorithm string, salt []byte) ([]byte, error) {
	var h hash.Hash
	switch algorithm {
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	default:
		return nil, errors.New("unknown hash algorithm")
	}
	if salt != nil {
		if len(salt) != 32 {
			return nil, errors.New("salt must contain 32 bytes")
		}
		io.WriteString(h, saltDomain)
		h.Write(salt)
	}
	_, err := io.Copy(h, r)
	return h.Sum(nil), err
}
