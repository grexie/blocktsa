---
name: blocktsa
description: Timestamp a locally computed SHA-256 or SHA-512 digest with BlockTSA, retrieve its inclusion path, and independently verify a portable proof against an EVM node.
---

# Timestamp and verify with BlockTSA

Use the instance selected by the user. The public instance URL is `https://blocktsa.com`. Read the instance's `/openapi.json` for response fields and `/protocol` for canonical bytes and private hashing.

## Create a proof

1. Hash the exact original bytes locally. Prefer SHA-512. For a predictable private document, generate and preserve a random 32-byte salt locally using the salted procedure in the protocol. Send only the prefixed hexadecimal digest in an empty-body POST.
2. Submit once. The service recognizes a pending hash and returns the previous match for 48 hours after batching. Each IP can submit one new hash per UTC minute by default. All API calls share a separate ceiling of 15 per IP per UTC minute. Honor `Retry-After`.
3. Check `GET /0xHASH/status` after the next UTC boundary. During confirmation, poll at most once every 15 seconds and stop after the user's monitoring period. Report the last observed state if finality is pending. An empty minute produces no Merkle batch or transaction.
4. When safe or finalized, use `blocktsa download 0xHASH > saved.txt` to save the armored inclusion proof. Append `--salt HEX` locally when using private salted hashing. Retention defaults to 30 days after observed finality. Preserve any salt privately.

```sh
HASH="0x$(sha512sum -- "$DOCUMENT" | cut -d' ' -f1)"
curl --fail-with-body --request POST "$INSTANCE/submit/$HASH"
curl --fail-with-body "$INSTANCE/$HASH/status"
```

## Verify existing evidence

Use the original bytes or supplied hash, saved proof and expected chain and contract. Read the armored proof locally. The /docs/proof-file guide specifies the gzip payload, Merkle path, chain fields and private salt. The signing wallet is unnecessary for verification.

```sh
blocktsa verify "$DOCUMENT" --proof saved.txt \
  --rpc "$RPC" --chain-id "$CHAIN_ID" --contract "$CONTRACT"
```

For manual verification reconstruct the SHA-512 Merkle root with the documented path and compare both 32-byte halves to the indexed topics of the same Timestamp event. Check the emitter, successful receipt, canonical block, transaction membership and finalized head through the selected node. Report the chain ID, contract, transaction, block timestamp and observed finality. A finalized proof supports existence by blockchain inclusion time. Authorship and truth require independent evidence.
