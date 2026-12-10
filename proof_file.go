package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"
)

const proofBegin = "--- BEGIN BLOCKTSA PROOF ---"
const proofEnd = "--- END BLOCKTSA PROOF ---"
const maxProofFile = 24 * 1024
const maxProofPayload = 16 * 1024
const maxSafeInteger = 1<<53 - 1

type Proof struct {
	Version             int        `json:"version"`
	CommitmentAlgorithm string     `json:"commitmentAlgorithm"`
	DocumentHash        string     `json:"documentHash"`
	HashAlgorithm       string     `json:"hashAlgorithm"`
	MerkleRoot          string     `json:"merkleRoot"`
	LeafIndex           *int       `json:"leafIndex"`
	LeafCount           int        `json:"leafCount"`
	MerkleProof         []Sibling  `json:"merkleProof"`
	Transaction         string     `json:"transaction"`
	Contract            string     `json:"contract"`
	Chain               string     `json:"chain"`
	ChainID             int64      `json:"chainId"`
	BlockNumber         *uint64    `json:"blockNumber"`
	BlockHash           string     `json:"blockHash"`
	LogIndex            *uint      `json:"logIndex"`
	Timestamp           *time.Time `json:"timestamp"`
	Hashing             string     `json:"hashing,omitempty"`
	Salt                string     `json:"salt,omitempty"`
}

func (p Proof) validate() error {
	doc, err := parseHash(p.DocumentHash)
	if err != nil || p.DocumentHash != external(doc) || p.HashAlgorithm != hashAlgorithm(len(doc)) ||
		p.Version != 1 || p.CommitmentAlgorithm != commitmentAlgorithm || p.LeafIndex == nil ||
		strings.TrimSpace(p.Chain) == "" || p.ChainID < 1 || p.ChainID > maxSafeInteger ||
		!strings.HasPrefix(p.Contract, "0x") || !common.IsHexAddress(p.Contract) || !fixedHash(p.Transaction) ||
		!fixedHash(p.BlockHash) || p.BlockNumber == nil || *p.BlockNumber > maxSafeInteger ||
		p.LogIndex == nil || *p.LogIndex > maxSafeInteger || p.Timestamp == nil || p.Timestamp.Nanosecond() != 0 {
		return errors.New("invalid proof metadata")
	}
	if (p.Salt != "" || p.Hashing != "") &&
		(p.Hashing != "blocktsa-salted-v1" || !fixedHash("0x"+p.Salt)) {
		return errors.New("invalid private salt")
	}
	root, err := proofRoot(doc, *p.LeafIndex, p.LeafCount, p.MerkleProof)
	if err != nil {
		return err
	}
	if external(root[:]) != p.MerkleRoot {
		return errors.New("Merkle root mismatch")
	}
	return nil
}

func fixedHash(s string) bool {
	raw, err := parseHash(s)
	return err == nil && len(raw) == 32 && external(raw) == s
}

func proofObject(data []byte) (map[string]json.RawMessage, error) {
	fields := make(map[string]json.RawMessage)
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected a proof JSON object")
	}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || fields[key] != nil {
			return nil, errors.New("duplicate or invalid proof field")
		}
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return nil, err
		}
		if bytes.Equal(value, []byte("null")) {
			return nil, errors.New("null proof field")
		}
		fields[key] = value
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after proof JSON")
	}
	return fields, nil
}

func decodeProof(data []byte) (Proof, error) {
	var p Proof
	if len(data) > maxProofPayload || !utf8.Valid(data) {
		return p, errors.New("invalid proof payload")
	}
	fields, err := proofObject(data)
	if err != nil {
		return p, err
	}
	for key := range fields {
		switch key {
		case "version", "commitmentAlgorithm", "documentHash", "hashAlgorithm", "merkleRoot",
			"leafIndex", "leafCount", "merkleProof", "transaction", "contract", "chain", "chainId",
			"blockNumber", "blockHash", "logIndex", "timestamp", "hashing", "salt":
		default:
			return p, errors.New("unknown proof field")
		}
	}
	if fields["salt"] != nil || fields["hashing"] != nil {
		if fields["salt"] == nil || fields["hashing"] == nil || bytes.Equal(fields["salt"], []byte(`""`)) || bytes.Equal(fields["hashing"], []byte(`""`)) {
			return p, errors.New("invalid private salt metadata")
		}
	}
	var steps []json.RawMessage
	if err := json.Unmarshal(fields["merkleProof"], &steps); err != nil || len(steps) > 20 {
		return p, errors.New("invalid Merkle proof array")
	}
	for _, step := range steps {
		f, err := proofObject(step)
		if err != nil || len(f) != 2 || f["side"] == nil || f["hash"] == nil {
			return p, errors.New("invalid Merkle proof step")
		}
	}
	if err = json.Unmarshal(data, &p); err != nil {
		return p, err
	}
	if p.Timestamp == nil || string(fields["timestamp"]) != `"`+p.Timestamp.UTC().Format(time.RFC3339)+`"` {
		return p, errors.New("expected a UTC whole-second block timestamp")
	}
	return p, p.validate()
}

func readProof(path string) (Proof, error) {
	var p Proof
	data, err := readLimited(path, maxProofFile)
	if err != nil {
		return p, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(lines) < 3 || lines[0] != proofBegin || lines[len(lines)-1] != proofEnd {
		return p, errors.New("invalid proof framing")
	}
	body := lines[1 : len(lines)-1]
	for i, line := range body {
		if len(line) == 0 || len(line) > 80 || (i < len(body)-1 && (len(line) != 80 || strings.Contains(line, "="))) ||
			strings.ContainsRune(line, '\r') {
			return p, errors.New("invalid proof line")
		}
	}
	compressed, err := base64.StdEncoding.Strict().DecodeString(strings.Join(body, ""))
	if err != nil {
		return p, err
	}
	source := bytes.NewReader(compressed)
	reader, err := gzip.NewReader(source)
	if err != nil {
		return p, err
	}
	defer reader.Close()
	reader.Multistream(false)
	payload, err := io.ReadAll(io.LimitReader(reader, maxProofPayload+1))
	if err != nil {
		return p, err
	}
	if source.Len() != 0 {
		return p, errors.New("unexpected data after compressed proof")
	}
	return decodeProof(payload)
}

func writeProof(w io.Writer, p Proof) error {
	if err := p.validate(); err != nil {
		return err
	}
	var compressed bytes.Buffer
	z := gzip.NewWriter(&compressed)
	err := json.NewEncoder(z).Encode(p)
	if err = errors.Join(err, z.Close()); err != nil {
		return err
	}
	if _, err = io.WriteString(w, proofBegin+"\n"); err != nil {
		return err
	}
	body := base64.StdEncoding.EncodeToString(compressed.Bytes())
	for len(body) > 0 {
		n := min(80, len(body))
		if _, err = io.WriteString(w, body[:n]+"\n"); err != nil {
			return err
		}
		body = body[n:]
	}
	_, err = io.WriteString(w, proofEnd+"\n")
	return err
}
