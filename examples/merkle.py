"""Verify a document's Merkle inclusion using Python's standard library."""

import hashlib
import json
import re
import sys
from pathlib import Path


def decode(s, digits):
    if not isinstance(s, str) or not re.fullmatch(r"0x[0-9a-f]{%d}" % digits, s):
        raise ValueError("invalid digest")
    return bytes.fromhex(s[2:])


def verify(document, proof, root):
    alg = proof["hashAlgorithm"]
    if alg not in ("sha256", "sha512"):
        raise ValueError("invalid hash algorithm")
    salt = proof.get("salt")
    if "salt" in proof or "hashing" in proof:
        if proof.get("hashing") != "blocktsa-salted-v1":
            raise ValueError("invalid salted hash algorithm")
        document = b"BlockTSA:salted:v1\0" + decode("0x" + salt, 64) + document
    digest = hashlib.new(alg, document).digest()
    if digest != decode(proof["documentHash"], len(digest) * 2):
        return False
    index, count = proof["leafIndex"], proof["leafCount"]
    if type(index) is not int or type(count) is not int or not 0 <= index < count <= 2**20:
        raise ValueError("invalid position")
    directions = []
    while count > 1:
        k = 1 << ((count - 1).bit_length() - 1)
        if index < k:
            directions.append("right")
            count = k
        else:
            directions.append("left")
            index -= k
            count -= k
    path = proof["merkleProof"]
    if len(path) != len(directions):
        return False
    acc = hashlib.sha512(bytes([0, len(digest) // 32]) + digest).digest()
    for step, side in zip(path, reversed(directions)):
        if step["side"] != side:
            return False
        sibling = decode(step["hash"], 128)
        pair = sibling + acc if side == "left" else acc + sibling
        acc = hashlib.sha512(b"\1" + pair).digest()
    return acc == decode(root, 128)


if __name__ == "__main__":
    vectors = json.loads(Path(sys.argv[1]).read_text())
    for batch in vectors:
        for leaf in batch["leaves"]:
            proof = dict(leaf, leafIndex=leaf["index"], leafCount=leaf["count"], merkleProof=leaf["path"])
            assert verify(bytes.fromhex(leaf["documentHex"]), proof, batch["root"]) == leaf["valid"]
    print("Python vectors verified")
