# BlockTSA proof file

A portable `.txt` file carries one document digest, its Merkle inclusion path, and the chain evidence needed to verify it. Use the original bytes, exact text, or known document hash with the proof. The service never receives your salt.

## Encoding

```text
--- BEGIN BLOCKTSA PROOF ---
BASE64_ENCODED_GZIP_JSON
--- END BLOCKTSA PROOF ---
```

Encode one gzip member containing one UTF-8 JSON object as standard padded base64, wrapping at 80 characters. The final base64 line may be shorter. Use LF or CRLF and an optional final newline. The armored limit is 24 KiB and the decompressed limit is 16 KiB. Reject duplicate or unknown fields and null values. Integer fields use decimal JSON integer syntax and are within JavaScript's safe integer range.

| Field | Value |
| --- | --- |
| `version` | Integer 1 |
| `commitmentAlgorithm` | `blocktsa-merkle-sha512-v1` |
| `documentHash` | Lowercase `0x`-prefixed 32- or 64-byte hex digest |
| `hashAlgorithm` | `sha256` for 32 bytes or `sha512` for 64 |
| `merkleRoot` | Lowercase `0x`-prefixed 64-byte hex |
| `leafIndex`, `leafCount` | Zero-based index and positive count up to 1,048,576 |
| `merkleProof` | Leaf-to-root array of objects with `side` (`left` or `right`) and `hash` (lowercase `0x`-prefixed 64-byte hex). Empty for one leaf. |
| `transaction`, `blockHash` | Lowercase `0x`-prefixed 32-byte hex |
| `contract` | `0x`-prefixed 20-byte address, optionally checksummed |
| `chain`, `chainId` | Nonempty network name and positive chain ID |
| `blockNumber`, `logIndex` | Nonnegative receipt block height and block-wide event log index |
| `timestamp` | UTC RFC 3339 block timestamp at whole-second precision |
| `hashing`, `salt` | Optional pair, `blocktsa-salted-v1` and 64 lowercase hex digits without a prefix |

The [protocol](../protocol) specifies the Merkle and chain checks. Verification can use the browser or CLI with your own RPC. A successful local inclusion check establishes agreement with the declared root. Blockchain verification independently checks that the exact event committed that root, the transaction is in the canonical block, and the block has the reported time and confirmation state.

```sh
blocktsa verify original.pdf --proof saved.txt --rpc "$RPC" --chain-id 8453 --contract "$EXPECTED_CONTRACT"
```

## Interoperability examples

The repository includes independent inclusion checks in [Go](https://github.com/grexie/blocktsa/blob/main/examples/merkle.go), [Python](https://github.com/grexie/blocktsa/blob/main/examples/merkle.py), and [JavaScript](https://github.com/grexie/blocktsa/blob/main/examples/merkle.mjs). Each runs against the same [worked vectors](./merkle-vectors.json).

```sh
go run ./examples docs/merkle-vectors.json
python3 examples/merkle.py docs/merkle-vectors.json
node examples/merkle.mjs docs/merkle-vectors.json
```

These examples establish local inclusion against a supplied root. Use the independent receipt, contract, and block checks specified in the protocol, or run the CLI command above, to establish blockchain evidence.
