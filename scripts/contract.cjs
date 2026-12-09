const fs = require("node:fs");
const solc = require("solc");
const source = fs.readFileSync("contract/BlockTSA.sol", "utf8");
const settings = {
  optimizer: { enabled: true, runs: 200 },
  evmVersion: "paris",
  metadata: { bytecodeHash: "none", appendCBOR: false },
  outputSelection: {
    "*": { "*": ["abi", "evm.bytecode.object", "evm.deployedBytecode.object"] },
  },
};
const output = JSON.parse(
  solc.compile(
    JSON.stringify({
      language: "Solidity",
      sources: { "BlockTSA.sol": { content: source } },
      settings,
    }),
  ),
);
for (const issue of output.errors || []) {
  console.error(issue.formattedMessage);
  if (issue.severity === "error") process.exit(1);
}
const compiled = output.contracts["BlockTSA.sol"].BlockTSA;
for (const [name, value] of Object.entries({
  "abi.json": JSON.stringify(compiled.abi, null, 2),
  "deploy.hex": compiled.evm.bytecode.object,
  "runtime.hex": compiled.evm.deployedBytecode.object,
  "compiler.json": JSON.stringify(
    { version: solc.version(), settings },
    null,
    2,
  ),
})) {
  const path = "contract/" + name;
  if (process.argv.includes("--check")) {
    if (fs.readFileSync(path, "utf8") !== value + "\n")
      throw Error("rebuild " + path);
  } else fs.writeFileSync(path, value + "\n");
}
