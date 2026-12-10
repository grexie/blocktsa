import { sha256, sha512 } from "@noble/hashes/sha2.js";
import { gzipSync, strToU8 } from "fflate";
import { keccak_256 } from "@noble/hashes/sha3.js";
import runtime from "../contract/runtime.hex";
export const hex = (b) =>
  Array.from(b, (v) => v.toString(16).padStart(2, "0")).join("");
export const raw = (s) =>
  Uint8Array.from(s.match(/../g) || [], (v) => parseInt(v, 16));
export const alg = (h) => (h.length === 66 ? "sha256" : "sha512");
export function normalize(s) {
  s = s.trim().toLowerCase();
  if (!/^0x(?:[a-f0-9]{64}|[a-f0-9]{128})$/.test(s))
    throw Error("Enter a 0x-prefixed SHA-256 or SHA-512 hash.");
  return s;
}
export async function hashSource(input, algorithm, salt) {
  if (!["sha256", "sha512"].includes(algorithm))
    throw Error("Invalid algorithm.");
  const prefix = salt
    ? new Uint8Array([...strToU8("BlockTSA:salted:v1\0"), ...salt])
    : new Uint8Array();
  if (salt && salt.length !== 32)
    throw Error("The salt must contain 32 bytes.");
  const blob = typeof input === "string" ? new Blob([strToU8(input)]) : input;
  if (!(blob instanceof Blob)) throw Error("Select a file first.");
  if (blob.size <= 4 * 1024 * 1024) {
    const bytes = await new Blob([prefix, blob]).arrayBuffer();
    return (
      "0x" +
      hex(
        new Uint8Array(
          await crypto.subtle.digest(
            algorithm === "sha256" ? "SHA-256" : "SHA-512",
            bytes,
          ),
        ),
      )
    );
  }
  const h = (algorithm === "sha256" ? sha256 : sha512).create().update(prefix);
  for (let offset = 0; offset < blob.size; offset += 1024 * 1024)
    h.update(
      new Uint8Array(
        await blob.slice(offset, offset + 1024 * 1024).arrayBuffer(),
      ),
    );
  return "0x" + hex(h.digest());
}
const begin = "--- BEGIN BLOCKTSA PROOF ---";
const end = "--- END BLOCKTSA PROOF ---";
export const maxProofSize = 24 * 1024;
const maxPayloadSize = 16 * 1024;
const maxLeaves = 1 << 20;
const proofFields = new Set([
  "version", "commitmentAlgorithm", "documentHash", "hashAlgorithm", "merkleRoot",
  "leafIndex", "leafCount", "merkleProof", "transaction", "contract", "chain",
  "chainId", "blockNumber", "blockHash", "logIndex", "timestamp", "hashing", "salt",
]);
const digest256 = /^0x[0-9a-f]{64}$/;
const digest512 = /^0x[0-9a-f]{128}$/;

// JSON.parse validates the grammar. Inspect the same tokens before using the
// result so duplicate members and non-integer numeric encodings are rejected.
function parseProofJSON(text) {
  const value = JSON.parse(text);
  const stack = [];
  const tokens = /"(?:[^"\\]|\\.)*"\s*:?|[{}\[\]]|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
  for (const [token] of text.matchAll(tokens)) {
    if (token === "{") stack.push(new Set());
    else if (token === "[") stack.push(null);
    else if (token === "}" || token === "]") stack.pop();
    else if (token.startsWith('"') && token.endsWith(":")) {
      const field = JSON.parse(token.slice(0, -1));
      const keys = stack.at(-1);
      if (keys.has(field)) throw Error("Duplicate proof field.");
      keys.add(field);
    } else if (!token.startsWith('"') && !/^-?\d+$/.test(token))
      throw Error("Expected an integer proof field.");
  }
  return value;
}

export function validateProof(p) {
  const hasSalt = Object.hasOwn(p || {}, "salt") || Object.hasOwn(p || {}, "hashing");
  const isDigest = (regex, value) => typeof value === "string" && regex.exec(value)?.[0] === value;
  if (!p || typeof p !== "object" || Object.keys(p).some((k) => !proofFields.has(k)) ||
      p.version !== 1 || p.commitmentAlgorithm !== "blocktsa-merkle-sha512-v1" ||
      !(isDigest(digest256, p.documentHash) || isDigest(digest512, p.documentHash)) ||
      p.hashAlgorithm !== alg(p.documentHash) || !isDigest(digest512, p.merkleRoot) ||
      typeof p.chain !== "string" || !p.chain.trim() ||
      !Number.isSafeInteger(p.chainId) || p.chainId < 1 ||
      !isDigest(/^0x[0-9a-fA-F]{40}$/, p.contract) ||
      !isDigest(digest256, p.transaction) || !isDigest(digest256, p.blockHash) ||
      !Number.isSafeInteger(p.blockNumber) || p.blockNumber < 0 ||
      !Number.isSafeInteger(p.logIndex) || p.logIndex < 0 ||
      typeof p.timestamp !== "string" ||
      !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(p.timestamp) ||
      !Number.isFinite(Date.parse(p.timestamp)) ||
      new Date(p.timestamp).toISOString().replace(".000Z", "Z") !== p.timestamp ||
      (hasSalt && (!isDigest(/^[0-9a-f]{64}$/, p.salt) || p.hashing !== "blocktsa-salted-v1")))
    throw Error("Invalid BlockTSA proof metadata.");

  if (!Number.isInteger(p.leafCount) || p.leafCount < 1 || p.leafCount > maxLeaves ||
      !Number.isInteger(p.leafIndex) || p.leafIndex < 0 || p.leafIndex >= p.leafCount ||
      !Array.isArray(p.merkleProof))
    throw Error("Invalid Merkle leaf index, count or path.");

  let n = p.leafCount, index = p.leafIndex;
  const sides = [];
  while (n > 1) {
    const k = 1 << (31 - Math.clz32(n - 1));
    if (index < k) { sides.push("right"); n = k; }
    else { sides.push("left"); index -= k; n -= k; }
  }
  if (sides.length !== p.merkleProof.length) throw Error("Invalid Merkle path length.");
  let hash = sha512(Uint8Array.of(0, p.hashAlgorithm === "sha256" ? 1 : 2, ...raw(p.documentHash.slice(2))));
  for (const sibling of p.merkleProof) {
    if (!sibling || typeof sibling !== "object" || Object.keys(sibling).length !== 2 ||
        sibling.side !== sides.pop() || !isDigest(digest512, sibling.hash))
      throw Error("Invalid Merkle path step.");
    const other = raw(sibling.hash.slice(2));
    hash = sha512(sibling.side === "left" ? Uint8Array.of(1, ...other, ...hash) : Uint8Array.of(1, ...hash, ...other));
  }
  if ("0x" + hex(hash) !== p.merkleRoot) throw Error("Merkle root mismatch.");
  return p;
}

export function makeProofFile(proof) {
  validateProof(proof);
  const compressed = gzipSync(strToU8(JSON.stringify(proof)), { mtime: 0 });
  return [begin, ...btoa(String.fromCharCode(...compressed)).match(/.{1,80}/g), end, ""].join("\n");
}

async function unpackProofFile(file) {
  const lines = (await file.text()).replace(/\r\n/g, "\n").split("\n");
  if (lines.at(-1) === "") lines.pop();
  if (
    lines.shift() !== begin ||
    lines.pop() !== end ||
    !lines.length ||
    lines.some((line, i) =>
      i + 1 < lines.length
        ? !/^[A-Za-z0-9+/]{80}$/.test(line)
        : !/^[A-Za-z0-9+/]{1,80}={0,2}$/.test(line) ||
          line.length > 80 ||
          line.length % 4 !== 0,
    )
  )
    throw Error("Invalid BlockTSA proof framing or base64.");
  const encoded = lines.join("");
  const binary = atob(encoded);
  if (btoa(binary) !== encoded) throw Error("Invalid proof base64.");
  const compressed = Uint8Array.from(binary, (c) => c.charCodeAt(0));
  const reader = new Blob([compressed])
    .stream()
    .pipeThrough(new DecompressionStream("gzip"))
    .getReader();
  const chunks = [];
  let size = 0;
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    size += value.length;
    if (size > maxPayloadSize) {
      await reader.cancel();
      throw Error("Proof payload exceeds the size limit.");
    }
    chunks.push(value);
  }
  const payload = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(
    await new Blob(chunks).arrayBuffer()
  );
  return validateProof(parseProofJSON(payload));
}

export async function readProofInput(file) {
  if (file.size > maxProofSize) throw Error("Select a proof file under 24 KiB.");
  return unpackProofFile(file);
}

const topic = "0x" + hex(keccak_256(strToU8("Timestamp(bytes32,bytes32)")));
export async function chainVerify(
  endpoint,
  p,
  step,
) {
  const url = new URL(endpoint);
  if (
    url.protocol !== "https:" &&
    !(
      url.protocol === "http:" &&
      ["127.0.0.1", "localhost"].includes(url.hostname)
    )
  )
    throw Error("Use HTTPS or a local RPC.");
  if (
    !/^0x[0-9a-f]{40}$/i.test(p.contract) ||
    !/^0x[0-9a-f]{64}$/i.test(p.transaction)
  )
    throw Error("Enter a contract address and transaction hash.");
  async function rpc(method, params) {
    const r = await fetch(url, {
      method: "POST",
      credentials: "omit",
      referrerPolicy: "no-referrer",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
      signal: AbortSignal.timeout(15000),
    });
    if (!r.ok) throw Error("RPC HTTP " + r.status);
    const obj = await r.json();
    if (obj.error || obj.result == null)
      throw Error("RPC could not supply " + method);
    return obj.result;
  }
  if (BigInt(await rpc("eth_chainId", [])) !== BigInt(p.chainId))
    throw Error("Chain ID mismatch.");
  const r = await rpc("eth_getTransactionReceipt", [p.transaction]);
  if (
    r.status !== "0x1" ||
    r.transactionHash.toLowerCase() !== p.transaction.toLowerCase()
  )
    throw Error("Transaction receipt mismatch.");
  const l = r.logs.find(
    (l) =>
      !l.removed &&
      l.blockHash === r.blockHash &&
      BigInt(l.logIndex) === BigInt(p.logIndex) &&
      BigInt(l.blockNumber) === BigInt(r.blockNumber) &&
      BigInt(l.transactionIndex) === BigInt(r.transactionIndex) &&
      l.transactionHash === r.transactionHash &&
      l.address.toLowerCase() === p.contract.toLowerCase() &&
      l.data === "0x" &&
      l.topics.length === 3 &&
      l.topics[0].toLowerCase() === topic &&
      ("0x" + l.topics[1].slice(2) + l.topics[2].slice(2)).toLowerCase() ===
        p.merkleRoot,
  );
  if (
    !l ||
    (await rpc("eth_getCode", [p.contract, r.blockNumber])) !==
      "0x" + runtime.trim()
  )
    throw Error("Contract or commitment event mismatch.");
  step(3);
  const block = await rpc("eth_getBlockByNumber", [r.blockNumber, false]);
  if (
    block.hash !== r.blockHash ||
    block.transactions[Number(BigInt(r.transactionIndex))] !== r.transactionHash
  )
    throw Error("Transaction is outside the canonical block.");
  const stamp = new Date(Number(BigInt(block.timestamp)) * 1000);
  if (
    p.blockHash !== block.hash ||
    BigInt(p.blockNumber) !== BigInt(block.number) ||
    Date.parse(p.timestamp) !== stamp.getTime()
  )
    throw Error("Proof metadata differs from blockchain evidence.");
  step(4, stamp.toISOString());
  let state = "Included";
  for (const [tag, label] of [["finalized", "Finalized"], ["safe", "Safe"]]) {
    const head = await rpc("eth_getBlockByNumber", [tag, false]).catch(() => null);
    if (head && BigInt(head.number) >= BigInt(block.number)) {
      state = label;
      break;
    }
  }
  if (
    (await rpc("eth_getBlockByNumber", [r.blockNumber, false])).hash !==
    block.hash
  )
    throw Error("Canonical block changed.");
  step(5);
  return { time: stamp.toISOString(), state };
}
