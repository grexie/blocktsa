# BlockTSA contract

BlockTSA version 1 uses the [Merkle commitment contract on Base Mainnet](https://basescan.org/address/0xb4031BF5c3A89E0124BAf49Fbf76b37F238c6eD2) (chain ID 8453). Deployment transaction [0x074038f8d77156ad74d0e0bb0e6be30d999bd3833629492cc8645134403ffe92](https://basescan.org/tx/0x074038f8d77156ad74d0e0bb0e6be30d999bd3833629492cc8645134403ffe92).

`stamp(bytes32,bytes32)` takes the SHA-512 Merkle root as its high and low 32-byte halves. The `Timestamp(bytes32,bytes32)` event emits those same halves in indexed topics 1 and 2, with no event data. Topic 0 is `0x58b533106ce2cf3a57e0af8618f7229b16e2516bc9607fadcb7d5488f75e961f`.

## Reproduce the contract

From the repository root run `npm ci`, then `npm run contract -- --check`. The pinned solc-js version and complete standard JSON settings are recorded in compiler.json. The script compiles BlockTSA.sol and compares ABI, creation bytecode, runtime bytecode and compiler metadata byte-for-byte. Run `npm run contract` to regenerate them. No network or compiler downloads are needed once dependencies are installed. Paris EVM output avoids a dependency on later opcodes.

The contract is non-upgradeable and event-only. An independent deployment uses the same creation bytes. Runtime byte comparison in the worker and verifiers ensures the configured address has the reviewed code. The local EVM suite tests deployment, successful event emission and rejection of a mismatched Merkle root.
