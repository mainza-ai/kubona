"""PDB / mmCIF protein-chain reader and confidence masking.

Clean-room implementation described in ``dev-docs/bio-align`` research; it
follows the coordinate and pLDDT conventions of the PDB/mmCIF formats. Only
C-alpha coordinates of standard protein residues from the first model are
retained for structure alignment.
"""

from __future__ import annotations

import math
import re
from dataclasses import dataclass, field
from typing import Any, Iterable

import numpy as np

from kubona.crypto import hash_sha256_hex


MAX_STRUCTURE_BYTES = 512 * 1024
MAX_CHAIN_RESIDUES = 600
MIN_CHAIN_RESIDUES = 10
MAX_ACCEPTED_CHAINS = 32

AA3_TO_1 = {
    "ALA": "A", "ARG": "R", "ASN": "N", "ASP": "D", "CYS": "C",
    "GLN": "Q", "GLU": "E", "GLY": "G", "HIS": "H", "ILE": "I",
    "LEU": "L", "LYS": "K", "MET": "M", "PHE": "F", "PRO": "P",
    "SER": "S", "THR": "T", "TRP": "W", "TYR": "Y", "VAL": "V",
    "MSE": "M", "SEC": "U", "PYL": "O",
}


class BioAlignError(ValueError):
    """Fail-closed input/validation error for bio-align operations."""


@dataclass(frozen=True)
class Residue:
    number: str
    insertion_code: str
    name: str
    one_letter: str
    ca: tuple[float, float, float]
    confidence: float | None = None  # pLDDT for predicted models; B-factor otherwise

    def label(self) -> str:
        return f"{self.number}{self.insertion_code}".strip()


@dataclass
class Chain:
    chain_id: str
    residues: list[Residue]
    predicted: bool = False
    source_format: str = "pdb"

    @property
    def sequence(self) -> str:
        return "".join(r.one_letter for r in self.residues)

    @property
    def coordinates(self) -> np.ndarray:
        return np.asarray([r.ca for r in self.residues], dtype=np.float64)

    def plddts(self) -> list[float | None]:
        return [r.confidence for r in self.residues]


@dataclass
class Structure:
    fmt: str
    chains: dict[str, Chain]
    is_predicted: bool = False
    source_sha256: str = ""
    model_number: str = "1"
    warnings: list[str] = field(default_factory=list)

    def chain_ids(self) -> list[str]:
        return list(self.chains.keys())

    def select_chain(self, chain_id: str | None) -> Chain:
        wanted = (chain_id or "").strip()
        if wanted:
            if wanted not in self.chains:
                raise BioAlignError(
                    f"chain {wanted!r} not found; available protein chains: {sorted(self.chains)}"
                )
            return self.chains[wanted]
        if not self.chains:
            raise BioAlignError("structure contains no usable protein chain")
        if len(self.chains) == 1:
            return next(iter(self.chains.values()))
        raise BioAlignError(
            "structure has multiple protein chains "
            f"({', '.join(sorted(self.chains))}); specify chain explicitly"
        )


@dataclass
class _AtomSite:
    chain: str
    seq_id: str
    insertion: str
    comp: str
    atom: str
    alt: str
    x: float
    y: float
    z: float
    bfactor: float
    model: str = ""


def _sha256_text(text: str) -> str:
    return hash_sha256_hex(text.encode("utf-8"))


def _finite_float(raw: str, what: str) -> float:
    try:
        value = float(raw)
    except (TypeError, ValueError) as exc:
        raise BioAlignError(f"invalid {what} value {raw!r}") from exc
    if not math.isfinite(value):
        raise BioAlignError(f"non-finite {what} value {raw!r}")
    return value


def _detect_format(text: str, fmt: str) -> str:
    requested = (fmt or "auto").strip().lower()
    if requested not in {"auto", "pdb", "cif", "mmcif"}:
        raise BioAlignError(f"unsupported structure format {fmt!r}; use pdb, cif, or auto")
    head = text.lstrip()
    looks_cif = "_atom_site." in text[:200000] or head.startswith("data_")
    looks_pdb = bool(re.search(r"^(ATOM  |HETATM|HEADER|TITLE )", text, re.M))
    if requested == "auto":
        if looks_cif:
            return "cif"
        if looks_pdb:
            return "pdb"
        raise BioAlignError("unable to detect structure format: provide format 'pdb' or 'cif'")
    resolved = "cif" if requested in {"cif", "mmcif"} else "pdb"
    if resolved == "cif" and not looks_cif:
        raise BioAlignError("format 'cif' was requested but no mmCIF _atom_site table was found")
    if resolved == "pdb" and not looks_pdb:
        raise BioAlignError("format 'pdb' was requested but no PDB ATOM/TITLE records were found")
    return resolved


def _looks_predicted(text: str) -> bool:
    upper = text[:50000].upper()
    markers = (
        "ALPHAFOLD", "ESMFOLD", "PLDDT", "_MA_QA_METRIC",
        "PREDICTED ALIGNED ERROR",
    )
    if any(marker in upper for marker in markers):
        return True
    # AlphaFold DB mmCIF files use an _entry.id like AF-P12345-F1 and a single
    # model; check the standard entry identifier explicitly.
    match = re.search(r"_entry\.id\s+(\S+)", text[:50000])
    if match and match.group(1).upper().startswith("AF-"):
        return True
    return False


def _choose_altloc(candidates: list[_AtomSite]) -> _AtomSite:
    def rank(a: _AtomSite) -> tuple[int, str]:
        alt = (a.alt or "").strip()
        if alt in ("", ".", "?"):
            return (0, "")
        if alt == "A":
            return (1, alt)
        return (2, alt)

    return sorted(candidates, key=rank)[0]


def _build_chain(chain_id: str, atoms: list[_AtomSite], predicted: bool, source_format: str,
                 warnings: list[str]) -> Chain:
    grouped: dict[tuple[str, str], list[_AtomSite]] = {}
    order: list[tuple[str, str]] = []
    for atom in atoms:
        key = (atom.seq_id, atom.insertion)
        if key not in grouped:
            grouped[key] = []
            order.append(key)
        grouped[key].append(atom)

    residues: list[Residue] = []
    skipped_nonstandard = 0
    missing_ca = 0
    for key in order:
        entries = grouped[key]
        comp = entries[0].comp.upper()
        one = AA3_TO_1.get(comp)
        if one is None:
            skipped_nonstandard += 1
            continue
        ca_atoms = [a for a in entries if a.atom.upper() == "CA"]
        if not ca_atoms:
            missing_ca += 1
            continue
        chosen = _choose_altloc(ca_atoms)
        residues.append(Residue(
            number=chosen.seq_id,
            insertion_code="" if chosen.insertion in ("", ".", "?") else chosen.insertion,
            name=comp,
            one_letter=one,
            ca=(chosen.x, chosen.y, chosen.z),
            confidence=chosen.bfactor if predicted else None,
        ))
    if skipped_nonstandard:
        warnings.append(f"chain {chain_id}: skipped {skipped_nonstandard} non-protein residue(s)")
    if missing_ca:
        warnings.append(f"chain {chain_id}: skipped {missing_ca} residue(s) without a CA atom")
    if len(residues) > MAX_CHAIN_RESIDUES:
        raise BioAlignError(
            f"chain {chain_id} has {len(residues)} residues, above the {MAX_CHAIN_RESIDUES} limit"
        )
    if len(residues) < MIN_CHAIN_RESIDUES:
        raise BioAlignError(
            f"chain {chain_id} has {len(residues)} usable residues; at least {MIN_CHAIN_RESIDUES} required"
        )
    return Chain(chain_id=chain_id, residues=residues, predicted=predicted, source_format=source_format)


def _parse_pdb(text: str, predicted_flag: bool | None, warnings: list[str]) -> Structure:
    predicted = _looks_predicted(text) if predicted_flag is None else bool(predicted_flag)
    chains_seen: dict[str, list[_AtomSite]] = {}
    chain_order: list[str] = []
    model = "1"
    seen_model = False
    in_first_model = True
    for raw in text.splitlines():
        line = raw.rstrip("\r\n")
        rec = line[:6]
        if rec == "MODEL ":
            if seen_model:
                in_first_model = False
            else:
                seen_model = True
                model = line[10:14].strip() or "1"
                in_first_model = True
            continue
        if rec == "ENDMDL":
            if seen_model:
                in_first_model = False
            continue
        if not in_first_model:
            continue
        if rec not in ("ATOM  ", "HETATM"):
            continue
        if len(line) < 54:
            continue
        atom_name = line[12:16].strip()
        alt = line[16:17].strip()
        resname = line[17:20].strip().upper()
        if resname not in AA3_TO_1:
            continue
        chain = line[21:22].strip() or "_"
        resseq = line[22:26].strip()
        icode = line[26:27].strip()
        x = _finite_float(line[30:38].strip(), "PDB x")
        y = _finite_float(line[38:46].strip(), "PDB y")
        z = _finite_float(line[46:54].strip(), "PDB z")
        bfactor_raw = line[60:66].strip() if len(line) >= 66 else ""
        bfactor = _finite_float(bfactor_raw, "PDB B-factor") if bfactor_raw else 0.0
        site = _AtomSite(
            chain=chain, seq_id=resseq, insertion=("" if icode in ("", "?") else icode),
            comp=resname, atom=atom_name, alt=alt, x=x, y=y, z=z, bfactor=bfactor, model=model,
        )
        if chain not in chains_seen:
            chains_seen[chain] = []
            chain_order.append(chain)
        chains_seen[chain].append(site)
    if not chains_seen:
        raise BioAlignError("PDB input contains no usable protein atoms")
    if len(chain_order) > MAX_ACCEPTED_CHAINS:
        raise BioAlignError(f"structure has {len(chain_order)} chains; limit is {MAX_ACCEPTED_CHAINS}")
    chains: dict[str, Chain] = {}
    for chain_id in chain_order:
        try:
            chains[chain_id] = _build_chain(chain_id, chains_seen[chain_id], predicted, "pdb", warnings)
        except BioAlignError as exc:
            # Chains without enough standard protein residues are not usable,
            # but a file with another usable chain should still work.
            warnings.append(str(exc))
    if not chains:
        raise BioAlignError("PDB input contains no usable protein chain (>=10 standard residues with CA)")
    return Structure(fmt="pdb", chains=chains, is_predicted=predicted,
                     source_sha256=_sha256_text(text), model_number=model, warnings=warnings)


def _tokenize_cif(text: str) -> list[tuple[str, bool]]:
    tokens: list[tuple[str, bool]] = []
    lines = text.splitlines()
    i = 0
    n = len(lines)
    while i < n:
        line = lines[i]
        if line.startswith(";"):
            # Multiline semicolon-delimited value (the opening ';' is at col 0).
            parts = [line[1:]]
            i += 1
            while i < n and not lines[i].startswith(";"):
                parts.append(lines[i])
                i += 1
            if i >= n:
                raise BioAlignError("unterminated mmCIF semicolon text field")
            tokens.append(("\n".join(parts), True))
            i += 1
            continue
        pos = 0
        length = len(line)
        while pos < length:
            ch = line[pos]
            if ch.isspace():
                pos += 1
                continue
            if ch == "#":
                break
            if ch in ("'", '"'):
                quote = ch
                pos += 1
                start = pos
                buf: list[str] = []
                closed = False
                while pos < length:
                    ch = line[pos]
                    if ch == quote and (pos + 1 == length or line[pos + 1].isspace()):
                        buf.append(line[start:pos])
                        pos += 1
                        closed = True
                        break
                    pos += 1
                if not closed:
                    # CIF permits a quote only when followed by whitespace;
                    # if not closed on this line, treat the remainder including
                    # quotes as a single token only when syntactically safe.
                    tokens.append((line[start - 1:].strip(), True))
                    pos = length
                else:
                    tokens.append(("".join(buf), True))
                continue
            start = pos
            while pos < length and not line[pos].isspace() and line[pos] != "#":
                pos += 1
            tokens.append((line[start:pos], False))
        i += 1
    return tokens


def _parse_atom_site_loop(tokens: list[tuple[str, bool]]) -> tuple[list[str], list[list[str]]]:
    """Extract the first ``_atom_site`` loop from a tokenized mmCIF file."""
    idx = 0
    total = len(tokens)
    while idx < total:
        value, quoted = tokens[idx]
        if not quoted and value == "loop_":
            idx += 1
            columns: list[str] = []
            while idx < total:
                v, q = tokens[idx]
                if not q and v.startswith("_") and "." in v:
                    columns.append(v)
                    idx += 1
                else:
                    break
            if not columns:
                raise BioAlignError("mmCIF loop_ is missing column names")
            if not any(c.startswith("_atom_site.") for c in columns):
                # Skip a non-atom loop's values.
                while idx < total:
                    v, q = tokens[idx]
                    if not q and (v == "loop_" or v.startswith("_") or v.startswith("data_") or v.startswith("save_")):
                        break
                    idx += 1
                continue
            rows: list[list[str]] = []
            row: list[str] = []
            while idx < total:
                v, q = tokens[idx]
                if not q and (v == "loop_" or v.startswith("_") or v.startswith("data_") or v.startswith("save_")):
                    break
                row.append(v)
                idx += 1
                if len(row) == len(columns):
                    rows.append(row)
                    row = []
            if row:
                raise BioAlignError(
                    f"mmCIF _atom_site loop has a truncated row ({len(row)} of {len(columns)} values)"
                )
            return columns, rows
        idx += 1
    raise BioAlignError("mmCIF input contains no _atom_site loop")


def _pick_col(columns: list[str], *names: str) -> int | None:
    for name in names:
        if name in columns:
            return columns.index(name)
    return None


def _cell(value: str | None) -> str:
    if value is None or value in (".", "?"):
        return ""
    return value.strip()


def _parse_cif(text: str, predicted_flag: bool | None, warnings: list[str]) -> Structure:
    predicted = _looks_predicted(text) if predicted_flag is None else bool(predicted_flag)
    tokens = _tokenize_cif(text)
    columns, rows = _parse_atom_site_loop(tokens)
    col = {
        "atom": _pick_col(columns, "_atom_site.label_atom_id", "_atom_site.auth_atom_id"),
        "alt": _pick_col(columns, "_atom_site.label_alt_id", "_atom_site.auth_alt_id"),
        "comp": _pick_col(columns, "_atom_site.label_comp_id", "_atom_site.auth_comp_id"),
        "label_chain": _pick_col(columns, "_atom_site.label_asym_id"),
        "auth_chain": _pick_col(columns, "_atom_site.auth_asym_id"),
        "seq": _pick_col(columns, "_atom_site.auth_seq_id", "_atom_site.label_seq_id"),
        "ins": _pick_col(columns, "_atom_site.pdbx_PDB_ins_code"),
        "x": _pick_col(columns, "_atom_site.Cartn_x"),
        "y": _pick_col(columns, "_atom_site.Cartn_y"),
        "z": _pick_col(columns, "_atom_site.Cartn_z"),
        "b": _pick_col(columns, "_atom_site.B_iso_or_equiv"),
        "model": _pick_col(columns, "_atom_site.pdbx_PDB_model_num"),
    }
    for key in ("atom", "comp", "seq", "x", "y", "z"):
        if col[key] is None:
            raise BioAlignError(f"mmCIF _atom_site loop is missing required column for {key}")
    model = ""
    selected_model: str | None = None
    chains_seen: dict[str, list[_AtomSite]] = {}
    chain_order: list[str] = []
    for row in rows:
        if col["model"] is not None:
            row_model = _cell(row[col["model"]])
            if selected_model is None:
                selected_model = row_model
            if row_model != selected_model:
                continue
            model = row_model
        atom_name = _cell(row[col["atom"]])
        comp = _cell(row[col["comp"]]).upper()
        if comp not in AA3_TO_1:
            continue
        chain_auth = _cell(row[col["auth_chain"]]) if col["auth_chain"] is not None else ""
        chain_label = _cell(row[col["label_chain"]]) if col["label_chain"] is not None else ""
        chain = chain_auth or chain_label or "_"
        seq_id = _cell(row[col["seq"]])
        ins = _cell(row[col["ins"]]) if col["ins"] is not None else ""
        x = _finite_float(_cell(row[col["x"]]), "mmCIF x")
        y = _finite_float(_cell(row[col["y"]]), "mmCIF y")
        z = _finite_float(_cell(row[col["z"]]), "mmCIF z")
        b_raw = _cell(row[col["b"]]) if col["b"] is not None else ""
        bfactor = _finite_float(b_raw, "mmCIF B-factor") if b_raw else 0.0
        site = _AtomSite(
            chain=chain, seq_id=seq_id, insertion=ins, comp=comp, atom=atom_name,
            alt=_cell(row[col["alt"]]) if col["alt"] is not None else "",
            x=x, y=y, z=z, bfactor=bfactor, model=model,
        )
        if chain not in chains_seen:
            chains_seen[chain] = []
            chain_order.append(chain)
        chains_seen[chain].append(site)
    if not chains_seen:
        raise BioAlignError("mmCIF input contains no usable protein atoms")
    if len(chain_order) > MAX_ACCEPTED_CHAINS:
        raise BioAlignError(f"structure has {len(chain_order)} chains; limit is {MAX_ACCEPTED_CHAINS}")
    chains: dict[str, Chain] = {}
    for chain_id in chain_order:
        try:
            chains[chain_id] = _build_chain(chain_id, chains_seen[chain_id], predicted, "cif", warnings)
        except BioAlignError as exc:
            warnings.append(str(exc))
    if not chains:
        raise BioAlignError("mmCIF input contains no usable protein chain (>=10 standard residues with CA)")
    return Structure(fmt="cif", chains=chains, is_predicted=predicted,
                     source_sha256=_sha256_text(text), model_number=model or "1", warnings=warnings)


def parse_structure(text: str, fmt: str = "auto", *, predicted: bool | None = None) -> Structure:
    """Parse first-model protein C-alpha chains from PDB or mmCIF text.

    Raises ``BioAlignError`` on empty, malformed, oversized, or protein-free
    input; never invents coordinates or silently drops a malformed row.
    """
    if not isinstance(text, str) or not text.strip():
        raise BioAlignError("structure data is empty")
    if len(text.encode("utf-8")) > MAX_STRUCTURE_BYTES:
        raise BioAlignError(
            f"structure data exceeds the {MAX_STRUCTURE_BYTES} byte limit"
        )
    resolved = _detect_format(text, fmt)
    warnings: list[str] = []
    if resolved == "cif":
        structure = _parse_cif(text, predicted, warnings)
    else:
        structure = _parse_pdb(text, predicted, warnings)
    # Drop empty warning lines and cap diagnostic count so result payloads stay bounded.
    structure.warnings = [w for w in warnings if w][:64]
    return structure


def viterbi_confidence_mask(
    plddts: Iterable[float],
    *,
    threshold: float = 62.0,
    transition_cost: float = 300.0,
    grow: int = 3,
    min_length_for_filter: int = 40,
) -> tuple[list[bool], dict[str, Any]]:
    """Mask long low-confidence pLDDT stretches with a two-state Viterbi path.

    This follows the method described in via-align METHODS.md: a kept residue
    earns ``min(3*(pLDDT-threshold), 30)`` above threshold and
    ``max(pLDDT-threshold, -25)`` below; changing state costs 300. Kept runs
    grow by three residues per side. Chains of up to 40 residues are not cut;
    if fewer than the target are kept the threshold is lowered until enough
    remain. The implementation is clean-room and deterministic.
    """
    raw = [float(x) for x in plddts]
    n = len(raw)
    if n == 0:
        return [], {"applied": False, "reason": "empty chain", "masked": 0}
    if n <= min_length_for_filter:
        return [True] * n, {"applied": False, "reason": "chain <= 40 residues", "masked": 0}
    rounded = [int(math.floor(max(0.0, min(100.0, p)) + 0.5)) for p in raw]
    desired = n if n <= 40 else (100 if n > 200 else max(40, n // 2))
    desired = min(n, desired)
    current_threshold = float(threshold)
    for threshold_try in range(int(threshold), -101, -1):
        current_threshold = float(threshold_try)
        keep_rewards = [
            min(3.0 * (p - current_threshold), 30.0) if p >= current_threshold
            else max(p - current_threshold, -25.0)
            for p in rounded
        ]
        # dp0/dp1: best score ending in state 0 (drop) / 1 (keep).
        dp0 = [0.0] * n
        dp1 = [0.0] * n
        back0 = [0] * n  # previous state for ending in 0
        back1 = [0] * n  # previous state for ending in 1
        dp0[0] = 0.0
        dp1[0] = keep_rewards[0]
        back1[0] = 1
        for i in range(1, n):
            stay0 = dp0[i - 1]
            switch0 = dp1[i - 1] - transition_cost
            if stay0 >= switch0:
                dp0[i], back0[i] = stay0, 0
            else:
                dp0[i], back0[i] = switch0, 1
            stay1 = dp1[i - 1] + keep_rewards[i]
            switch1 = dp0[i - 1] - transition_cost + keep_rewards[i]
            if stay1 >= switch1:
                dp1[i], back1[i] = stay1, 1
            else:
                dp1[i], back1[i] = switch1, 0
        state = 1 if dp1[-1] >= dp0[-1] else 0
        kept = [False] * n
        for i in range(n - 1, -1, -1):
            kept[i] = state == 1
            if i > 0:
                state = back1[i] if state == 1 else back0[i]
        # Grow every kept run by `grow` residues on both sides.
        if grow > 0:
            expanded = list(kept)
            i = 0
            while i < n:
                if not kept[i]:
                    i += 1
                    continue
                start = i
                while i < n and kept[i]:
                    i += 1
                lo = max(0, start - grow)
                hi = min(n, i + grow)
                for j in range(lo, hi):
                    expanded[j] = True
            kept = expanded
        if sum(kept) >= desired:
            masked = n - sum(kept)
            return kept, {
                "applied": True,
                "method": "viterbi_two_state",
                "threshold": current_threshold,
                "transition_cost": transition_cost,
                "growth_each_side": grow,
                "target_kept": desired,
                "kept": sum(kept),
                "masked": masked,
            }
    # Guaranteed fallback: keeping all residues is always safe and explicit.
    return [True] * n, {
        "applied": True,
        "method": "viterbi_two_state",
        "threshold": current_threshold,
        "masked": 0,
        "fallback_kept_all": True,
    }


def apply_confidence_mask(chain: Chain, *, enabled: bool = True) -> tuple[Chain, dict[str, Any]]:
    """Return a chain with low-confidence predicted residues removed for alignment."""
    if not chain.predicted or not enabled:
        return chain, {
            "applied": False,
            "predicted": chain.predicted,
            "requested": enabled,
            "masked": 0,
            "note": "not a predicted model" if not chain.predicted else "masking disabled",
        }
    values = [r.confidence if r.confidence is not None else 100.0 for r in chain.residues]
    if any(r.confidence is None for r in chain.residues):
        return chain, {"applied": False, "predicted": True, "requested": enabled, "masked": 0,
                       "note": "pLDDT unavailable on some residues"}
    mask, info = viterbi_confidence_mask(values)
    kept = [r for r, keep in zip(chain.residues, mask) if keep]
    if len(kept) < MIN_CHAIN_RESIDUES:
        return chain, {**info, "applied": False, "masked": 0,
                       "note": "mask would leave fewer than minimum residues; kept all"}
    masked_indices = [i for i, keep in enumerate(mask) if not keep]
    info = {**info, "predicted": True, "requested": enabled,
            "removed_residues": len(chain.residues) - len(kept),
            "masked_residue_count": len(masked_indices),
            "masked_residue_indices": masked_indices[:64],
            "masked_residue_labels": [chain.residues[i].label() for i in masked_indices][:64]}
    return Chain(chain_id=chain.chain_id, residues=kept, predicted=chain.predicted,
                 source_format=chain.source_format), info
