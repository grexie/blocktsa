# BlockTSA

**Time passes. Proof remains.**

[![Sponsor BlockTSA on GitHub](.github/sponsor.svg)](https://github.com/sponsors/grexie?metadata_project=blocktsa)

Free, open-source blockchain timestamping. One Go binary, one bbolt database and one event-only EVM contract. Default network: Base Mainnet. Public service domain: **blocktsa.com**. Each instance configures its own contract.

Hash a file locally. BlockTSA puts that hash in a sorted text manifest and records the manifest's full SHA-512 digest on-chain. Save the manifest and verify the commitment with your own node, even if the submitting instance disappears.

## Build and use

```sh
CGO_ENABLED=0 go build -trimpath -o blocktsa .
./blocktsa version
./blocktsa submit document.pdf
./blocktsa status 0xHASH
./blocktsa download 0xHASH > manifest.txt
./blocktsa verify document.pdf --proof saved.proof \
  --rpc "$RPC" --chain-id "$CHAIN_ID" --contract "$CONTRACT"
```

The submit client defaults to SHA-512 and the public service URL. Use `--service URL` for another instance. Verification reads the blockchain directly. Set `--tx` with a standalone manifest, or use event search on a node supporting historical log queries. Use `--algorithm sha256` for SHA-256 evidence.

## Service behavior

- UTC minute windows include their start and exclude their end. Empty minutes generate no bytes, digest, outbox work or blockchain transaction. Restarts collate each missed nonempty minute independently.
- One new SHA-256 or SHA-512 per distinct IP per UTC minute by default. Pending and 48-hour duplicate submissions reuse the existing record. A separate shared ceiling admits 15 API requests per IP per UTC minute.
- Document bytes and salts stay on the client. The downloaded proof file contains chain metadata and any private salt. Unsalted hashes of predictable data can be guessed.
- Acknowledged submissions, manifests, signed transactions and retry state survive restarts. Completed manifests expire 30 days after observed finality by default.
- Any account may submit the same commitment. Verification checks the expected contract and chain, inclusion, block time and finality.

## Sponsorship

BlockTSA is free to use, free to verify and free to self-host. Voluntary contributions help cover hosting, blockchain transaction fees and ongoing development. Everyone shares the same batches, rate limits and cryptographic guarantees. [Support BlockTSA through GitHub Sponsors](https://github.com/sponsors/grexie?metadata_project=blocktsa).

## Run locally

The test suite deploys the embedded contract to an ephemeral Go Ethereum EVM. It funds a generated account with simulated ETH and exercises the HTTP, storage and verifier paths.

```sh
go test ./...
go test -race ./...
go vet ./...
go test -run '^$' -bench . -benchmem
npm ci
npm run contract -- --check
npm run web
npx playwright install chromium
npm run test:browser
```

For an interactive local-chain instance, run `BLOCKTSA_BROWSER_FIXTURE=1 go test -timeout 30m -run '^TestBrowserService$' -count=1 -v` and open http://127.0.0.1:18931. The test RPC is http://127.0.0.1:18932, chain ID 1337. Both use loopback and temporary data. Stop with Ctrl-C.

For persistent service operation, create an encrypted wallet, configure the funded network and deployed contract, and run `blocktsa serve`. The Compose, Caddy and systemd examples are under `deploy/`. The production domain and TLS need operator configuration.

## Reference

- [Manifest protocol](PROTOCOL.md) and [proof file format](docs/proof-file.md)
- [API examples](docs/api.md) and [OpenAPI](docs/openapi.json)
- [Architecture and recovery](docs/architecture.md)
- [Operator guide](docs/operations.md)
- [AI agent skill](skills/blocktsa/SKILL.md), served at `/SKILL.md`
- [Contract and reproducible artifacts](contract/README.md)
- [Security review](SECURITY.md)
- [Contributing](CONTRIBUTING.md) and [changelog](CHANGELOG.md)

BlockTSA source is MIT licensed. Third-party components retain their licenses. See [third-party notices](licenses/README.md).
