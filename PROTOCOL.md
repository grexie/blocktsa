# BlockTSA protocol version 1

BlockTSA commits SHA-512 Merkle roots to an Ethereum-compatible chain. The commitment algorithm identifier is `blocktsa-merkle-sha512-v1`. Production uses Base Mainnet, chain ID 8453. The [contract reference](./docs/contract) describes the deployed emitter and encoding.

## Document hashes and ordering

Hash the original bytes with SHA-256 or SHA-512. Text input is encoded as UTF-8 exactly as entered. Private hashing uses the same algorithm over the ASCII bytes `BlockTSA:salted:v1`, one zero byte, a 32-byte random salt, and the original bytes, in that order. Keep the salt locally. Send only the resulting digest as an empty-body submission. Encode hashes in lowercase hexadecimal prefixed with `0x`.

A batch contains all admitted hashes in one UTC minute. The start is inclusive and the end exclusive. Empty minutes generate no commitment. Decode each digest to bytes, deduplicate identical digests, and sort by canonical lowercase hexadecimal text. Sorting unsigned raw bytes lexicographically gives the same order, with prefixes first. Use exactly 32 bytes for algorithm ID 1 and 64 bytes for ID 2. A valid tree has 1 through 1,048,576 leaves. The public service applies lower operational admission limits.

## Tree and inclusion path

The largest-power-of-two split follows [RFC 9162 §2.1](https://www.rfc-editor.org/rfc/rfc9162.html#name-merkle-tree), with BlockTSA's SHA-512 and algorithm-tagged leaves. All arguments to SHA-512 are raw bytes, and every node result is 64 bytes.

```text
leaf(h) = SHA512(00 || (01 if len(h) = 32 else 02) || h)
node(left, right) = SHA512(01 || left || right)

root(hashes):
    if length(hashes) = 1: return leaf(hashes[0])
    k = largest power of two strictly less than length(hashes)
    return node(root(hashes[0:k]), root(hashes[k:]))

path(hashes, i):
    if length(hashes) = 1: return []
    k = largest power of two strictly less than length(hashes)
    if i < k: return path(hashes[0:k], i) + [(right, root(hashes[k:]))]
    return path(hashes[k:], i-k) + [(left, root(hashes[0:k]))]
```

Indices start at zero. For a single leaf A, the root is A and its path is empty. For three ordered leaf hashes A, B and C, the root is `node(node(A,B),C)`. The path for index 1 is `[(left,A),(right,C)]`. The path for index 2 is `[(left,node(A,B))]`. For five leaves, the root splits into four leaves on the left and one on the right. There is no padding or duplication. [Worked vectors](./docs/merkle-vectors.json) include exact bytes, mixed digest algorithms, every node and each leaf's path.

To verify, first validate the digest and algorithm ID. Derive the expected path directions by descending from the root using the declared leaf index and count. Reverse those directions to get leaf-to-root order. Require the exact path length and direction at every step. Initialize the accumulator to the domain-separated leaf hash, then combine with each sibling in the indicated order. Accept local inclusion only if the computed root equals the declared root. An inclusion path authenticates a member against the committed root. Since the chain stores only the root, a path does not independently authenticate the total count in cases where different counts imply identical directions.

Tree construction after sorting uses O(n) hashes and the service stores O(n) nodes. A proof uses O(log n) node lookups, hashes and space. The on-chain commitment is always 64 bytes, and contract execution does not grow with batch size. Transaction gas may vary slightly with the number of zero bytes in calldata and network fees.

## Chain evidence

Use an independent, synchronized RPC on the expected chain. Obtain the successful receipt for the exact transaction. Find the declared log index in that receipt and check the emitting contract, event signature `Timestamp(bytes32,bytes32)`, empty data, and its two indexed words. Topic 1 is the first 32 bytes of the Merkle root. Topic 2 is the last 32. The two words must match the reconstructed root byte for byte.

Read the canonical block at the receipt height. Verify its hash, timestamp, and the transaction's membership at the receipt's index. Compare those values with the proof. Report included, safe or finalized using the node's tagged heads and check canonicality again. A verified timestamp establishes existence of the bytes by the block timestamp. The service clock and claimed metadata do not establish the evidence time.

Keep your portable proof, original input and any salt. The proof includes sibling subtree commitments. A sibling that commits directly to a predictable unsalted digest can be tested by guessing. Use private salted hashing for sensitive or predictable inputs.
