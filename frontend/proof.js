import { sha256, sha512 } from "@noble/hashes/sha2.js";
import { zipSync, unzipSync, strToU8, strFromU8 } from "fflate";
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
export function makeBundle(manifest, proof) {
  return zipSync(
    {
      "manifest.txt": manifest,
      "proof.json": strToU8(JSON.stringify(proof, null, 2)),
      "README.txt": strToU8(
        "BlockTSA v1. Keep this bundle and the original document. Hash the exact manifest bytes with SHA-512 and compare both halves with the indexed Timestamp event. Check exact-line document membership. Proof metadata contains the network and transaction. A salt, when present, is private. See PROTOCOL.md in the open-source distribution.\n",
      ),
    },
    { level: 0 },
  );
}
export async function openBundle(f) {
  if (!f || f.size > 1500000)
    throw Error("Select a v1 proof ZIP under 1.5 MB.");
  const seen = new Set();
  const files = unzipSync(new Uint8Array(await f.arrayBuffer()), {
    filter: (entry) => {
      if (
        !["manifest.txt", "proof.json", "README.txt"].includes(entry.name) ||
        seen.has(entry.name) ||
        entry.compression !== 0 ||
        entry.size !== entry.originalSize ||
        entry.size > (entry.name === "manifest.txt" ? 1290000 : 65536)
      )
        throw Error("Invalid v1 proof archive.");
      seen.add(entry.name);
      return true;
    },
  });
  if (seen.size !== 3) throw Error("Incomplete v1 proof archive.");
  return {
    manifest: files["manifest.txt"],
    proof: JSON.parse(strFromU8(files["proof.json"])),
  };
}
const topic = "0x" + hex(keccak_256(strToU8("Timestamp(bytes32,bytes32)")));
export async function chainVerify(endpoint, p, digest, step) {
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
    throw Error("Bundle metadata differs from blockchain evidence.");
  step(4, stamp.toISOString());
  const final = await rpc("eth_getBlockByNumber", ["finalized", false]);
  if (BigInt(final.number) < BigInt(block.number))
    throw Error("Included at " + stamp.toISOString() + ". Finality pending.");
  if (
    (await rpc("eth_getBlockByNumber", [r.blockNumber, false])).hash !==
    block.hash
  )
    throw Error("Canonical block changed.");
  step(5);
  return stamp.toISOString();
}
