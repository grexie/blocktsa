# Contributing

Run the Go tests, race detector and go vet as documented in README.md. For changes to the protocol, provide byte-exact vectors and describe interoperability. Keep generated contract and web artifacts in the same commit as their inputs. Use npm ci and npm run web to rebuild the frontend. Run npm run contract followed by npm run contract -- --check after a Solidity change. Browser tests start their own local EVM. Release builds use CGO_ENABLED=0 and pinned toolchain and module versions.

Use a pull request describing the observable change, test evidence and any compatibility impact. Exclude real credentials and production wallet material.
