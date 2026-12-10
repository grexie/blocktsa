# Security and trust

Report a security issue privately to the maintainers using the GitHub repository's security contact or private advisory channel when enabled. Avoid putting private documents, salts, credentials or sensitive document hashes in issue reports.

## Review of the service

| Area | Controls and residual risks |
| --- | --- |
| HTTP intake | Strict hex lengths and decoding, empty request bodies, small header and URI limits, bounded active handlers, read/write deadlines. A public network flood still requires upstream capacity controls. |
| Quotas | Each UTC minute has separate combined-algorithm new-hash and shared API call quotas. HMAC identifiers rotate with the minute. Shared NATs share allowances. Distributed clients can consume the global allowance. Rate records are pruned and there is a ceiling on distinct request identities. |
| Proxies and IPv6 | Forwarding headers are consulted only behind configured CIDRs, scanned from the trusted right edge. Use explicit ingress CIDRs and canonical IPv4-mapped addresses. Default IPv6 /128 respects distinct IPs. Configure /64 where subnet rotation is a concern. |
| Browser | Same-origin submission checks, restrictive CSP, no external scripts, tracking or document uploads. Dynamic record strings are escaped or assigned as text. The verifier connects to a user-selected HTTPS or loopback RPC. Static fixed routes and embedded assets avoid host filesystem paths. |
| Client resource use | Stream large document hashing in chunks. Bound armored input, decompressed JSON, leaf counts and path lengths. Check domain-separated SHA-512 inclusion against the declared root. Protect salted proof files as sensitive local files. |
| Storage | bbolt synchronized commits, single-writer transactions, atomic queue-to-batch transfer, bounded per-minute work, limits on queue and database admissions. Use filesystem monitoring and tested encrypted backups. A failed disk can still lose data. bbolt file size includes reusable pages. |
| Chain and RPC | Validate chain ID, canonical block hash, transaction membership, receipt success, event signature, emitter, topics, deployed runtime and tagged finality. These checks trust the RPC's view of consensus. Use a synchronized independently operated node to reduce provider trust. |
| Wallet and retries | Encrypted keystore or injected secret, dedicated wallet, pinned chain and contract identity. Store signed envelopes and nonce reservation before broadcast, reconcile finalized consumed nonces, and retry with capped frequency and same-nonce fee replacement. Backup and monitor the signer. Compromise enables expenditure and future stamps. |
| Expenditure | Per-transaction maximum execution envelope, estimated ancillary reserve, UTC daily and monthly reservations. Record observed L1 and operator fees where provided. RPC fee proposals, L1 fees, external wallet activity and historical restore may affect actual spend. A low funded balance bounds funds at risk. |
| Operational privacy | The application omits request-path logging. Reverse proxies, DNS services, RPC providers and network operators have their own observability. Disable path logging at every ingress. Sibling leaf commitments can reveal guesses of predictable unsalted documents. |

## Cryptographic scope

SHA-256 and SHA-512 have classical generic preimage costs about 2^256 and 2^512 and collision costs about 2^128 and 2^256. Idealized quantum search reduces generic preimage exponents by half. Quantum collision-query algorithms can reach about 2^(n/3) with strong resource assumptions. An archival design also relies on publication, retained evidence, chain consensus and signature schemes. Sufficiently capable quantum computers running Shor's algorithm threaten the elliptic-curve signatures used by current EVM accounts. BlockTSA makes no quantum-proof guarantee.

The contract has a single nonpayable function. It emits two indexed words, with no mutable contract storage, owner, token, upgrade path, external calls or withdrawals. Anyone can stamp. The actual chain block timestamp is the evidence time under that chain's timestamp rules. A timestamp alone cannot establish authorship or the truth of document contents.
