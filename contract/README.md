# Reproduce the contract

From the repository root run `npm ci`, then `npm run contract -- --check`. The pinned solc-js version and complete standard JSON settings are recorded in compiler.json. The script compiles BlockTSA.sol and compares ABI, creation bytecode, runtime bytecode and compiler metadata byte-for-byte. Run `npm run contract` to regenerate them. No network or compiler downloads are needed once dependencies are installed. Paris EVM output avoids a dependency on later opcodes.

The contract is non-upgradeable and event-only. An independent deployment uses the same creation bytes. Runtime byte comparison in the worker and verifiers ensures the configured address has the reviewed code. The local EVM suite tests deployment, successful event emission and rejection of a mismatched full digest.
