package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

const proofBegin = "--- BEGIN BLOCKTSA PROOF ---"
const proofEnd = "--- END BLOCKTSA PROOF ---"
const maxProofFile = 2000000
const maxProofPayload = 1400000

// readProof accepts the portable armored file and the original JSON sidecar.
func readProof(path string) (Proof, []byte, error) {
	var meta Proof
	data, err := readLimited(path, maxProofFile)
	if err != nil {
		return meta, nil, err
	}
	if !bytes.HasPrefix(data, []byte(proofBegin)) {
		if len(data) > 65536 {
			return meta, nil, errors.New("proof metadata exceeds limit")
		}
		err = json.Unmarshal(data, &meta)
		return meta, nil, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) < 3 || lines[0] != proofBegin || lines[len(lines)-1] != proofEnd {
		return meta, nil, errors.New("invalid proof framing")
	}
	body := lines[1 : len(lines)-1]
	for i, line := range body {
		if len(line) == 0 || len(line) > 80 || (i < len(body)-1 && len(line) != 80) || strings.ContainsAny(line, "\r\n") {
			return meta, nil, errors.New("invalid proof line width")
		}
	}
	compressed, err := base64.StdEncoding.Strict().DecodeString(strings.Join(body, ""))
	if err != nil {
		return meta, nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return meta, nil, err
	}
	defer reader.Close()
	payload, err := io.ReadAll(io.LimitReader(reader, maxProofPayload+1))
	if err != nil {
		return meta, nil, err
	}
	if len(payload) > maxProofPayload {
		return meta, nil, errors.New("proof payload exceeds limit")
	}
	var p struct {
		Proof
		Version      int
		Chain        string
		ManifestText string `json:"manifest"`
		SHA512Sum    string `json:"sha512sum"`
	}
	if err = json.Unmarshal(payload, &p); err != nil {
		return meta, nil, err
	}
	meta = p.Proof
	meta.Network = p.Chain
	meta.Digest = "0x" + p.SHA512Sum
	doc, err := parseHash(meta.DocumentHash)
	if err != nil {
		return meta, nil, err
	}
	expectedAlgorithm := "sha512"
	if len(doc) == 32 {
		expectedAlgorithm = "sha256"
	}
	tx, err := parseHash(meta.Transaction)
	if err != nil || len(tx) != 32 || p.Version != 1 || strings.TrimSpace(p.Chain) == "" || meta.ChainID < 1 || !common.IsHexAddress(meta.Contract) || meta.HashAlgorithm != expectedAlgorithm || meta.DocumentHash != external(doc) || meta.LogIndex == nil || meta.Timestamp == nil {
		return meta, nil, errors.New("invalid proof metadata")
	}
	if meta.Salt != "" || meta.Hashing != "" {
		salt, err := parseHash("0x" + meta.Salt)
		if err != nil || len(salt) != 32 || meta.Hashing != "blocktsa-salted-v1" {
			return meta, nil, errors.New("invalid private salt")
		}
	}
	manifest := []byte(p.ManifestText)
	digest, err := checkManifest(manifest, doc)
	if err != nil {
		return meta, nil, err
	}
	if external(digest) != meta.Digest {
		return meta, nil, errors.New("manifest SHA-512 checksum mismatch")
	}
	return meta, manifest, nil
}
