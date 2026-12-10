# BlockTSA HTTP API

All calls are registration-free. The shared request allowance is 15 calls per IP per UTC minute. The default admits one new digest (across both algorithms) per IP per UTC minute. A duplicate reuses the pending or recent batch record. Unfinalized records remain available until finality. The default retention after observed finality is 30 days.

| Endpoint | Result |
| --- | --- |
| `POST /submit/0xHASH` | Submit a 32- or 64-byte hexadecimal document hash with an empty body. |
| `GET /0xHASH/status` | Document status, future batch time when pending, link to its proof, and recent matching batch records. |
| `GET /0xHASH/proof` | Proof JSON for the newest safe or finalized batch containing that document. Add `?batch=ID` to select an exact batch. Returns 404 until a safe match exists. |
| `GET /batches?limit=25&before=ID` | Newest retained batches first. The cursor is exclusive. Maximum limit 100. |
| `GET /batches/events` | Live snapshot stream for the same cursor and limit. |
| `GET /stats`, `GET /stats/events` | Counters, fee totals and an optional live snapshot stream. Average proof path size counts raw sibling hash bytes. |
| `GET /healthz`, `GET /readyz` | Process and intake health. |

A proof response contains the same fields as the [portable proof](../docs/proof-file), without the optional client-side salt fields or the armor. Responses never enumerate other document hashes. Proof responses use `Cache-Control: no-store`. The API distinguishes included, safe and finalized. Browser navigation on `/explorer` and `/statistics` works without JavaScript. Live streams are limited to four per IP and 48 per instance. A 429 includes the number of seconds until the next UTC minute in `Retry-After`.

## Bash and curl

```sh
service=https://blocktsa.com
hash=0x$(openssl dgst -sha512 -r document.pdf | cut -d ' ' -f 1)
curl --fail -X POST "$service/submit/$hash"
curl --fail "$service/$hash/status"
# After the matching record is safe or finalized
curl --fail "$service/$hash/proof" -o proof-response.json
blocktsa download "$hash" --service "$service" > saved.txt
blocktsa verify document.pdf --proof saved.txt --rpc "$RPC" --contract "$EXPECTED_CONTRACT"
```

The [OpenAPI reference](../docs/openapi) describes response schemas. The [protocol](../protocol) specifies independent verification.
