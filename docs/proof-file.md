# Proof file format

A BlockTSA `.proof` file carries the manifest and the information needed to check one document against its blockchain commitment. Download it from Timestamp once the transaction’s block is safe. Open it on Verify with the original file, the exact text, or the document hash. In Hash mode, an empty document-hash field is filled from the proof. A hash you entered takes precedence and must match.

## Text envelope

Use these two marker lines exactly. The middle line below stands for the encoded payload.

```text
--- BEGIN BLOCKTSA PROOF ---
<base64 of the gzip-compressed UTF-8 JSON>
--- END BLOCKTSA PROOF ---
```

Serialize the payload as UTF-8 JSON, gzip the bytes, and encode the result using standard base64 with padding. Wrap the base64 at **80 ASCII characters per line**. The final base64 line may be shorter. The writer emits LF after every line, including the end marker. Readers also accept CRLF envelope lines and an omitted final newline. The manifest inside the JSON always uses canonical LF. JSON field order and gzip compression level do not affect verification.

## Version 1 payload

| Field | Type and meaning |
| --- | --- |
| `version` | Integer `1`. |
| `manifest` | String containing the exact ASCII manifest, including its final LF. Each sorted line is one lowercase document digest without a prefix. JSON escapes each newline as `\n`. |
| `sha512sum` | 128 lowercase hex digits without a prefix. SHA-512 of the decoded manifest bytes, including every LF. |
| `documentHash` | The submitted document digest, with a `0x` prefix and 64 or 128 lowercase hex digits. It must occur as an exact manifest line after removing the prefix. |
| `hashAlgorithm` | `sha256` or `sha512`. Applies to the original document. The manifest checksum always uses SHA-512. |
| `chain`, `chainId` | Network name and positive numeric EVM chain ID. For Base Mainnet these are `"base"` and `8453`. Use the numeric ID to check the RPC connection. |
| `contract` | Commitment contract address, `0x` followed by 40 hex digits. |
| `transaction` | Transaction hash, `0x` followed by 64 hex digits. |
| `blockNumber`, `blockHash` | Integer inclusion height and 32-byte, `0x`-prefixed canonical block hash. |
| `logIndex`, `timestamp` | Integer receipt log index and the inclusion block’s UTC timestamp in RFC 3339 format. |
| `hashing`, `salt` | Present together for salted documents. `hashing` is `"blocktsa-salted-v1"`. `salt` contains the 32 private salt bytes as 64 lowercase hex digits. Omit both fields for an unsalted document. |

When creating a salted digest, hash the ASCII bytes of `BlockTSA:salted:v1`, one zero byte, the 32 raw salt bytes, and the original document bytes, in that order. Text uses UTF-8 verbatim. Hash mode accepts the already-computed digest. Anyone with a copy of a salted proof also has its salt.

## Inspect a proof locally

This Python example reads a file named `saved.proof` and checks the manifest checksum without contacting BlockTSA. The reference clients limit the armored file to 2,000,000 bytes, the decompressed JSON to 1,400,000 bytes, and the manifest to 1,290,000 bytes.

```python
import base64, gzip, hashlib, io, json
from pathlib import Path

with Path("saved.proof").open("rb") as source:
    armored = source.read(2_000_001)
if len(armored) > 2_000_000:
    raise ValueError("Proof file too large")
first, *body, last = armored.decode("ascii").splitlines()
if (first, last) != ("--- BEGIN BLOCKTSA PROOF ---", "--- END BLOCKTSA PROOF ---"):
    raise ValueError("Invalid proof markers")
if not body or any(len(line) != 80 for line in body[:-1]) or not 1 <= len(body[-1]) <= 80:
    raise ValueError("Invalid base64 line width")
compressed = base64.b64decode("".join(body), validate=True)
with gzip.GzipFile(fileobj=io.BytesIO(compressed)) as stream:
    payload = stream.read(1_400_001)
if len(payload) > 1_400_000:
    raise ValueError("Proof payload too large")
proof = json.loads(payload)
checksum = hashlib.sha512(proof["manifest"].encode("ascii")).hexdigest()
if checksum != proof["sha512sum"]:
    raise ValueError("Manifest checksum mismatch")
print(proof["chain"], proof["transaction"], checksum)
```

## Verify against the blockchain

The browser and CLI check the document digest and exact manifest membership, then query the selected RPC. They check the chain ID, contract bytecode, successful receipt, commitment event, transaction inclusion, canonical block and timestamp. The two indexed digest topics must concatenate to the full 512-bit manifest checksum. Use an independently trusted RPC and check the expected contract for your service.

A proof can be downloaded when the safe head reaches its inclusion block. Verification reports **Safe** or **Finalized** from the current chain. A saved proof can therefore verify as finalized later. If the block is reorganized or the receipt no longer matches, the proof fails verification.

```sh
blocktsa verify original.pdf --proof saved.proof \
  --rpc https://mainnet.base.org --chain-id 8453 \
  --contract 0xFDa80EDC71d61eC91D105e7DA11c72c6af8B90c2
```
