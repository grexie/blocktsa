# HTTP API and client examples

The default base URL is https://blocktsa.com. A self-hosted instance exposes the same paths. Every API endpoint shares a ceiling of **15 calls per IP per UTC minute**, including duplicates, reads, unsuccessful submissions and health probes. The separate default write quota is **one new SHA-256 or SHA-512 hash per IP per UTC minute**, combined across algorithms. These fixed windows start at second zero. Identical pending submissions and matches within **48 hours after batching** consume no new-hash quota. Requests from behind a shared NAT also share limits. Static website assets are outside the API quota.

| Method and path | Result |
| --- | --- |
| POST /submit/0xHASH | Empty body. 202 for a new or pending submission, 200 for a matching batch. |
| GET /0xHASH/status | Pending state and retained matches, latest first. 404 for an unknown identifier. |
| GET /0xHASH/manifest | Immutable bytes for a digest, or newest finalized match for a document. |
| GET /manifests?limit=25&before=ID | Newest retained records first. Use the last ID as the next exclusive cursor. Maximum limit 100. |
| GET /manifests/events?limit=25&before=ID | Live snapshots of the same manifest page and cursor, including changes to transaction IDs, status and expiry. |
| GET /stats | Counters, observed expenditure, database size and uptime. |
| GET /stats/events | Server-sent events. Each data field is a complete statistics snapshot in the same format as GET /stats. |
| GET /healthz | Liveness. |
| GET /readyz | Intake capacity, including queue and database admission limits. |
| GET /openapi.json | OpenAPI 3.1 schema. |
| GET /SKILL.md | Agent skill with YAML frontmatter, downloadable as Markdown. |

A 512-bit digest can identify both a document and a manifest. Digest matches take precedence. Pass `kind=document` or `kind=manifest` to select explicitly. Add `digest=0x…` on a document's manifest URL to select a historical match, including an unfinalized match. Repeated identical batches have identical bytes and independent status records. A document with no finalized match has no default downloadable manifest yet.

Status distinguishes pending, batched, broadcast, included, safe, finalized and retrying. `windowStart` and `windowEnd` are UTC collation boundaries. `createdAt` is the collation time. `timestamp` comes from the inclusion block. Only finalized records have `expiresAt`. Compare the ETag before downloading identical bytes. On 429 honor Retry-After (seconds). A 503 signals unavailable capacity or a storage issue. Clients should retain the digest locally when a POST has an ambiguous result and query status before retrying.

Spend covers the current UTC day, month and year. The service adds the verified deployment fee and mined anchor fees in exact wei, then rounds each total to the nearest gwei. `dailyEth`, `monthlyEth` and `annualEth` are decimal ETH strings with nine fractional digits. The corresponding `Wei` fields preserve the exact amounts. Each recent cost includes `costEth`, `costWei`, a transaction hash, its block time, its kind (deployment or anchor), and a finality flag.

The statistics and explorer web pages serve current HTML, including fee rows, manifest records, and pagination links. Loading either page and opening or reconnecting its live stream each count as one request. Individual events travel over that connection. Each connection receives an initial snapshot. Manifest streams publish when their selected page changes. Statistics streams also publish clock updates. Use `curl -N https://blocktsa.com/stats/events` to watch from a terminal. Both endpoints share the limit of four simultaneous streams per IP and 48 per instance.

## Bash and curl

```bash
service=https://blocktsa.com
hash=0x$(sha512sum document.pdf | cut -d' ' -f1)
curl --fail-with-body -X POST "$service/submit/$hash"
curl --fail-with-body "$service/$hash/status?kind=document"
curl --fail "$service/$hash/manifest?kind=document" -o manifest.txt
LC_ALL=C grep -Fx -- "${hash#0x}" manifest.txt
sha512sum manifest.txt
```

## Go

```go
package main
import ("crypto/sha512"; "fmt"; "io"; "net/http"; "os"; "time")
func main() {
    f, err := os.Open(os.Args[1]); if err != nil { panic(err) }; defer f.Close()
    h := sha512.New(); if _, err = io.Copy(h, f); err != nil { panic(err) }
    url := fmt.Sprintf("https://blocktsa.com/submit/0x%x", h.Sum(nil))
    req, err := http.NewRequest("POST", url, nil); if err != nil { panic(err) }
    res, err := (&http.Client{Timeout: 10*time.Second}).Do(req)
    if err != nil { panic(err) }; defer res.Body.Close()
    fmt.Println(res.Status); io.Copy(os.Stdout, io.LimitReader(res.Body, 65536))
}
```

## Python 3.11+

```python
import hashlib, urllib.request
with open("document.pdf", "rb") as document:
    digest = hashlib.file_digest(document, "sha512").hexdigest()
req = urllib.request.Request("https://blocktsa.com/submit/0x" + digest, method="POST")
with urllib.request.urlopen(req, timeout=10) as response:
    print(response.read(65536).decode())
```

## Browser JavaScript

For a small UTF-8 text input on the instance origin:

```js
const bytes = new TextEncoder().encode("archive");
const hash = new Uint8Array(await crypto.subtle.digest("SHA-512", bytes));
const hex = Array.from(hash, b => b.toString(16).padStart(2, "0")).join("");
const response = await fetch("/submit/0x" + hex, {method: "POST"});
console.log(response.status, await response.json());
```

## Independent event verification

Retrieve the transaction receipt and the block by number from your node. Check receipt status 0x1, the configured emitter and the expected event signature. Concatenate the 64 hex digits of topic 1 with the 64 hex digits of topic 2. Compare the resulting 128 hex digits with sha512sum of the exact manifest file. Verify transaction membership at the receipt index and compare the block hash with the canonical block at that height. Recheck ancestry against a finalized head. The CLI and browser verifier perform these checks directly via RPC. HTTPS protects transport; a malicious RPC node can still fabricate a consistent response. Use a synchronized independently operated node for independent chain data.
