"""Merkle transparency log with dual-signed checkpoints (parity with Go)."""
from __future__ import annotations

import json
from datetime import datetime, timezone

from .sign import sign_dual, verify_dual
from .suite import hash_sha256, hexs, unhex


def _leaf(data: bytes) -> bytes:
    return hash_sha256(hash_sha256(b"kubona-merkle-leaf-v1") + data)


def _node(left: bytes, right: bytes) -> bytes:
    return hash_sha256(b"\x01" + left + right)


def _largest_pow2_less_than(n: int) -> int:
    k = 1
    while k * 2 < n:
        k *= 2
    return k


def _tree_hash(nodes: list[bytes]) -> bytes:
    n = len(nodes)
    if n == 0:
        return hash_sha256(b"")
    if n == 1:
        return nodes[0]
    k = _largest_pow2_less_than(n)
    return _node(_tree_hash(nodes[:k]), _tree_hash(nodes[k:]))


def _inclusion_path(nodes: list[bytes], index: int) -> list[bytes]:
    if len(nodes) <= 1:
        return []
    k = _largest_pow2_less_than(len(nodes))
    if index < k:
        return _inclusion_path(nodes[:k], index) + [_tree_hash(nodes[k:])]
    return _inclusion_path(nodes[k:], index - k) + [_tree_hash(nodes[:k])]


def verify_inclusion(leaf_hex: str, index: int, tree_size: int,
                     proof: list[bytes], root_hex: str) -> None:
    if index < 0 or tree_size <= 0 or index >= tree_size:
        raise ValueError("crypto: invalid leaf/index/size")
    leaf = unhex(leaf_hex)
    if len(leaf) != 32:
        raise ValueError("crypto: invalid leaf")
    cur = [0]

    def rec(i: int, n: int, h: bytes) -> bytes:
        if n == 1:
            return h
        k = _largest_pow2_less_than(n)
        if i < k:
            child = rec(i, k, h)
            if cur[0] >= len(proof):
                raise ValueError("crypto: inclusion proof too short")
            sib = proof[cur[0]]
            cur[0] += 1
            return _node(child, sib)
        child = rec(i - k, n - k, h)
        if cur[0] >= len(proof):
            raise ValueError("crypto: inclusion proof too short")
        sib = proof[cur[0]]
        cur[0] += 1
        return _node(sib, child)

    got = rec(index, tree_size, leaf)
    if cur[0] != len(proof):
        raise ValueError("crypto: inclusion proof has excess entries")
    if hexs(got) != root_hex.lower():
        raise ValueError("crypto: inclusion proof does not match root")


def _subproof(m: int, nodes: list[bytes], complete: bool) -> list[bytes]:
    n = len(nodes)
    if m == n:
        return [] if complete else [_tree_hash(nodes)]
    k = _largest_pow2_less_than(n)
    if m <= k:
        return _subproof(m, nodes[:k], complete) + [_tree_hash(nodes[k:])]
    return _subproof(m - k, nodes[k:], False) + [_tree_hash(nodes[:k])]


def verify_consistency(old_size: int, old_root_hex: str,
                       new_size: int, new_root_hex: str,
                       proof: list[bytes]) -> None:
    if old_size <= 0 or new_size < old_size:
        raise ValueError("crypto: invalid consistency sizes")
    old_root = unhex(old_root_hex)
    new_root = unhex(new_root_hex)
    if len(old_root) != 32 or len(new_root) != 32:
        raise ValueError("crypto: invalid roots")
    if old_size == new_size:
        if proof or old_root_hex.lower() != new_root_hex.lower():
            raise ValueError("crypto: same-size consistency mismatch")
        return
    cur = [0]

    def rec(m: int, n: int, complete: bool) -> tuple[bytes, bytes]:
        if m == n:
            if complete:
                return old_root, old_root
            if cur[0] >= len(proof):
                raise ValueError("crypto: consistency proof too short")
            h = proof[cur[0]]
            cur[0] += 1
            return h, h
        k = _largest_pow2_less_than(n)
        if m <= k:
            co, cn = rec(m, k, complete)
            if cur[0] >= len(proof):
                raise ValueError("crypto: consistency proof too short")
            sib = proof[cur[0]]
            cur[0] += 1
            return co, _node(cn, sib)
        co, cn = rec(m - k, n - k, False)
        if cur[0] >= len(proof):
            raise ValueError("crypto: consistency proof too short")
        left = proof[cur[0]]
        cur[0] += 1
        return _node(left, co), _node(left, cn)

    oh, nh = rec(old_size, new_size, True)
    if cur[0] != len(proof):
        raise ValueError("crypto: consistency proof has excess entries")
    if oh != old_root or nh != new_root:
        raise ValueError("crypto: consistency proof does not match roots")


class TransparencyLog:
    def __init__(self) -> None:
        self.leaves: list[bytes] = []
        self.hex: list[str] = []

    def append(self, data: bytes) -> int:
        leaf = _leaf(data)
        self.leaves.append(leaf)
        self.hex.append(hexs(leaf))
        return len(self.leaves) - 1

    def root(self) -> str:
        return hexs(_tree_hash(self.leaves))

    def inclusion_proof(self, index: int) -> list[bytes]:
        if index < 0 or index >= len(self.leaves):
            raise ValueError("crypto: leaf index out of range")
        return _inclusion_path(self.leaves, index)

    def consistency_proof(self, old_size: int) -> list[bytes]:
        n = len(self.leaves)
        if old_size <= 0 or old_size > n:
            raise ValueError("crypto: invalid consistency size")
        if old_size == n:
            return []
        return _subproof(old_size, self.leaves, True)

    def sign_checkpoint(self, kid: str, ed_priv, ml_priv) -> dict:
        cp = {
            "size": len(self.leaves),
            "root": self.root(),
            "timestamp": datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        }
        cp["sig"] = sign_dual("kubona.checkpoint.v1", checkpoint_signing_bytes(cp),
                              kid, ed_priv, ml_priv)
        return cp


class Checkpoint(dict):
    pass


def checkpoint_signing_bytes(cp: dict) -> bytes:
    return json.dumps({
        "root": cp["root"],
        "size": cp["size"],
        "timestamp": cp["timestamp"],
    }, separators=(",", ":"), sort_keys=True, ensure_ascii=False).encode("utf-8")


def verify_checkpoint(cp: dict, ed_pub, ml_pub) -> None:
    sig = cp.get("sig")
    if not sig:
        raise ValueError("crypto: checkpoint unsigned")
    if sig.get("domain") != "kubona.checkpoint.v1":
        raise ValueError("crypto: checkpoint signature domain mismatch")
    verify_dual(sig, checkpoint_signing_bytes(cp), ed_pub, ml_pub)
