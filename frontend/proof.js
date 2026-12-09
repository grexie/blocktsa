import { sha256, sha512 } from "@noble/hashes/sha2.js";
import { gzipSync, strToU8, strFromU8 } from "fflate";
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
export function membership(bytes, hash) {
  if (bytes.length > 1290000 || bytes.at(-1) !== 10)
    throw Error("Invalid manifest size or trailing LF.");
  const lines = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true })
    .decode(bytes)
    .slice(0, -1)
    .split("\n");
  let prev = "",
    found = false;
  for (const line of lines) {
    if (!/^(?:[0-9a-f]{64}|[0-9a-f]{128})$/.test(line) || line <= prev)
      throw Error("Manifest is not canonical.");
    found ||= line === hash.slice(2);
    prev = line;
  }
  if (!found) throw Error("The document hash is absent from the manifest.");
}
const begin = "--- BEGIN BLOCKTSA PROOF ---";
const end = "--- END BLOCKTSA PROOF ---";
export const maxProofSize = 2000000;
const maxPayloadSize = 1400000;

export function makeProofFile(manifest, m) {
  const payload = {
    version: 1,
    manifest: strFromU8(manifest),
    sha512sum: m.digest.slice(2),
    documentHash: m.documentHash,
    hashAlgorithm: m.hashAlgorithm,
    transaction: m.transaction,
    contract: m.contract,
    chain: m.network,
    chainId: m.chainId,
    blockNumber: m.blockNumber,
    blockHash: m.blockHash,
    logIndex: m.logIndex,
    timestamp: m.timestamp,
    ...(m.salt ? { hashing: m.hashing, salt: m.salt } : {}),
  };
  const compressed = gzipSync(strToU8(JSON.stringify(payload)), { mtime: 0 });
  let binary = "";
  for (let i = 0; i < compressed.length; i += 8192)
    binary += String.fromCharCode(...compressed.subarray(i, i + 8192));
  return [begin, ...btoa(binary).match(/.{1,80}/g), end, ""].join("\n");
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
  const p = JSON.parse(
    new TextDecoder("utf-8", { fatal: true }).decode(
      await new Blob(chunks).arrayBuffer(),
    ),
  );
  if (
    p?.version !== 1 ||
    typeof p.manifest !== "string" ||
    !/^[0-9a-f]{128}$/.test(p.sha512sum) ||
    p.documentHash !== normalize(p.documentHash) ||
    p.hashAlgorithm !== alg(p.documentHash) ||
    typeof p.chain !== "string" ||
    !p.chain.trim() ||
    !Number.isSafeInteger(p.chainId) ||
    p.chainId < 1 ||
    !/^0x[0-9a-f]{40}$/i.test(p.contract) ||
    !/^0x[0-9a-f]{64}$/i.test(p.transaction) ||
    !/^0x[0-9a-f]{64}$/i.test(p.blockHash) ||
    !Number.isSafeInteger(p.blockNumber) ||
    p.blockNumber < 0 ||
    !Number.isSafeInteger(p.logIndex) ||
    p.logIndex < 0 ||
    !Number.isFinite(Date.parse(p.timestamp)) ||
    ((p.salt !== undefined || p.hashing !== undefined) &&
      (!/^[0-9a-f]{64}$/.test(p.salt) || p.hashing !== "blocktsa-salted-v1"))
  )
    throw Error("Invalid BlockTSA proof metadata.");
  const manifest = strToU8(p.manifest);
  membership(manifest, p.documentHash);
  const digest = await hashSource(new Blob([manifest]), "sha512");
  if (digest !== "0x" + p.sha512sum)
    throw Error("Manifest SHA-512 checksum mismatch.");
  return { manifest, proof: { ...p, digest }, armored: true };
}

export async function readProofInput(file) {
  if (file.size > maxProofSize) throw Error("Select a proof file under 2 MB.");
  const prefix = await file.slice(0, begin.length).text();
  if (prefix.startsWith("PK"))
    throw Error("Choose an armored BlockTSA .proof file.");
  if (prefix.startsWith("-") || file.name.toLowerCase().endsWith(".proof"))
    return unpackProofFile(file);
  if (file.size > 1290000) throw Error("Manifest exceeds the size limit.");
  return { manifest: new Uint8Array(await file.arrayBuffer()) };
}

const topic = "0x" + hex(keccak_256(strToU8("Timestamp(bytes32,bytes32)")));
export async function chainVerify(
  endpoint,
  p,
  digest,
  step,
  allowSafe = false,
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
      l.transactionHash === r.transactionHash &&
      l.address.toLowerCase() === p.contract.toLowerCase() &&
      l.data === "0x" &&
      l.topics.length === 3 &&
      l.topics[0].toLowerCase() === topic &&
      ("0x" + l.topics[1].slice(2) + l.topics[2].slice(2)).toLowerCase() ===
        digest,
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
    (p.blockHash && p.blockHash !== block.hash) ||
    (p.blockNumber != null && BigInt(p.blockNumber) !== BigInt(block.number)) ||
    (p.logIndex != null && BigInt(p.logIndex) !== BigInt(l.logIndex)) ||
    (p.timestamp && Date.parse(p.timestamp) !== stamp.getTime())
  )
    throw Error("Proof metadata differs from blockchain evidence.");
  step(4, stamp.toISOString());
  let state = "Finalized";
  let final;
  try {
    final = await rpc("eth_getBlockByNumber", ["finalized", false]);
  } catch (error) {
    if (!allowSafe) throw error;
  }
  if (!final || BigInt(final.number) < BigInt(block.number)) {
    if (!allowSafe)
      throw Error("Included at " + stamp.toISOString() + ". Finality pending.");
    const safe = await rpc("eth_getBlockByNumber", ["safe", false]);
    if (BigInt(safe.number) < BigInt(block.number))
      throw Error(
        "Transaction included. Waiting for the block to become safe.",
      );
    state = "Safe";
  }
  if (
    (await rpc("eth_getBlockByNumber", [r.blockNumber, false])).hash !==
    block.hash
  )
    throw Error("Canonical block changed.");
  step(5);
  return { time: stamp.toISOString(), state };
}
