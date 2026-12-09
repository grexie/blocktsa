# BlockTSA manifest protocol v1

The document identifier is SHA-512 (recommended) or SHA-256 of the original bytes. Text clients encode UTF-8 verbatim, without a BOM or Unicode or newline normalization. The wire representation is 0x followed by 128 or 64 lowercase hex characters. Parse uppercase hex case-insensitively.

For private hashing generate 32 independent random bytes locally. Hash the concatenation of the ASCII bytes of `BlockTSA:salted:v1`, one 00 byte, exactly 32 raw salt bytes, and the original bytes. Record the algorithm and salt privately. A missing salt prevents reproduction. Send only the resulting digest.

Encode each digest as lowercase ASCII hex without a prefix. Sort bytewise, deduplicate, and append LF (0a) to every line including the last. A nonempty manifest contains no other bytes. Hash the entire file with SHA-512. Split the raw result into its first and last 32 bytes, in that order. Call stamp(bytes32,bytes32) on the configured EVM contract. The event signature is Timestamp(bytes32,bytes32), with both halves indexed. Topic zero is Keccak-256 of that signature, topics one and two carry all 512 commitment bits.

Verify document membership by exact line. Verify the SHA-512 of the saved manifest against both topics of the same event at the expected contract on the expected chain. Check receipt success, the canonical block and transaction, then the chain's finalized head. The evidence time is the block header timestamp. A finalized commitment supports existence by the inclusion time under the chain's consensus and cryptographic assumptions. Anyone may publish a commitment. Authorship, accuracy and truth require independent evidence.

A portable v1 ZIP stores manifest.txt, proof.json and README.txt without compression. JSON includes digest, documentHash, hashAlgorithm, chainId, contract, transaction, blockNumber, blockHash, logIndex and timestamp (UTC RFC3339). Salted proofs also include hashing = "blocktsa-salted-v1" and salt as 64 hex digits. Additional presentation fields may be ignored. Verify recorded fields against chain data. Archive the manifest and, if used, the salt. Size bounds in BlockTSA clients are implementation limits.

```sh
sha512sum manifest.txt
HASH=$(sha512sum document.pdf | cut -d' ' -f1)
LC_ALL=C grep -Fx -- "$HASH" manifest.txt
```
