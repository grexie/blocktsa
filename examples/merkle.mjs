import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";

const digest = (algorithm, bytes) => createHash(algorithm).update(bytes).digest();

function decode(value, bytes) {
  if (typeof value !== "string" || !new RegExp(`^0x[0-9a-f]{${2 * bytes}}$`).test(value))
    throw Error("Invalid digest");
  return Buffer.from(value.slice(2), "hex");
}

export function verify(document, proof, root) {
  const { hashAlgorithm, documentHash, merkleProof } = proof;
  if (hashAlgorithm !== "sha256" && hashAlgorithm !== "sha512")
    throw Error("Invalid hash algorithm");
  if (Object.hasOwn(proof, "salt") || Object.hasOwn(proof, "hashing")) {
    if (proof.hashing !== "blocktsa-salted-v1") throw Error("Invalid salted hash algorithm");
    document = Buffer.concat([Buffer.from("BlockTSA:salted:v1\0"), decode("0x" + proof.salt, 32), document]);
  }
  const hash = digest(hashAlgorithm, document);
  if (!hash.equals(decode(documentHash, hash.length))) return false;
  let index = proof.leafIndex;
  let count = proof.leafCount;
  if (!Number.isInteger(index) || !Number.isInteger(count) || index < 0 || count > 2 ** 20 || index >= count)
    throw Error("Invalid position");
  const directions = [];
  while (count > 1) {
    const k = 1 << (31 - Math.clz32(count - 1));
    if (index < k) {
      directions.push("right");
      count = k;
    } else {
      directions.push("left");
      index -= k;
      count -= k;
    }
  }
  if (merkleProof.length !== directions.length) return false;
  let acc = digest("sha512", Buffer.concat([Buffer.from([0, hash.length / 32]), hash]));
  for (const step of merkleProof) {
    if (step.side !== directions.pop()) return false;
    const sibling = decode(step.hash, 64);
    const pair = step.side === "left" ? [sibling, acc] : [acc, sibling];
    acc = digest("sha512", Buffer.concat([Buffer.from([1]), ...pair]));
  }
  return acc.equals(decode(root, 64));
}

if (process.argv[2]) {
  const vectors = JSON.parse(readFileSync(process.argv[2], "utf8"));
  for (const batch of vectors) {
    for (const leaf of batch.leaves) {
      const proof = { ...leaf, leafIndex: leaf.index, leafCount: leaf.count, merkleProof: leaf.path };
      if (verify(Buffer.from(leaf.documentHex, "hex"), proof, batch.root) !== leaf.valid)
        throw Error("Vector mismatch");
    }
  }
  console.log("JavaScript vectors verified");
}
