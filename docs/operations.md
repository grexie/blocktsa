# Self-hosting

Build with Go 1.27.5 using `CGO_ENABLED=0 go build -trimpath -o blocktsa .`. The checked-in frontend, contract and documentation are embedded. Node is needed only for development. The example Compose and systemd services persist application state and run under an unprivileged user.

Create a strong keystore password in a private file, then run:

```sh
export BLOCKTSA_PASSWORD_FILE=/secure/blocktsa-password
export BLOCKTSA_WALLET=/var/lib/blocktsa/keystore
blocktsa wallet create
blocktsa wallet address
blocktsa wallet balance --chain base-sepolia
blocktsa deploy --chain base-sepolia
```

Deploy spends network funds. Record the emitted address and transaction; confirm finality on the selected network before configuring the service. An independent operator can use an existing matching contract. Use an exclusive signing wallet for each running database. A secret manager can inject BLOCKTSA_PRIVATE_KEY instead of a keystore.

```sh
export BLOCKTSA_CHAIN=base-sepolia
export BLOCKTSA_CONTRACT=0xYOUR_DEPLOYED_ADDRESS
export BLOCKTSA_DB=/var/lib/blocktsa/blocktsa.db
blocktsa serve --listen 127.0.0.1:8080
```

Base mainnet defaults to chain 8453 and Base Sepolia to 84532. For another EVM network supply --chain NAME --chain-id ID --rpc HTTPS_URL --contract ADDRESS. The network needs canonical historical headers, receipts, contract code and safe/finalized tags for all verification stages. A network without finality tags keeps proofs unfinalized. Comma-separated RPC URLs provide failover. Each connection checks the expected chain ID. CLI `--service URL` selects the HTTP API for submit, status, download and stats.

## Public deployment

The public instance anchors on Base Mainnet (chain ID 8453) at `0xFDa80EDC71d61eC91D105e7DA11c72c6af8B90c2`. The [deployment receipt](https://basescan.org/tx/0x9d343da082a4c3fc604e99cea01a295bd721bd29ef41dbbe72ea57b8d8035412) records the creation transaction. Use this contract as the expected emitter when verifying public proofs.

## Configuration

Precedence is defaults, JSON file named in BLOCKTSA_CONFIG, environment, flags. JSON keys are flag names with string values. For environment variables convert the flag name to uppercase, replace hyphens with underscores and prefix BLOCKTSA_. Examples are BLOCKTSA_CHAIN_ID and BLOCKTSA_TRUSTED_PROXIES. RPC credentials and signing secrets belong in private files or a secret manager.

| Option | Default | Meaning |
| --- | --- | --- |
| db, wallet | data/blocktsa.db, data/keystore | Private persistent paths |
| listen, service | 127.0.0.1:8080, https://blocktsa.com | Server bind and CLI service |
| chain, chain-id, rpc | base, 8453, https://mainnet.base.org | Select network and nodes |
| contract, password-file | unset | Deployed contract and keystore unlock file |
| per-ip, global | 1, 600 | New hashes per fixed UTC minute |
| batch, queue | 1000, 10000 | Entries per minute and total pending submissions |
| ipv6-prefix | 128 | Per-address IPv6 default. Set 64 to aggregate a subnet. |
| trusted-proxies | empty | CIDRs permitted to append X-Forwarded-For |
| retention-days, max-db | 30, 4294967296 | Days from observed finality and byte threshold for new submissions |
| max-fee, extra-fee | 100000000000000, 10000000000000 | Per-attempt execution envelope and ancillary reserve in wei |
| daily-fee, monthly-fee | 5000000000000000, 100000000000000000 | UTC calendar expenditure budgets in wei |

API calls have a fixed ceiling of 15 per client per UTC minute. Distributed admission is bounded at 20,000 distinct API clients in one minute. Use TLS and a trusted proxy that overwrites incoming forwarding headers at the internet edge. Disable access logs that would record document digests in paths. Caddy example listens on blocktsa.com. Configure DNS and persistent TLS storage separately.

## Operations and recovery

Synchronize the host clock with NTP. Batches follow exact UTC minute membership even across scheduler delays and restarts. A full minute rejects excess new hashes with 429 and leaves them available for client retry. Check /readyz, retrying manifests, wallet balance, filesystem free space and RPC health. Use explicit readiness probes at intervals compatible with the API limit. Unanchored records stay on disk until finality; database admission limits require spare space for pending work and backend page allocation. Configure OS volume quotas and free-space alerts.

For a consistent offline backup stop the service, copy the database, keystore and configuration to encrypted backup storage, and restart. Store the unlock secret separately. Restore into an isolated directory and check integrity using `blocktsa compact NEW_PATH --db RESTORED_DB`. This opens a read-only source with bbolt locking, creates a new compacted file and checks its pages. Keep the original until the restored instance is verified. For a normal restart use the current database; it contains the durable signed envelopes. Restoring an older snapshot can omit acknowledged submissions or newer transactions. Reconcile the wallet's chain history and any later outbox backup before resuming signing from a historical copy. Run one active signer. Archive portable proofs externally before retention expires.

At one nonempty window per minute the non-leap-year ceiling is 525,600 generated batches. At an illustrative $0.0002015 per successful transaction, that is $105.91/year, plus hosting, RPC, deployment, replacements that consume gas, and failed transactions. Empty minutes incur no anchor fee. Estimates vary with network fees and exchange rates. Set `BLOCKTSA_DEPLOYMENT_TX` to the creation transaction hash for the configured contract to include its one-time fee. The service checks the deployment against the contract address and bytecode. Spend includes canonical mined receipts, including reverted anchor attempts and applicable L1 and operator fees. The service groups fees by the inclusion block’s UTC timestamp, reverses orphaned receipts and counts each fee once through finality. The statistics page shows ETH rounded to nine decimal places. Budget reservations bound execution exposure; an ancillary fee reserve is an estimate on networks charging additional fees.

## Paused anchoring and Swarm ingress

Set BLOCKTSA_ANCHOR_MODE=paused to run durable intake, UTC collation, downloads and verification without loading a signing wallet or submitting blockchain transactions. The homepage and /stats expose the paused state. The outbox survives until an operator deliberately enables the signer with an approved contract on the same chain. Batches created during the pause get their blockchain timestamp only on subsequent inclusion.

The Swarm example uses an existing external volume, an external Traefik overlay and its Cloudflare DNS-01 resolver. Set BLOCKTSA_IMAGE to a verified image digest and BLOCKTSA_NODE to the chosen hostname. Inspect the volume mountpoint with docker volume inspect and findmnt before deployment. For Cloudflare-proxied ingress, set BLOCKTSA_TRUSTED_PROXIES to the immediate trusted Traefik task IPs and BLOCKTSA_CLOUDFLARE_CIDRS to the current official Cloudflare IP ranges. Update the trusted proxy list if Traefik task IPs change. The service uses CF-Connecting-IP only when the first independently identified upstream hop is a configured Cloudflare address. Keep the overlay closed to untrusted workloads. The router disables access logs and tracing for hash-bearing paths. Leave wallet credentials unmounted during a prolonged pause.

Base operator fee calculations may change at network upgrades. When a receipt gives operator parameters without an explicit total, BlockTSA asks the historical GasPriceOracle for the fee at the inclusion block. See the [OP Stack predeploy specification](https://specs.optimism.io/protocol/isthmus/predeploys.html) and [Jovian execution rules](https://specs.optimism.io/protocol/jovian/exec-engine.html).
