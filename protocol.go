package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"sort"
	"strings"
)

const saltDomain = "BlockTSA:salted:v1\x00"
const maxManifest = 129 * 10000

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
func canonical(hashes [][]byte) []byte {
	lines := make([]string, len(hashes))
	for i, h := range hashes {
		lines[i] = hex.EncodeToString(h)
	}
	sort.Strings(lines)
	var out bytes.Buffer
	for i, s := range lines {
		if i == 0 || s != lines[i-1] {
			out.WriteString(s)
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
func checkManifest(data, needle []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > maxManifest || data[len(data)-1] != '\n' {
		return nil, errors.New("invalid manifest length or trailing LF")
	}
	found := false
	previous := ""
	wanted := hex.EncodeToString(needle)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	// ScanLines discards CR; reject CR explicitly to enforce exact bytes.
	if bytes.ContainsRune(data, '\r') {
		return nil, errors.New("manifest contains CR")
	}
	for scanner.Scan() {
		s := scanner.Text()
		_, err := parseHash("0x" + s)
		if err != nil || s <= previous || s != strings.ToLower(s) {
			return nil, errors.New("noncanonical manifest")
		}
		previous = s
		found = found || s == wanted
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !found {
		return nil, errors.New("document hash absent")
	}
	d := sha512.Sum512(data)
	return d[:], nil
}
