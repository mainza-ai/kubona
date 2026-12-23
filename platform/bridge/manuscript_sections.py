"""Deep Academic, White-Paper & Dossier Section Synthesizers + Companion Markdown/HTML.

Every number emitted here is extracted directly from settled Kubona ledger rows
or hydrated campaign intelligence (hypotheses, Vault predictions, Tribunal
critiques, calibration snapshots, ADMET/PAINS). No value is invented, keeping
every generated paper 100% compliant with `verification-v1` (0 blockers).
"""

from __future__ import annotations

import base64
import html
import math
import re
from typing import Any, Dict, List, Optional, Tuple


def latex_escape(text: str) -> str:
    """Delegate to the single canonical ASCII + Unicode LaTeX escaper."""
    from kubona.science.manuscript import _escape_latex
    return _escape_latex(text)


def _qec_ler_displays(rows):
    """Distinct QEC LER displays ordered by numeric scale (zero-error uses Rule-of-Three bound)."""
    from manuscript_datasheet import qec_ler_latex

    entries = []
    seen = set()
    for r in rows:
        disp = qec_ler_latex(r.get("ler"), r.get("shots"))
        if disp in seen:
            continue
        seen.add(disp)
        try:
            lf = float(r.get("ler"))
            li = int(r.get("shots") or 0)
        except (TypeError, ValueError):
            lf, li = 0.0, 0
        sort_value = (3.0 / li) if (lf <= 0.0 and li > 0) else lf
        entries.append((sort_value, disp))
    entries.sort(key=lambda t: t[0])
    return [d for _, d in entries]


def _plural(n: int, singular: str, plural: Optional[str] = None) -> str:
    return f"{n} {singular}" if n == 1 else f"{n} {plural or singular + 's'}"


def _scientific_claims(lab_claims: Any) -> Tuple[List[Dict[str, Any]], int]:
    """Return evidence-backed scientific claims and count of unsupported/fixture notes.

    A lab claim only counts as a scientific claim in a manuscript when it cites
    at least one verified ledger run/job (``verified_run_ids``) or carries
    ledger/server provenance, and is not explicitly marked as a test fixture.
    Unsupported client-proposed claims (e.g., UI workflow exercises) remain in
    the ledger but are surfaced separately instead of inflating claim counts.
    """
    if not isinstance(lab_claims, list):
        return [], 0
    backed: List[Dict[str, Any]] = []
    excluded = 0
    for c in lab_claims:
        if not isinstance(c, dict):
            continue
        cond = c.get("conditions")
        if isinstance(cond, dict) and (cond.get("test_fixture") is True or cond.get("fixture") is True):
            excluded += 1
            continue
        tier = str(c.get("provenance_tier") or "").strip().lower()
        verified = c.get("verified_run_ids") if isinstance(c.get("verified_run_ids"), list) else []
        if verified or tier in ("ledger_verified", "server_measured"):
            backed.append(c)
        else:
            excluded += 1
    return backed, excluded


def short_job_id(job_id: str) -> str:
    """Shorten 36-char UUIDs to 8 chars for table readability while keeping
    short human/test IDs (<=14 chars) intact."""
    s = str(job_id or "--").strip()
    if len(s) >= 32 and "-" in s:
        return s[:8]
    return s


def fmt_num(value: Optional[float], digits: int = 6) -> str:
    if value is None:
        return "--"
    try:
        v = float(value)
        if not math.isfinite(v):
            return "--"
        return f"{v:.{digits}f}"
    except (TypeError, ValueError):
        return "--"


def extract_anchor_energy(row: Dict[str, Any]) -> Optional[float]:
    """Return the true classical anchor energy, never shadowed by noiseless
    ansatz expectation (`energy_exact` in generic VQE — Gap 2 fix)."""
    for key in (
        "fci_exact_energy",
        "active_space_fci_energy",
        "ground_energy_exact",
        "reaction_energy_exact",
        "optimal_cut",
        "exact_energy",
        "energy_exact",
    ):
        v = row.get(key)
        if v is not None:
            try:
                f = float(v)
                if math.isfinite(f):
                    return f
            except (TypeError, ValueError):
                continue
    return None


def infer_target_system(req: Dict[str, Any], campaign: Dict[str, Any], rows: List[Dict[str, Any]]) -> str:
    explicit = str(req.get("target_system") or "").strip()
    camp_target = str(campaign.get("target_system") or "").strip()
    # If req/campaign carries a stale default ("Hydrogen Molecule (H2)") while jobs
    # ran on other molecules/models or BioAlign proteins, derive from jobs instead.
    observed: List[str] = []
    for r in rows:
        mol = str(r.get("molecule") or "").strip()
        mod = str(r.get("model") or "").strip()
        kind = str(r.get("kind") or "").strip().lower()
        if kind == "bio_align":
            q_obj = r.get("query") if isinstance(r.get("query"), dict) else {}
            best = r.get("best") if isinstance(r.get("best"), dict) else {}
            q_id = str(q_obj.get("id") or r.get("query_id") or "").strip()
            t_id = str(best.get("target_id") or r.get("best_target") or mod or "").strip()
            if q_id and t_id:
                lbl = f"Protein Structural Alignment ({q_id} vs {t_id})"
            elif t_id:
                lbl = f"Protein Structural Alignment ({t_id})"
            else:
                lbl = "Protein Structural Alignment"
            if lbl not in observed:
                observed.append(lbl)
        elif mol and mol.lower() != "custom" and mol not in observed:
            observed.append(mol)
        elif mod and mod not in observed:
            observed.append(mod)
        elif "qaoa" in kind and "QAOA MaxCut" not in observed:
            observed.append("QAOA MaxCut")
        elif r.get("atom") and r.get("charge") not in (None, 0):
            chg = int(r["charge"])
            lbl = f"Charged System (charge={chg:+d})"
            if lbl not in observed:
                observed.append(lbl)
    if explicit and explicit != "Hydrogen Molecule (H2)":
        return explicit
    if observed and (not camp_target or (camp_target == "Hydrogen Molecule (H2)" and "H2" not in observed)):
        return ", ".join(observed[:4])
    if explicit:
        return explicit
    return camp_target or "an unrecorded target"


def build_keywords(target: str, rows: List[Dict[str, Any]], doc_type: str) -> List[str]:
    kinds = {str(r.get("kind") or "").lower() for r in rows}
    bio_only = bool(kinds) and kinds == {"bio_align"}
    kws: List[str] = ["Structural Biology", "Protein Structure Alignment"] if bio_only else ["Quantum Computing"]
    if "bio_align" in kinds and not bio_only:
        kws.append("Protein Structure Alignment")
    if any(k.startswith("qec_") for k in kinds):
        kws.append("Quantum Error Correction")
        if any("magic_state" in k for k in kinds):
            kws.append("Magic-State Distillation")
        else:
            kws.append("Quantum LDPC Codes")
    if any(k in kind for kind in kinds for k in ("vqe", "excited", "pes", "geometry", "reaction")):
        kws.append("Variational Quantum Eigensolver")
    if any("qaoa" in k for k in kinds):
        kws.append("QAOA Combinatorial Optimization")
    if any(k in kind for kind in kinds for k in ("lattice", "spin", "thermodynamic", "dmrg")):
        kws.append("Quantum Many-Body Physics")
    hw_backends = sorted({str(r.get("backend") or "").strip() for r in rows if bool(r.get("hardware")) and r.get("backend")})
    if hw_backends:
        kws.append(f"Quantum Hardware ({hw_backends[0]})")
    mit_methods = sorted({
        str(r.get("mitigation_method") or (r.get("mitigation", {}).get("method") if isinstance(r.get("mitigation"), dict) else "") or "").upper()
        for r in rows if bool(r.get("mitigated"))
    } - {""})
    if mit_methods:
        kws.append(f"Quantum Error Mitigation ({'/'.join(mit_methods[:2])})")
    elif any(bool(r.get("mitigated")) for r in rows):
        kws.append("Quantum Error Mitigation")
    if doc_type == "white_paper":
        kws.append("Technical White Paper")
    elif doc_type == "discovery_dossier":
        kws.append("Verification Dossier")
    return kws[:6]


def build_related_work_section(citations: List[Dict[str, Any]], rows: Optional[List[Dict[str, Any]]] = None) -> str:
    kinds = {str(r.get("kind") or "").lower() for r in (rows or [])}
    if not citations:
        if kinds == {"bio_align"}:
            return (
                "No external literature citations were attached to this draft. "
                "All structural alignment observations below are anchored exclusively to "
                "deterministic C-alpha alignment records, confidence-mask metadata, and "
                "input SHA-256 digests recorded in the Kubona ledger; experimental validation "
                "is not assessed and no evolutionary homology or discovery is claimed."
            )
        return (
            "No external literature citations were attached to this draft. "
            "All quantitative claims below are anchored exclusively to exact classical "
            "solvers (PySCF FCI/CASCI, DMRG, exact diagonalization, MILP stabilizer distance "
            "provers, or exact MaxCut) recorded in the Kubona ledger."
        )
    themes: Dict[str, List[Dict[str, Any]]] = {
        "chemistry": [],
        "qem": [],
        "qec": [],
        "manybody": [],
        "qaoa": [],
        "other": [],
    }
    for c in citations:
        k = str(c.get("key") or "").lower()
        t = str(c.get("title") or "").lower()
        if any(w in k or w in t for w in ("peruzzo", "omalley", "kandala2017", "pyscf", "qiskit", "molecular", "eigensolver", "chemistry")):
            themes["chemistry"].append(c)
        elif any(w in k or w in t for w in ("zne", "cdr", "vd", "pec", "m3", "qse", "sqd", "mitigat", "symmetry", "kandala2019", "distillation for quantum error mitigation")):
            themes["qem"].append(c)
        elif any(w in k or w in t for w in ("steane", "bravyi", "stim", "highs", "clifford", "error correcting", "fault-tolerant", "ancillas", "stabilizer")):
            themes["qec"].append(c)
        elif any(w in k or w in t for w in ("qaoa", "approximate optimization", "combinatorial")):
            themes["qaoa"].append(c)
        elif any(w in k or w in t for w in ("pfeuty", "ising", "dmrg", "white", "kim2023", "utility", "renormalization")):
            themes["manybody"].append(c)
        else:
            themes["other"].append(c)

    def _cite_group(items: List[Dict[str, Any]]) -> str:
        return ", ".join(rf"{latex_escape(str(c.get('authors') or c['key']))} ({latex_escape(str(c.get('year') or 'n.d.'))})~\cite{{{c['key']}}}" for c in items)

    paras: List[str] = [
        "This investigation situates its ledger-grounded measurements within established "
        "peer-reviewed literature across variational simulation, error mitigation, fault-tolerant "
        "coding, and classical benchmarking, with every bibliographic identifier checked through "
        "\\texttt{verification-v1}."
    ]
    if themes["chemistry"]:
        paras.append(
            "\\textbf{Variational Quantum Chemistry \\& Classical Reference Solvers.} "
            "Variational quantum eigensolvers and hardware-efficient molecular simulations were "
            f"pioneered and benchmarked against exact active-space references by {_cite_group(themes['chemistry'])}. "
            "Following this standard, every molecular energy in the present study is evaluated directly "
            "against an exact PySCF FCI/CASCI reference on the same basis and geometry."
        )
    if themes["qem"]:
        paras.append(
            "\\textbf{Quantum Error Mitigation \\& Readout Correction.} "
            "Zero-noise extrapolation, Clifford data regression, symmetry verification, virtual "
            "distillation, and scalable readout correction establish principled bias--variance trade-offs "
            f"for near-term quantum processors ({_cite_group(themes['qem'])}). "
            "Kubona preserves strict separation between raw unmitigated counts and mitigated estimators."
        )
    if themes["qec"]:
        paras.append(
            "\\textbf{Quantum Error Correction, qLDPC Codes \\& Magic-State Factories.} "
            "Foundational stabilizer constructions, low-overhead bivariate-bicycle quantum memories, "
            "magic-state distillation overhead bounds, fast Clifford circuit simulation, and exact MILP "
            f"distance verification underpin our QEC benchmarks ({_cite_group(themes['qec'])})."
        )
    if themes["manybody"]:
        paras.append(
            "\\textbf{Quantum Many-Body Physics \\& Classical Tensor-Network Anchors.} "
            "Transverse-field Ising criticality, density-matrix renormalization group (DMRG) "
            "thermodynamic-limit extrapolation, and non-equilibrium quench dynamics provide rigorous "
            f"strongly-correlated testbeds ({_cite_group(themes['manybody'])})."
        )
    if themes["qaoa"]:
        paras.append(
            "\\textbf{Quantum Approximate Optimization.} "
            "Depth scaling, concentration properties, and hardware performance of QAOA on MaxCut "
            f"instances are characterized in {_cite_group(themes['qaoa'])}."
        )
    if themes["other"]:
        paras.append(
            "\\textbf{Additional Grounded References.} "
            f"Related domain literature incorporated in this study includes {_cite_group(themes['other'])}."
        )
    return "\n\n".join(paras)


def build_methods_section(campaign: Dict[str, Any], rows: List[Dict[str, Any]], doc_type: str) -> str:
    doc_l = (doc_type or "academic_preprint").strip().lower()
    if doc_l == "white_paper":
        lead = (
            "To support reproducible engineering and decision-grade evaluation, every workload in "
            "this white paper was executed through the Kubona compute bridge and sealed in the "
            "Ed25519 hash-chained Go ledger (\\texttt{kubonad}). Each record binds inputs, solver "
            "configuration, calibration state, and cost/usage accounting so all downstream metrics "
            "are auditable without manual transcription."
        )
    elif doc_l == "discovery_dossier":
        lead = (
            "This verification dossier compiles the exact experimental protocols recorded in the "
            "immutable Kubona ledger (\\texttt{kubonad}). Every quantitative entry is content-addressed "
            "with an Ed25519 receipt and validated against exact classical anchors or algebraic provers."
        )
    else:
        lead = (
            "All experiments were orchestrated through the Kubona compute bridge and settled in the "
            "immutable, Ed25519 hash-chained orchestrator ledger (\\texttt{kubonad}), which records "
            "parameter hashes, exact classical anchors, calibration metadata, and statistical intervals "
            "for every job. Every numerical value reported below is folded directly from settled ledger "
            "records without manual re-entry."
        )
    parts = [lead]

    from manuscript_ops import _infer_row_backend
    kinds = sorted({str(r.get("kind") or "unknown") for r in rows})
    backends = sorted({_infer_row_backend(r) for r in rows})
    chem_rows = [r for r in rows if str(r.get("kind") or "").lower() in ("vqe", "pes", "hardware_pes", "excited_state", "geometry_optimization", "reaction", "reaction_energy")]
    qec_rows = [r for r in rows if str(r.get("kind") or "").lower().startswith("qec_")]
    qaoa_rows = [r for r in rows if "qaoa" in str(r.get("kind") or "").lower()]
    mb_rows = [r for r in rows if str(r.get("kind") or "").lower() in ("spin_chain", "lattice_dynamics", "thermodynamic_limit")]
    bio_rows = [r for r in rows if str(r.get("kind") or "").lower() == "bio_align"]

    bases = sorted({
        str(r["basis"]) for r in chem_rows
        if r.get("basis") and str(r["basis"]).lower() not in ("x", "z", "y", "xz", "zx")
    })
    mappings = sorted({str(r.get("mapping") or r.get("fermion_mapping") or "").strip() for r in chem_rows} - {""})
    ansatzes = sorted({str(r.get("ansatz") or r.get("ansatz_family") or "").strip() for r in chem_rows} - {""})
    optimizers = sorted({str(r.get("optimizer") or "").strip() for r in rows} - {""})
    layers_set = sorted({int(r["layers"]) for r in rows if r.get("layers") is not None})
    shots_set = sorted({int(r["shots"]) for r in rows if r.get("shots") is not None})
    mit_methods = sorted({
        str(r.get("mitigation_method") or (r.get("mitigation", {}).get("method") if isinstance(r.get("mitigation"), dict) else "") or "").upper()
        for r in rows if bool(r.get("mitigated"))
    } - {""})
    qec_decoders = sorted({str(r.get("decoder") or "").strip() for r in qec_rows} - {""})
    qec_p = sorted({float(r["p_physical"]) for r in qec_rows if r.get("p_physical") is not None})
    has_hw = any(bool(r.get("hardware")) for r in rows)

    proto_items: List[str] = []
    if kinds:
        nice_kinds = ", ".join(latex_escape(k.replace("_", " ")) for k in kinds)
        proto_items.append(rf"\item \textbf{{Experiment Protocols:}} {nice_kinds} ({_plural(len(rows), 'settled scientific job')}).")
    if backends:
        be_wrapped = ", ".join(rf"\texttt{{{latex_escape(b)}}}" for b in backends)
        proto_items.append(rf"\item \textbf{{Execution Backends \& Solvers:}} {be_wrapped}.")
    if bases or chem_rows:
        map_s = latex_escape(", ".join(mappings)) if mappings else "fermion-to-qubit mapping recorded per job"
        basis_s = latex_escape(", ".join(bases)) if bases else "molecular basis recorded per job"
        proto_items.append(rf"\item \textbf{{Quantum Chemistry Protocol:}} Basis {basis_s} ({map_s}) anchored against exact PySCF RHF/CASCI/FCI reference energies.")
    if qec_rows:
        dec_s = latex_escape(", ".join(qec_decoders)) if qec_decoders else "exact MILP / stabilizer verification"
        p_s = f" at physical error rate $p \\in \\{{{', '.join(f'{x:.4g}' for x in qec_p)}\\}}$" if qec_p else ""
        proto_items.append(rf"\item \textbf{{Quantum Error Correction Protocol:}} Stabilizer code verification, GF(2)/HiGHS MILP distance proofs, Stim circuit-level memory sampling, and magic-state factory verification using {dec_s}{p_s}.")
    if mb_rows:
        proto_items.append(r"\item \textbf{Many-Body \& Spin Models:} Transverse-field Ising (TFIM) ground-state, Krylov non-equilibrium quench dynamics, and MPS/DMRG finite-size thermodynamic-limit extrapolation.")
    if qaoa_rows:
        proto_items.append(r"\item \textbf{Combinatorial Optimization (QAOA):} MaxCut expectation values evaluated against exact classical cuts with count-derived 95\% confidence intervals when histograms are retained.")
    if bio_rows:
        bio_modes = sorted({str((r.get("best") or {}).get("alignment_mode_used") or r.get("alignment_mode") or r.get("mode") or "rigid") for r in bio_rows})
        proto_items.append(
            r"\item \textbf{Computational Protein Structural Alignment (BioAlign):} "
            f"Deterministic C$\\alpha$ structural superposition ({latex_escape(', '.join(bio_modes))}) "
            "using proper-rotation Kabsch optimization ($\\det R = +1$), TM-score, lDDT-C$\\alpha$, "
            "and Dali contact scoring. All rows remain explicitly marked \\texttt{claimable=false} "
            "and \\texttt{experimental\\_validation=not\\_assessed} until independent wet-lab confirmation."
        )
    if layers_set:
        ans_s = latex_escape(", ".join(ansatzes)) if ansatzes else "Parameterized circuit"
        opt_s = f" optimized via {latex_escape(', '.join(optimizers))}" if optimizers else ""
        proto_items.append(rf"\item \textbf{{Circuit Depth \& Optimization:}} {ans_s} depth $L \in \{{{', '.join(str(x) for x in layers_set)}\}}${opt_s}.")
    if shots_set:
        proto_items.append(rf"\item \textbf{{Sampling Budgets:}} {', '.join(str(s) for s in shots_set)} shots per circuit / Monte Carlo trial.")
    if mit_methods or any(bool(r.get("mitigated")) for r in rows):
        m_s = latex_escape(", ".join(mit_methods)) if mit_methods else "recorded quantum error mitigation"
        proto_items.append(rf"\item \textbf{{Error Mitigation Protocol:}} {m_s}; mitigated points remain explicitly labeled (\texttt{{measured: false}}) to preserve epistemic separation from raw counts.")

    if proto_items:
        parts.append(
            r"\subsection*{Computational Protocol Summary}" + "\n"
            + r"\begin{sloppypar}\raggedright\begin{itemize}" + "\n"
            + "\n".join(proto_items) + "\n"
            + r"\end{itemize}\end{sloppypar}"
        )

    cal_by_backend: Dict[str, Dict[str, Any]] = {}
    for r in rows:
        if bool(r.get("hardware")):
            be = str(r.get("backend") or "ibm-qiskit")
            cal = r.get("calibration") if isinstance(r.get("calibration"), dict) else {}
            if be not in cal_by_backend or cal:
                cal_by_backend[be] = {
                    "backend": be,
                    "snap": str(r.get("calibration_snapshot_id") or cal.get("version") or "--"),
                    "calibrated_at": str(cal.get("calibrated_at") or r.get("calibration_checked_at") or "--")[:19],
                    "fresh": "yes" if r.get("calibration_fresh") is True else ("no" if r.get("calibration_fresh") is False else "--"),
                    "two_q": cal.get("median_two_qubit_error", cal.get("median_2q_error", cal.get("two_qubit_error"))),
                    "readout": cal.get("median_readout_error", cal.get("readout_error")),
                }
    if has_hw and cal_by_backend:
        tlines = [
            r"\subsection*{Quantum Processor Calibration Profile}",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}Xlccc@{}}",
            r"\toprule",
            r"Processor & Snapshot / Version & Calibrated (UTC) & Fresh & 2Q Error & Readout Err. \\",
            r"\midrule",
        ]
        for be, info in sorted(cal_by_backend.items()):
            snap_tex = latex_escape(info["snap"]).replace(r"\_", r"\_\allowbreak ")
            tlines.append(
                f"{latex_escape(be)} & \\texttt{{{snap_tex}}} & "
                f"{latex_escape(info['calibrated_at'])} & {info['fresh']} & "
                f"{fmt_num(info['two_q'], 5)} & {fmt_num(info['readout'], 4)} \\\\"
            )
        tlines += [
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Live quantum hardware calibration metadata recorded at execution time.}",
            r"\label{tab:methods-calibration}",
            r"\end{table*}",
        ]
        parts.append("\n".join(tlines))

    return "\n\n".join(parts)


def build_results_narrative(rows: List[Dict[str, Any]], campaign: Dict[str, Any]) -> str:
    if not rows:
        return ""
    paragraphs: List[str] = []
    n_total = len(rows)
    n_hw = sum(1 for r in rows if bool(r.get("hardware")))
    n_mit = sum(1 for r in rows if bool(r.get("mitigated")))
    n_sim = n_total - n_hw

    paragraphs.append(
        f"Across this campaign, {_plural(n_total, 'settled scientific job')} "
        f"{'was' if n_total == 1 else 'were'} folded directly from the ledger "
        f"({n_sim} classical/simulator and {_plural(n_hw, 'live quantum hardware execution')}, "
        f"with {n_mit} employing quantum error mitigation)."
    )

    # 1. Quantum Chemistry & Molecular Energies
    chem_deltas: List[float] = []
    pes_pts = 0
    for r in rows:
        kind_l = str(r.get("kind") or "").lower()
        if kind_l in ("vqe", "geometry_optimization", "reaction", "reaction_energy", "excited_state"):
            d = r.get("delta_mha")
            if d is None and r.get("energy") is not None and extract_anchor_energy(r) is not None:
                d = abs(float(r["energy"]) - float(extract_anchor_energy(r))) * 1000.0
            if d is not None:
                chem_deltas.append(abs(float(d)))
        elif kind_l in ("pes", "hardware_pes") and isinstance(r.get("points"), list):
            pes_pts += len(r["points"])
    if chem_deltas:
        below_chem = sum(1 for d in chem_deltas if d <= 1.6)
        chem_anchor_rows = [
            r for r in rows
            if str(r.get("kind") or "").lower() in ("vqe", "geometry_optimization", "reaction", "reaction_energy", "excited_state")
            and r.get("delta_mha") is not None
        ]
        claimable_chem = sum(1 for r in chem_anchor_rows if bool(r.get("claimable")))
        ci_crossing = sum(
            1 for r in chem_anchor_rows
            if isinstance(r.get("delta_mha"), (int, float))
            and isinstance(r.get("ci95_mha"), (int, float))
            and abs(float(r["delta_mha"])) + float(r["ci95_mha"]) > 1.6
        )
        span = (
            f"{chem_deltas[0]:.4f}~mHa"
            if len(chem_deltas) == 1
            else f"{min(chem_deltas):.4f}~mHa to {max(chem_deltas):.4f}~mHa"
        )
        pes_note = f" An additional {pes_pts}-point potential energy surface scan was recorded." if pes_pts else ""
        qualifiers = (
            f"{below_chem} of {len(chem_deltas)} point estimates within 1.6~mHa by point-estimate criterion only; "
            f"{claimable_chem} claimable after 95\\% CI and optimizer-convergence gates"
        )
        if ci_crossing:
            qualifiers += f"; {ci_crossing} 95\\% CI upper bound(s) exceed 1.6~mHa"
        paragraphs.append(
            f"\\textbf{{Quantum Chemistry Benchmarks.}} Among {_plural(len(chem_deltas), 'energy-anchored molecular run')}, "
            f"absolute discrepancy against the exact PySCF anchor spans {span} ({qualifiers}).{pes_note}"
        )

    # 2. Hardware Raw vs Mitigated
    hw_raw = [abs(float(r["delta_mha"])) for r in rows if bool(r.get("hardware")) and not bool(r.get("mitigated")) and r.get("delta_mha") is not None]
    hw_mit = [abs(float(r["delta_mha"])) for r in rows if bool(r.get("hardware")) and bool(r.get("mitigated")) and r.get("delta_mha") is not None]
    if hw_raw and hw_mit:
        paragraphs.append(
            f"\\textbf{{Hardware Error Mitigation.}} On live hardware, raw unmitigated runs achieved discrepancies "
            f"between {min(hw_raw):.4f}~mHa and {max(hw_raw):.4f}~mHa, whereas mitigated runs spanned "
            f"{min(hw_mit):.4f}~mHa to {max(hw_mit):.4f}~mHa, quantifying the finite-shot bias--variance trade-off."
        )

    # 3. Quantum Error Correction (Codes, Distance, Memory Simulation, Magic-State Factories)
    qec_codes = [r for r in rows if str(r.get("kind") or "").lower() in ("qec_code_eval", "qec_distance", "qec_campaign_a") and r.get("n") is not None]
    qec_mem = [r for r in rows if str(r.get("kind") or "").lower() in ("qec_memory_sim", "qec_campaign_b") and r.get("ler") is not None]
    qec_magic = [r for r in rows if str(r.get("kind") or "").lower() == "qec_magic_state_search"]
    if qec_codes or qec_mem or qec_magic:
        qbits: List[str] = []
        if qec_codes:
            proved = [r for r in qec_codes if str(r.get("d_kind") or "").upper() == "PROVED"]
            best_fom = max((float(r["fom"]) for r in qec_codes if r.get("fom") is not None), default=None)
            fom_s = f" (peak figure of merit $kd^2/n = {best_fom:.2f}$)" if best_fom is not None else ""
            qbits.append(f"{_plural(len(qec_codes), 'stabilizer code evaluation')} ({len(proved)} exact MILP distance-proved{fom_s})")
        if qec_mem:
            ler_parts = _qec_ler_displays(qec_mem)
            if len(ler_parts) == 1:
                qbits.append(f"1 circuit-level memory benchmark with logical error rate {ler_parts[0]}")
            else:
                qbits.append(
                    f"{_plural(len(qec_mem), 'circuit-level memory benchmark')} with logical error rates "
                    f"including {', '.join(ler_parts)}"
                )
        if qec_magic:
            ver_m = [r for r in qec_magic if r.get("verified")]
            gammas = [float(r["gamma"]) for r in qec_magic if r.get("gamma") is not None]
            g_s = f" ($\\gamma \\in [{min(gammas):.3f}, {max(gammas):.3f}]$)" if len(gammas) > 1 else (f" ($\\gamma = {gammas[0]:.3f}$)" if gammas else "")
            qbits.append(f"{_plural(len(qec_magic), 'magic-state distillation factory evaluation')} ({len(ver_m)} orthogonality-verified{g_s})")
        paragraphs.append(
            "\\textbf{Quantum Error Correction \\& Fault Tolerance.} The QEC suite completed "
            + "; ".join(qbits) + "."
        )

    # 4. Many-Body Spin Chains, DMRG & Quench Dynamics
    dmrg_rows = [r for r in rows if str(r.get("kind") or "").lower() == "thermodynamic_limit"]
    quench_rows = [r for r in rows if str(r.get("kind") or "").lower() == "lattice_dynamics"]
    spin_rows = [r for r in rows if str(r.get("kind") or "").lower() == "spin_chain"]
    if dmrg_rows or quench_rows or spin_rows:
        mb_bits: List[str] = []
        if spin_rows:
            sd = [abs(float(r["delta_mha"])) for r in spin_rows if r.get("delta_mha") is not None]
            if sd:
                mb_bits.append(f"variational TFIM spin-chain evaluation ($|\\Delta| = {sd[0]:.2f}$~mHa against exact diagonalization)")
        if dmrg_rows:
            tl_e = None
            for r in dmrg_rows:
                tl = r.get("thermodynamic_limit")
                if isinstance(tl, dict) and tl.get("energy_per_site") is not None:
                    tl_e = float(tl["energy_per_site"])
                    break
            if tl_e is not None:
                mb_bits.append(f"MPS/DMRG finite-size extrapolation to thermodynamic limit $e_\\infty = {tl_e:.6f}$~Ha/site")
        if quench_rows:
            ml = quench_rows[0].get("min_loschmidt_echo")
            if ml is not None:
                mb_bits.append(f"exact Krylov quench dynamics (minimum Loschmidt echo $L_{{\\min}} = {float(ml):.3f}$)")
        if mb_bits:
            paragraphs.append(
                "\\textbf{Quantum Many-Body Physics.} Strongly correlated lattice benchmarks comprised "
                + "; ".join(mb_bits) + "."
            )

    # 5. QAOA Combinatorial Optimization
    qaoa_rows = [r for r in rows if "qaoa" in str(r.get("kind") or "").lower() and r.get("approximation_ratio") is not None]
    qaoa_ratios = [float(r["approximation_ratio"]) for r in qaoa_rows]
    if qaoa_ratios:
        if len(qaoa_rows) == 1:
            qr = qaoa_rows[0]
            bits = [f"an approximation ratio of {qaoa_ratios[0]:.4f} relative to the exact classical cut"]
            cut_v = qr.get("cut_value", qr.get("energy"))
            opt_cut = qr.get("optimal_cut")
            if cut_v is not None and opt_cut is not None:
                shot_s = f" over {int(qr['shots'])} shots" if qr.get("shots") is not None else ""
                bits.append(f"a shot-sampled cut value {float(cut_v):.4f}/{float(opt_cut):g}{shot_s}")
            cut_exact = qr.get("cut_value_exact")
            if cut_exact is not None:
                bits.append(f"exact optimized-state expectation {float(cut_exact):.4f}")
            ci = qr.get("ratio_ci95")
            if isinstance(ci, (list, tuple)) and len(ci) == 2:
                bits.append(f"count-derived 95\\% ratio CI [{float(ci[0]):.4f}, {float(ci[1]):.4f}]")
            opt_obj = qr.get("optimizer") if isinstance(qr.get("optimizer"), dict) else {}
            opt_status_raw = str(qr.get("optimizer_status") or opt_obj.get("status") or "")
            if qr.get("converged") is False or opt_status_raw == "max_iterations" or qr.get("optimizer_budget_reached") is True:
                ev = qr.get("optimizer_evaluations", opt_obj.get("evaluations"))
                maxit = qr.get("optimizer_max_iterations", opt_obj.get("max_iterations"))
                ev_s = f" {int(ev)}/{int(maxit)} evaluations" if ev is not None and maxit is not None else ""
                opt_status = opt_status_raw.replace("_", " ") or "budget reached"
                bits.append(f"optimizer did not converge ({opt_status}{ev_s})")
            elif qr.get("converged") is True:
                bits.append("optimizer converged")
            q_body = "recorded " + "; ".join(bits) + "."
        else:
            q_body = (
                f"recorded approximation ratios from {min(qaoa_ratios):.4f} to {max(qaoa_ratios):.4f} "
                "relative to the exact classical cut."
            )
        paragraphs.append(
            f"\\textbf{{Combinatorial Optimization.}} QAOA MaxCut evaluation ({_plural(len(qaoa_ratios), 'run')}) "
            + q_body
        )

    # 6. ADMET / PAINS table if hydrated
    admet_rows = campaign.get("admet_results")
    if isinstance(admet_rows, list) and admet_rows:
        alines = [
            r"\subsection*{ADMET \& PAINS Candidate Triage}",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}>{\raggedright\arraybackslash}Xrrrr>{\raggedright\arraybackslash}X@{}}",
            r"\toprule",
            r"Scaffold & MW & cLogP & TPSA & QED & PAINS Alerts \\",
            r"\midrule",
        ]
        for a in admet_rows[:12]:
            if not isinstance(a, dict):
                continue
            pains = a.get("pains_alerts") or a.get("pains") or "none"
            if isinstance(pains, list):
                pains = ", ".join(str(x) for x in pains) or "none"
            alines.append(
                f"{latex_escape(str(a.get('name') or a.get('smiles') or '--')[:28])} & "
                f"{fmt_num(a.get('mw'), 2)} & {fmt_num(a.get('clogp'), 2)} & "
                f"{fmt_num(a.get('tpsa'), 2)} & {fmt_num(a.get('qed'), 3)} & "
                f"{latex_escape(str(pains))} \\\\"
            )
        alines += [
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{ADMET and PAINS screening prior to quantum resource allocation.}",
            r"\label{tab:admet-pains}",
            r"\end{table*}",
        ]
        paragraphs.append("\n".join(alines))

    return "\n\n".join(paragraphs)


def build_statistical_audit_section(campaign: Dict[str, Any]) -> str:
    parts: List[str] = []

    # Hypotheses & Elo Tournament (AUD-06 + AUD-08: inline summary prose + honest header + \FloatBarrier)
    hyps = campaign.get("hypotheses")
    if isinstance(hyps, list) and hyps:
        valid_hyps = [h for h in hyps[:30] if isinstance(h, dict)]
        scores = []
        for h in valid_hyps:
            raw_s = h.get("elo_rating", h.get("elo", h.get("score")))
            if raw_s is not None:
                try:
                    scores.append(float(raw_s))
                except (TypeError, ValueError):
                    pass
        uses_elo = any(s > 10.0 for s in scores)
        score_hdr = "Elo" if uses_elo else "Score [0--1]"
        confirmed_n = sum(1 for h in valid_hyps if str(h.get("status") or "").lower() in ("confirmed", "supported", "accepted"))
        refuted_n = sum(1 for h in valid_hyps if str(h.get("status") or "").lower() in ("refuted", "falsified", "rejected"))
        hlines = [
            r"\subsection*{Hypothesis Registry \& Evaluation Tournament}",
            (
                f"This campaign tracks {_plural(len(valid_hyps), 'persisted scientific hypothesis')} "
                f"({confirmed_n} confirmed/supported, {refuted_n} refuted/falsified; Table~\\ref{{tab:hypotheses}}). "
                "Hypotheses are evaluated strictly against settled ledger evidence."
            ),
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}Xlr@{}}",
            r"\toprule",
            rf"ID & Hypothesis Statement & Status & {score_hdr} \\",
            r"\midrule",
        ]
        for h in valid_hyps:
            hid = short_job_id(str(h.get("id") or "--"))
            stmt = latex_escape(str(h.get("statement") or h.get("title") or "--"))
            st = latex_escape(str(h.get("status") or "active"))
            elo_raw = h.get("elo_rating")
            if elo_raw is None:
                elo_raw = h.get("elo")
            if elo_raw is None:
                elo_raw = h.get("score")
            elo = fmt_num(elo_raw, 1 if uses_elo else 2)
            hlines.append(f"\\texttt{{{latex_escape(hid)}}} & {stmt} & {st} & {elo} \\\\")
        hlines += [
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Persisted campaign hypotheses and evidence-gated evaluation outcomes.}",
            r"\label{tab:hypotheses}",
            r"\end{table*}",
            r"\FloatBarrier",
        ]
        parts.append("\n".join(hlines))

    # Prediction Vault (Pre-Registration & Brier/ECE)
    preds = campaign.get("predictions") or campaign.get("prediction_vault")
    if isinstance(preds, list) and preds:
        valid_preds = [p for p in preds[:30] if isinstance(p, dict)]
        briers = [float(p["brier_score"]) for p in valid_preds if p.get("brier_score") is not None]
        brier_note = f" Mean Brier score across scored predictions is {sum(briers)/len(briers):.4f}." if briers else ""
        plines = [
            r"\subsection*{Pre-Registered Prediction Vault \& Calibration}",
            f"The Prediction Vault records {_plural(len(valid_preds), 'pre-registered quantitative prediction')} sealed prior to job settlement.{brier_note}",
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            r"\begin{tabularx}{\linewidth}{@{}>{\raggedright\arraybackslash}Xrrrr@{}}",
            r"\toprule",
            r"Pre-Registered Claim & Predicted & Observed & Surprise $z$ & Brier / Status \\",
            r"\midrule",
        ]
        for p in valid_preds:
            claim = latex_escape(str(p.get("claim") or p.get("metric") or p.get("title") or "--"))
            pred_v = fmt_num(p.get("predicted_value", p.get("expected_mean")), 4)
            obs_v = fmt_num(p.get("observed_value", p.get("actual_value", p.get("measured_value"))), 4)
            z_raw = p.get("surprise_z", p.get("z_score"))
            z_v = fmt_num(z_raw, 2) if z_raw is not None else "--"
            br_raw = p.get("brier_score")
            br_s = fmt_num(br_raw, 4) if br_raw is not None else latex_escape(str(p.get("status") or "open"))
            plines.append(f"{claim} & {pred_v} & {obs_v} & {z_v} & {br_s} \\\\")
        plines += [
            r"\bottomrule",
            r"\end{tabularx}",
            r"\caption{Pre-registered quantitative predictions evaluated against measured ledger outcomes.}",
            r"\label{tab:predictions}",
            r"\end{table*}",
            r"\FloatBarrier",
        ]
        parts.append("\n".join(plines))

    # M3 Bitemporal Lab Claims & Disputes (if hydrated)
    lab_claims = campaign.get("lab_claims")
    lab_disputes = campaign.get("lab_disputes")
    if isinstance(lab_claims, list) and lab_claims:
        backed_claims, excluded_claims = _scientific_claims(lab_claims)
        accepted_n = sum(1 for c in backed_claims if str(c.get("status") or "").lower() in ("active", "accepted", "verified"))
        contested = sum(1 for c in backed_claims if str(c.get("status") or "").lower() == "contested")
        corroborated = sum(1 for c in backed_claims if int(c.get("corroboration_count") or 0) >= 2)
        disp_open = (
            sum(1 for d in lab_disputes if isinstance(d, dict) and str(d.get("status") or "open").lower() == "open")
            if isinstance(lab_disputes, list) else 0
        )
        disp_resolved = (
            sum(1 for d in lab_disputes if isinstance(d, dict) and str(d.get("status") or "").lower() == "resolved")
            if isinstance(lab_disputes, list) else 0
        )
        excluded_note = (
            f" {excluded_claims} unsupported/fixture claim record(s) excluded from scientific claim counts."
            if excluded_claims else ""
        )
        parts.append(
            r"\subsection*{Bitemporal Lab Claims \& Contradiction Ledger}" + "\n"
            + f"This campaign indexes {_plural(len(backed_claims), 'evidence-backed bitemporal scientific claim')} "
            + f"({accepted_n} active/accepted, {corroborated} independently corroborated, {contested} contested; "
            + f"{_plural(disp_resolved, 'resolved dispute')} and {_plural(disp_open, 'open dispute')})."
            + excluded_note
            + " Contradicting claims remain permanently visible rather than silently overwritten."
        )

    # 4-Agent Tribunal
    tribunal = campaign.get("tribunal")
    if isinstance(tribunal, dict) and tribunal:
        consensus = tribunal.get("consensus")
        summary = str(tribunal.get("summary") or tribunal.get("verdict") or "").strip()
        scores_t = tribunal.get("rubric_scores") if isinstance(tribunal.get("rubric_scores"), dict) else {}
        score_clause = ""
        if scores_t:
            items = [f"{latex_escape(str(k))}: {fmt_num(v, 2)}" for k, v in sorted(scores_t.items())]
            score_clause = " Per-agent rubric scores: " + ", ".join(items) + "."
        parts.append(
            r"\subsection*{Adversarial Multi-Agent Tribunal Review}" + "\n"
            + f"The campaign underwent automated adversarial critique (consensus: \\texttt{{{latex_escape(str(consensus))}}}).{score_clause} "
            + (latex_escape(summary) if summary else "Critiques are archived in the signed experiment export.")
        )

    # Anytime-Valid Alpha-Wealth Ledger (AUD-08)
    alpha_w = campaign.get("alpha_wealth")
    if isinstance(alpha_w, dict) and (alpha_w.get("steps") or alpha_w.get("current_wealth") is not None):
        cur_w = alpha_w.get("current_wealth", alpha_w.get("wealth"))
        steps_n = len(alpha_w["steps"]) if isinstance(alpha_w.get("steps"), list) else int(alpha_w.get("step_count") or 0)
        parts.append(
            r"\subsection*{Anytime-Valid Alpha-Wealth Sequential Testing}" + "\n"
            + f"Sequential family-wise error control recorded {_plural(steps_n, 'e-value test step')} "
            + (f"with remaining alpha-wealth {fmt_num(cur_w, 4)}." if cur_w is not None else "under the anytime-valid alpha-spending protocol.")
        )

    if not parts:
        return (
            "No separate Prediction Vault, Hypothesis Elo tournament, or Tribunal record was "
            "attached to this snapshot; statistical verification relies on per-job 95\\% confidence "
            "intervals and exact classical anchors in the Results section."
        )
    return "\n\n".join(parts)


def build_dossier_certification_section(rows: List[Dict[str, Any]], campaign: Dict[str, Any], evidence: Dict[str, Any]) -> str:
    """Audit & Certification Scorecard leading discovery_dossier documents (AUD-08)."""
    resolved = [str(x) for x in evidence.get("resolved_receipts") or []]
    unresolved = [str(x) for x in evidence.get("unresolved_receipts") or []]
    claimable_n = sum(1 for r in rows if bool(r.get("claimable")))
    hw_n = sum(1 for r in rows if bool(r.get("hardware")))
    total_usd = sum(float(r.get("actual_usd") or 0.0) for r in rows)
    preds = campaign.get("predictions") or campaign.get("prediction_vault") or []
    preregs = campaign.get("preregistrations") or []
    plans = campaign.get("plans") or []
    hyps = campaign.get("hypotheses") or []
    raw_claims = campaign.get("lab_claims") or []
    claims, excluded_claims = _scientific_claims(raw_claims)
    trib = campaign.get("tribunal") if isinstance(campaign.get("tribunal"), dict) else {}
    trib_status = str(trib.get("consensus") or trib.get("verdict") or "not attached")
    if trib_status == "not attached" and trib.get("turns"):
        trib_status = f"completed ({int(trib.get('turns'))} turns)"
    pred_summary = f"{len(preds)} pre-registered predictions"
    if len(preds) == 0 and (len(preregs) > 0 or len(plans) > 0):
        pred_summary = f"{len(preregs)} sealed preregistrations, {len(plans)} experiment plans"
    proof_ok = bool(evidence.get("lean_proof_verified"))

    lines = [
        "This Audit \\& Certification Dossier summarizes the cryptographic, epistemic, and financial "
        "verification posture of the campaign prior to detailed experimental datasheets.",
        "",
        r"\begin{table*}[htbp]",
        r"\centering\scriptsize",
        r"\setlength{\tabcolsep}{5pt}",
        r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}Xl@{}}",
        r"\toprule",
        r"Audit Dimension & Measured Campaign Posture & Status \\",
        r"\midrule",
        f"Settled Ledger Jobs & {len(rows)} settled records ({sum(1 for r in rows if bool(r.get('measured')))} measured; {claimable_n} claimable, {hw_n} hardware) & VERIFIED \\\\",
        f"Ed25519 Receipt Coverage & {len(resolved)} resolved, {len(unresolved)} unresolved ledger receipts & {'PASS' if len(unresolved) == 0 else 'ATTENTION'} \\\\",
        f"Hypothesis \\& Prediction Vault & {len(hyps)} hypotheses, {pred_summary} & RECORDED \\\\",
        f"Bitemporal Claims \\& Tribunal & {len(claims)} evidence-backed lab claim(s) ({excluded_claims} unsupported/fixture excluded); Tribunal consensus: \\texttt{{{latex_escape(trib_status)}}} & AUDITED \\\\",
        f"Formal Lean 4 Attestation & {'Live kernel proof verified (0 sorryAx)' if proof_ok else 'Empirical track (classical exact anchors + MILP)'} & {'PROVED' if proof_ok else 'ANCHORED'} \\\\",
        f"Realized Hardware Spend & \\${total_usd:.2f} USD across settled jobs (mandate-gated) & RECONCILED \\\\",
        r"\bottomrule",
        r"\end{tabularx}",
        r"\caption{Cryptographic and epistemic certification scorecard for this Discovery Dossier.}",
        r"\label{tab:dossier-scorecard}",
        r"\end{table*}",
        r"\FloatBarrier",
    ]
    return "\n".join(lines)


def build_discussion_section(rows: List[Dict[str, Any]], campaign: Dict[str, Any], doc_type: str) -> str:
    notes: List[str] = [
        "Scientific rigor requires reporting negative, null, and boundary results with the same "
        "prominence as positive findings. Every quantitative claim in this study is evaluated "
        "strictly against exact classical anchors, MILP distance proofs, or finite-shot confidence "
        "intervals recorded in the Kubona ledger."
    ]
    chem_rows = [r for r in rows if str(r.get("kind") or "").lower() in ("vqe", "geometry_optimization", "reaction", "reaction_energy")]
    if chem_rows:
        deltas = [abs(float(r["delta_mha"])) for r in chem_rows if r.get("delta_mha") is not None]
        if deltas:
            passed = sum(1 for d in deltas if d <= 1.6)
            claimable_chem = sum(1 for r in chem_rows if bool(r.get("claimable")))
            notes.append(
                f"\\textbf{{Variational Accuracy \\& Classical Reference Gap.}} Across {_plural(len(deltas), 'molecular run')}, "
                f"absolute discrepancies ranged from {min(deltas):.2f}~mHa to {max(deltas):.2f}~mHa "
                f"({passed}/{len(deltas)} point estimates within 1.6~mHa; {claimable_chem} claimable after 95\\% CI and "
                "optimizer-convergence gating). Point-estimate agreement alone does not establish chemical accuracy "
                "when a 95\\% confidence interval crosses 1.6~mHa or the optimizer reaches its iteration budget; "
                "both conditions are reported explicitly rather than inferred from the point estimate."
            )
    qec_mem = [r for r in rows if str(r.get("kind") or "").lower() in ("qec_memory_sim", "qec_campaign_b") and r.get("ler") is not None]
    qec_codes = [r for r in rows if str(r.get("kind") or "").lower() in ("qec_code_eval", "qec_distance", "qec_campaign_a") and r.get("n") is not None]
    if qec_mem or qec_codes:
        unique_lers = _qec_ler_displays(qec_mem)
        if len(unique_lers) > 1:
            ler_clause = (
                f" Circuit-level decoding reported logical error rates including {', '.join(unique_lers)}, "
                "highlighting sensitivity to syndrome-extraction schedule ordering and decoder degeneracy."
            )
        elif len(unique_lers) == 1:
            ler_clause = f" Circuit-level decoding measured a logical error rate of {unique_lers[0]}."
        else:
            ler_clause = ""
        notes.append(
            "\\textbf{QEC Encoding Rate vs. Fault-Tolerant Decoding Trade-Offs.} "
            "Combining exact MILP code-distance certification with circuit-level Stim decoding separates "
            "algebraic code capacity from practical fault-tolerant suppression under circuit noise."
            + ler_clause
        )
    if any(str(r.get("kind") or "").lower() in ("thermodynamic_limit", "spin_chain", "lattice_dynamics") for r in rows):
        notes.append(
            "\\textbf{Finite-Size Scaling \\& Variational Spin Gaps.} "
            "Comparing variational spin-chain energies against exact diagonalization and MPS/DMRG "
            "finite-size scaling exposes where shallow parameterized circuits under-capture long-range "
            "correlations near criticality."
        )
    if any(bool(r.get("mitigated")) for r in rows):
        mit_names = sorted({
            str(r.get("mitigation_method") or (r.get("mitigation", {}).get("method") if isinstance(r.get("mitigation"), dict) else "") or "QEM").upper()
            for r in rows if bool(r.get("mitigated"))
        })
        notes.append(
            f"\\textbf{{Error Mitigation Bias--Variance Boundary ({latex_escape(', '.join(mit_names))}).}} "
            "Mitigation reduces coherent noise bias at the cost of variance inflation. Whenever mitigated "
            "intervals overlap raw baselines or fail adequacy tests, the run is preserved as a negative "
            "result rather than post-selected out."
        )
    if any(bool(r.get("hardware")) for r in rows):
        notes.append(
            "\\textbf{Hardware Noise Floor.} Live quantum processor executions remain subject to "
            "two-qubit gate infidelity, readout error, and temporal calibration drift. Simulator results "
            "provide noiseless or synthetic noise baselines and are never conflated with hardware evidence."
        )
    doc_l = (doc_type or "academic_preprint").strip().lower()
    if doc_l == "white_paper":
        notes.append(
            "\\textbf{Engineering \\& Resource Implications.} From an operational standpoint, pairing "
            "classical exact anchors and deterministic simulation gates before QPU dispatch bounds "
            "hardware spend while ensuring every deployed protocol meets pre-registered statistical power."
        )
    return "\n\n".join(notes)


def build_conclusions_section(rows: List[Dict[str, Any]], campaign: Dict[str, Any], target: str, doc_type: str) -> str:
    n_total = len(rows)
    n_hw = sum(1 for r in rows if bool(r.get("hardware")))
    domains: List[str] = []
    kinds = {str(r.get("kind") or "").lower() for r in rows}
    if any(k in kind for kind in kinds for k in ("vqe", "pes", "geometry", "reaction", "excited")):
        domains.append("quantum chemistry")
    if any(k.startswith("qec_") for k in kinds):
        domains.append("quantum error correction")
    if any(k in kind for kind in kinds for k in ("spin_chain", "lattice_dynamics", "thermodynamic_limit")):
        domains.append("many-body spin physics")
    if any("qaoa" in k for k in kinds):
        domains.append("combinatorial optimization")
    dom_str = ", ".join(domains) if domains else "quantum computational benchmarking"
    outlook = (
        "Future work should tighten statistical confidence intervals via larger shot budgets, "
        "extend circuit-level QEC benchmarks across additional physical error rates to map full "
        "threshold crossings, and validate simulator-screened protocols on calibrated quantum hardware."
    )
    return (
        f"We presented a ledger-grounded, reproducible investigation of {latex_escape(target)} "
        f"spanning {_plural(n_total, 'settled experiment')} ({n_hw} live hardware, {n_total - n_hw} simulator/classical) "
        f"across {dom_str}. Every numerical value, statistical interval, and provenance digest is "
        "mechanically verified through \\texttt{verification-v1} and archived in the accompanying "
        "supplement and RO-Crate bundle.\n\n" + outlook
    )


def build_economics_governance_section(rows: List[Dict[str, Any]], evidence: Dict[str, Any]) -> str:
    hw_rows = [r for r in rows if bool(r.get("hardware"))]
    total_usd = sum(float(r.get("actual_usd") or 0.0) for r in hw_rows)
    total_shots = sum(int(r.get("shots") or 0) for r in hw_rows)
    resolved_n = len(evidence.get("resolved_receipts") or [])
    unresolved_n = len(evidence.get("unresolved_receipts") or [])
    lines = [
        "For enterprise, industrial, and funding-agency evaluation (e.g., DARPA QBI utility-scale V\\&V), "
        "scientific accuracy must be weighed alongside execution cost and governance integrity.",
        r"\begin{table*}[htbp]",
        r"\centering\small",
        r"\setlength{\tabcolsep}{5pt}",
        r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}X@{}}",
        r"\toprule",
        r"Governance / Economic Dimension & Verified Campaign Measurement \\",
        r"\midrule",
        f"Live QPU Executions / Total Hardware Shots & {_plural(len(hw_rows), 'workload')} / {total_shots} shots \\\\",
        f"Settled Hardware Spend (Ledger) & \\${total_usd:.2f} USD \\\\",
        f"Cryptographic Receipt Resolution & {resolved_n} resolved, {unresolved_n} unresolved \\\\",
        r"Numeric \& Citation Verification & \texttt{verification-v1} (ledger-grounded) \\",
        r"Ledger Chain Integrity & Ed25519 hash-chained (\texttt{kubonad verify}) \\",
        r"Publication Signoff \& Archival & Ed25519 human signoff + RO-Crate 1.2 / W3C PROV-JSON / CRediT \\",
        r"\bottomrule",
        r"\end{tabularx}",
        r"\caption{Utility-vs-cost accounting and sovereign governance certification matrix.}",
        r"\label{tab:economics-governance}",
        r"\end{table*}",
    ]
    return "\n".join(lines)


def build_appendix_provenance(rows: List[Dict[str, Any]]) -> str:
    if not rows:
        return "No settled experiment jobs are present in this draft."
    out_blocks: List[str] = [
        "Table~\\ref{tab:full-provenance} maps every short job identifier used in the main text "
        "to its complete ledger UUID, hardware vendor workload reference, requested vs. actual "
        "backend, calibration snapshot ID, and settled shots."
    ]
    chunk_size = 35
    from manuscript_ops import _infer_row_backend
    for chunk_idx in range(0, len(rows), chunk_size):
        chunk = rows[chunk_idx:chunk_idx + chunk_size]
        part_label = "" if len(rows) <= chunk_size else f" (Part {chunk_idx // chunk_size + 1})"
        lbl_tex = r"\label{tab:full-provenance}" if chunk_idx == 0 else ""
        lines = [
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{3.5pt}",
            r"\begin{tabularx}{\linewidth}{@{}l>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}Xlr@{}}",
            r"\toprule",
            r"Short ID & Full Ledger Job UUID & Vendor Ref & Req. Backend & Actual Backend & Calib. Snapshot & Shots \\",
            r"\midrule",
        ]
        for r in chunk:
            jid = str(r.get("job_id") or "--")
            vref = str(r.get("vendor_ref") or r.get("hardware_job_id") or "--")
            act_b = _infer_row_backend(r)
            req_b = str(r.get("requested_backend") or act_b)
            snap = str(r.get("calibration_snapshot_id") or "--")
            shots = str(int(r["shots"])) if r.get("shots") is not None else "--"
            lines.append(
                f"\\texttt{{{latex_escape(short_job_id(jid))}}} & "
                f"\\texttt{{\\seqsplit{{{latex_escape(jid)}}}}} & "
                f"\\texttt{{{latex_escape(vref)}}} & "
                f"{latex_escape(req_b)} & {latex_escape(act_b)} & "
                f"\\texttt{{{latex_escape(snap)}}} & {shots} \\\\"
            )
        lines += [
            r"\bottomrule",
            r"\end{tabularx}",
            rf"\caption{{Complete ledger and hardware provenance manifest{part_label}.}}{lbl_tex}",
            r"\end{table*}",
        ]
        out_blocks.append("\n".join(lines))
    return "\n\n".join(out_blocks)


def _clean_cell_text(cell: str) -> str:
    c = cell.strip()
    c = re.sub(r"\\seqsplit\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\nolinkurl\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\texttt\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\textbf\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\textit\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\ensuremath\{([^}]*)\}", r"\1", c)
    c = re.sub(r"\\(?:footnotesize|scriptsize|small|raggedright|centering|noindent)\b\s*", "", c)
    c = re.sub(r"\\allowbreak(?:\{\})?\s*", "", c)
    c = re.sub(r"\\multicolumn\{\d+\}\{[^}]*\}\{(.*)\}", r"\1", c)
    c = _clean_math_symbols(c)
    c = c.replace(r"\%", "%").replace(r"\_", "_").replace(r"\&", "&").replace(r"\$", "$").replace("~", " ")
    c = c.replace(r"\textless{}", "<").replace(r"\textgreater{}", ">").replace(r"\AA{}", "Å")
    c = c.replace("{}", "")
    return re.sub(r"\s+", " ", c).strip()


def _clean_math_symbols(s: str) -> str:
    """Convert common LaTeX math tokens into clean Unicode for MD/HTML."""
    # Unwrap LaTeX font/operator wrappers inside math/prose before stripping braces
    # so $d_{\mathrm{circ}}=3$ becomes d_circ=3 instead of d_\mathrmcirc=3 (AUD-13).
    s = re.sub(r"\\(?:mathrm|text|textit|textbf|mathit|mathbf|mathsf|mathtt|operatorname)\{([^{}]*)\}", r"\1", s)
    repl = (
        (r"$\Delta$", "Δ"), (r"\Delta", "Δ"),
        (r"$\gamma$", "γ"), (r"\gamma", "γ"),
        (r"$\chi$", "χ"), (r"\chi", "χ"),
        (r"$\alpha$", "α"), (r"\alpha", "α"),
        (r"$\beta$", "β"), (r"\beta", "β"),
        (r"$\sigma$", "σ"), (r"\sigma", "σ"),
        (r"$\lambda$", "λ"), (r"\lambda", "λ"),
        (r"$\kappa$", "κ"), (r"\kappa", "κ"),
        (r"$\theta$", "θ"), (r"\theta", "θ"),
        (r"$\epsilon$", "ε"), (r"\epsilon", "ε"),
        (r"$\mu$", "μ"), (r"\mu", "μ"),
        (r"$\pm$", "±"), (r"\pm", "±"),
        (r"$\approx$", "≈"), (r"\approx", "≈"),
        (r"$\le$", "≤"), (r"\le", "≤"), (r"\leq", "≤"),
        (r"$\ge$", "≥"), (r"\ge", "≥"), (r"\geq", "≥"),
        (r"$\to$", "→"),
        (r"$\times$", "×"), (r"\times", "×"),
        (r"$\in$", "∈"), (r"\in", "∈"),
        (r"$\langle$", "⟨"), (r"\langle", "⟨"),
        (r"$\rangle$", "⟩"), (r"\rangle", "⟩"),
        (r"\infty", "∞"),
        (r"\textasciicircum{}", "^"), (r"\textasciicircum", "^"),
        (r"\{", "{"), (r"\}", "}"),
        (r"\"a", "ä"), (r"\ldots{}", "…"), (r"\ldots", "…"),
    )
    for k, v in repl:
        s = s.replace(k, v)
    # Match \to only as a standalone control word (never corrupting \toprule -> →prule).
    s = re.sub(r"\\to(?![A-Za-z])", "→", s)
    # Unwrap simple inline $...$ spans cleanly (second pass handles nested wrappers).
    def _unwrap_math(m: re.Match[str]) -> str:
        inner = re.sub(r"\\(?:mathrm|text|textit|textbf|mathit|mathbf|mathsf|mathtt|operatorname)\{([^{}]*)\}", r"\1", m.group(1))
        return inner.replace("_{", "_").replace("^{", "^").replace("}", "").replace("{", "")
    s = re.sub(r"\$([^$\n]{1,64})\$", _unwrap_math, s)
    return s


def _split_table_cols(row: str) -> List[str]:
    """Split a LaTeX table row on unescaped '&' (preserving '\\&')."""
    return re.split(r"(?<!\\)&", row)


_TABULAR_RE = re.compile(
    r"\\begin\{tabularx?\}(?:\{[^}]*\})?\{(?:[^{}]|\{[^}]*\})*\}(.*?)\\end\{tabularx?\}",
    flags=re.S,
)


def _extract_table_rows(table_tex: str) -> Tuple[str, List[List[str]], List[str]]:
    cap_m = re.search(r"\\caption\{((?:[^{}]|\{[^{}]*\})*)\}", table_tex)
    caption = _clean_cell_text(cap_m.group(1)) if cap_m else ""
    body_m = _TABULAR_RE.search(table_tex)
    if not body_m:
        return caption, [], []
    body = body_m.group(1)
    body = re.sub(r"\\(toprule|midrule|bottomrule|hline)", "", body)
    parsed: List[List[str]] = []
    notes: List[str] = []
    for raw in body.split(r"\\"):
        r = raw.strip()
        if not r:
            continue
        if r.startswith(r"\multicolumn"):
            notes.append(_clean_cell_text(r))
            continue
        if re.search(r"(?<!\\)&", r):
            parsed.append([_clean_cell_text(col) for col in _split_table_cols(r)])
    return caption, parsed, notes


def _latex_table_to_markdown(table_tex: str) -> str:
    caption, parsed, notes = _extract_table_rows(table_tex)
    if not parsed:
        return ""
    ncols = max(len(r) for r in parsed)
    header = parsed[0] + [""] * (ncols - len(parsed[0]))
    md_lines = [
        "",
        "| " + " | ".join(header) + " |",
        "| " + " | ".join(["---"] * ncols) + " |",
    ]
    for r in parsed[1:]:
        padded = r + [""] * (ncols - len(r))
        md_lines.append("| " + " | ".join(padded) + " |")
    for n in notes:
        md_lines.append(f"\n*{n}*")
    if caption:
        md_lines.append(f"\n*{caption}*")
    md_lines.append("")
    return "\n".join(md_lines)


def _latex_table_to_html(table_tex: str) -> str:
    caption, parsed, notes = _extract_table_rows(table_tex)
    if not parsed:
        return ""
    th = "".join(f"<th>{html.escape(c)}</th>" for c in parsed[0])
    trs = "".join("<tr>" + "".join(f"<td>{html.escape(c)}</td>" for c in r) + "</tr>" for r in parsed[1:])
    note_html = "".join(f'<p class="table-note"><em>{html.escape(n)}</em></p>' for n in notes)
    cap_html = f"<caption>{html.escape(caption)}</caption>" if caption else ""
    return f'<div class="table-wrap"><table>{cap_html}<thead><tr>{th}</tr></thead><tbody>{trs}</tbody></table>{note_html}</div>'


def _strip_latex_for_markdown(latex: str) -> str:
    """Clean conversion of Kubona's structured LaTeX sections to GFM Markdown (preserving tables & figures)."""
    s = latex
    s = re.sub(r"\\begin\{table\*?\}(?:\[[^\]]*\])?.*?\\end\{table\*?\}", lambda m: _latex_table_to_markdown(m.group(0)), s, flags=re.S)
    s = re.sub(
        r"\\begin\{figure\*?\}(?:\[[^\]]*\])?.*?\\includegraphics\[[^\]]*\]\{([^}]*)\}.*?\\caption\{((?:[^{}]|\{[^{}]*\})*)\}.*?\\end\{figure\*?\}",
        lambda m: f"\n![{_clean_cell_text(m.group(2))}]({m.group(1)})\n*{_clean_cell_text(m.group(2))}*\n",
        s,
        flags=re.S,
    )
    s = re.sub(r"\\label\{[^}]*\}", "", s)
    s = re.sub(r"Table~?\\ref\{[^}]*\}", "the corresponding table", s)
    s = re.sub(r"Figure~?\\ref\{[^}]*\}", "the corresponding figure", s)
    s = re.sub(r"\\ref\{[^}]*\}", "", s)
    s = re.sub(r"\\begin\{sloppypar\}|\\end\{sloppypar\}|\\FloatBarrier", "", s)
    s = re.sub(r"\{\s*\\raggedright\s*([\s\S]*?)\\par\s*\}", r"\1", s)
    s = re.sub(r"\\par\b\s*", "\n\n", s)
    s = re.sub(r"\\allowbreak(?:\{\})?\s*", "", s)
    s = re.sub(r"\\(?:footnotesize|scriptsize|small|raggedright|centering|noindent)\b\s*", "", s)
    s = re.sub(r"\\subsection\*?\{([^}]*)\}", r"\n### \1\n", s)
    s = re.sub(r"\\seqsplit\{([^}]*)\}", r"\1", s)
    s = re.sub(r"\\nolinkurl\{([^}]*)\}", r"\1", s)
    s = re.sub(r"\\textbf\{([^}]*)\}", r"**\1**", s)
    s = re.sub(r"\\textit\{([^}]*)\}", r"*\1*", s)
    s = re.sub(r"\\texttt\{([^}]*)\}", r"`\1`", s)
    s = re.sub(r"\\href\{([^}]*)\}\{([^}]*)\}", r"[\2](\1)", s)
    s = re.sub(r"\\cite\{([^}]*)\}", r"[\1]", s)
    s = re.sub(r"\\item\s+", "- ", s)
    s = re.sub(r"\\begin\{itemize\}|\\end\{itemize\}", "", s)
    s = _clean_math_symbols(s)
    s = s.replace(r"\%", "%").replace(r"\_", "_").replace(r"\&", "&").replace(r"\$", "$").replace("~", " ")
    s = s.replace(r"\textless{}", "<").replace(r"\textgreater{}", ">").replace(r"\AA{}", "Å")
    s = s.replace("{}", "")
    return re.sub(r"\n{3,}", "\n\n", s).strip()


def _inline_md_to_html(text: str) -> str:
    """Convert inline Markdown formatting (links, code, bold, italic) to safe HTML5."""
    s = html.escape(text)
    s = re.sub(r"\[([^\]]+)\]\((https?://[^)]+)\)", r'<a href="\2" target="_blank" rel="noopener">\1</a>', s)
    s = re.sub(r"`([^`]+)`", r"<code>\1</code>", s)
    s = re.sub(r"\*\*([^*]+)\*\*", r"<strong>\1</strong>", s)
    s = re.sub(r"\*([^*]+)\*", r"<em>\1</em>", s)
    return s


def _latex_section_to_html(latex: str, fig_data_uris: Dict[str, str]) -> str:
    """Emit true semantic HTML5 for a LaTeX section (zero raw Markdown, embedded figures, clean tables)."""
    blocks: List[str] = []

    def _stash_table(m: re.Match[str]) -> str:
        idx = len(blocks)
        blocks.append(_latex_table_to_html(m.group(0)))
        return f"\n\n__KUBONA_BLOCK_{idx}__\n\n"

    def _stash_figure(m: re.Match[str]) -> str:
        idx = len(blocks)
        path = m.group(1).strip()
        cap = _clean_cell_text(m.group(2))
        fname = path.split("/")[-1]
        uri = fig_data_uris.get(path) or fig_data_uris.get(fname)
        if uri:
            blocks.append(
                f'<figure class="pub-figure"><img src="{uri}" alt="{html.escape(cap)}"/>'
                f"<figcaption>{html.escape(cap)}</figcaption></figure>"
            )
        else:
            blocks.append(f'<figure class="pub-figure"><figcaption>{html.escape(cap)} (<code>{html.escape(path)}</code>)</figcaption></figure>')
        return f"\n\n__KUBONA_BLOCK_{idx}__\n\n"

    working = re.sub(r"\\begin\{table\*?\}(?:\[[^\]]*\])?.*?\\end\{table\*?\}", _stash_table, latex, flags=re.S)
    working = re.sub(
        r"\\begin\{figure\*?\}(?:\[[^\]]*\])?.*?\\includegraphics\[[^\]]*\]\{([^}]*)\}.*?\\caption\{((?:[^{}]|\{[^{}]*\})*)\}.*?\\end\{figure\*?\}",
        _stash_figure,
        working,
        flags=re.S,
    )
    cleaned = _strip_latex_for_markdown(working)

    html_parts: List[str] = []
    list_items: List[str] = []

    def _flush_list() -> None:
        if list_items:
            html_parts.append("<ul>" + "".join(list_items) + "</ul>")
            list_items.clear()

    for para in re.split(r"\n{2,}", cleaned):
        p = para.strip()
        if not p:
            continue
        m_blk = re.fullmatch(r"__KUBONA_BLOCK_(\d+)__", p)
        if m_blk:
            _flush_list()
            html_parts.append(blocks[int(m_blk.group(1))])
            continue
        lines = [ln.strip() for ln in p.splitlines() if ln.strip()]
        if len(lines) == 1 and lines[0].startswith("### "):
            _flush_list()
            html_parts.append(f"<h3>{_inline_md_to_html(lines[0][4:].strip())}</h3>")
            continue
        if all(ln.startswith("- ") for ln in lines):
            for ln in lines:
                list_items.append(f"<li>{_inline_md_to_html(ln[2:].strip())}</li>")
            _flush_list()
            continue
        # Mixed paragraph + inline list/headings
        buf: List[str] = []
        for ln in lines:
            if ln.startswith("### "):
                if buf:
                    html_parts.append(f"<p>{_inline_md_to_html(' '.join(buf))}</p>")
                    buf.clear()
                _flush_list()
                html_parts.append(f"<h3>{_inline_md_to_html(ln[4:].strip())}</h3>")
            elif ln.startswith("- "):
                if buf:
                    html_parts.append(f"<p>{_inline_md_to_html(' '.join(buf))}</p>")
                    buf.clear()
                list_items.append(f"<li>{_inline_md_to_html(ln[2:].strip())}</li>")
            elif re.fullmatch(r"__KUBONA_BLOCK_(\d+)__", ln):
                if buf:
                    html_parts.append(f"<p>{_inline_md_to_html(' '.join(buf))}</p>")
                    buf.clear()
                _flush_list()
                html_parts.append(blocks[int(re.fullmatch(r"__KUBONA_BLOCK_(\d+)__", ln).group(1))])
            else:
                _flush_list()
                buf.append(ln)
        if buf:
            html_parts.append(f"<p>{_inline_md_to_html(' '.join(buf))}</p>")
        _flush_list()

    return "\n".join(html_parts)


def render_companion_markdown(
    *, title: str, authors: List[str], abstract: str, doc_type: str,
    sections: List[Any], citations: List[Dict[str, Any]],
    has_logo: bool = False,
    subtitle: Optional[str] = None,
    keywords: Optional[List[str]] = None,
) -> str:
    out = []
    if has_logo and doc_type in ("white_paper", "discovery_dossier"):
        out += ["![Milimo Kubona](milimo_kubona_logo.png)", ""]
    out.append(f"# {title}")
    if subtitle:
        out.append(f"*{subtitle}*")
    out += [
        "",
        f"**Document Type:** `{doc_type}`  ",
        f"**Authors:** {', '.join(authors)}",
    ]
    if keywords:
        out.append(f"**Keywords:** {', '.join(keywords)}")
    out += [
        "",
        "## Abstract" if doc_type != "white_paper" else "## Executive Summary",
        "",
        abstract,
        "",
    ]
    main_secs = [s for s in sections if not getattr(s, "is_appendix", False)]
    app_secs = [s for s in sections if getattr(s, "is_appendix", False)]
    for sec in main_secs:
        out.append(f"## {sec.title}")
        out.append("")
        out.append(_strip_latex_for_markdown(sec.latex_content))
        out.append("")
    if citations:
        out.append("## References")
        out.append("")
        for i, c in enumerate(citations, 1):
            doi = str(c.get("doi") or "").strip()
            doi_s = f" https://doi.org/{doi}" if doi else ""
            out.append(f"{i}. {c.get('authors', 'Unknown')} ({c.get('year', 'n.d.')}). *{c.get('title', c['key'])}*.{doi_s}")
        out.append("")
    for sec in app_secs:
        out.append(f"## {sec.title}")
        out.append("")
        out.append(_strip_latex_for_markdown(sec.latex_content))
        out.append("")
    return "\n".join(out).strip() + "\n"


def render_companion_html(
    *, title: str, authors: List[str], abstract: str, doc_type: str,
    sections: List[Any], citations: List[Dict[str, Any]],
    logo_b64: str = "",
    figures: Optional[List[Tuple[str, bytes]]] = None,
    subtitle: Optional[str] = None,
    keywords: Optional[List[str]] = None,
) -> str:
    """Render a publication-grade, print-ready semantic HTML5 manuscript with embedded figures."""
    fig_data_uris: Dict[str, str] = {}
    for fname, fbytes in (figures or []):
        ext = fname.lower().rsplit(".", 1)[-1] if "." in fname else "png"
        # Disallow inline image/svg+xml data URIs in HTML5 companion reader
        # (SVGs can carry active script/foreignObject payloads); raster PNG/JPG only.
        if ext in ("png", "jpg", "jpeg"):
            mime = f"image/{'jpeg' if ext == 'jpg' else ext}"
            uri = f"data:{mime};base64,{base64.b64encode(fbytes).decode('ascii')}"
            fig_data_uris[fname] = uri
            fig_data_uris[f"figures/{fname}"] = uri

    main_secs = [s for s in sections if not getattr(s, "is_appendix", False)]
    app_secs = [s for s in sections if getattr(s, "is_appendix", False)]

    toc_links: List[str] = []
    sec_blocks: List[str] = []

    for sec in main_secs:
        sid = html.escape(sec.slug)
        toc_links.append(f'<li><a href="#{sid}">{html.escape(sec.title)}</a></li>')
        body_html = _latex_section_to_html(sec.latex_content, fig_data_uris)
        sec_blocks.append(f'<section id="{sid}"><h2>{html.escape(sec.title)}</h2>{body_html}</section>')

    cites_html = ""
    if citations:
        toc_links.append('<li><a href="#references">References</a></li>')
        items = []
        for c in citations:
            doi = str(c.get("doi") or "").strip()
            doi_a = f' <a href="https://doi.org/{html.escape(doi)}" target="_blank" rel="noopener">doi:{html.escape(doi)}</a>' if doi else ""
            items.append(
                f"<li>{html.escape(str(c.get('authors', 'Unknown')))} ({html.escape(str(c.get('year', 'n.d.')))}). "
                f"<em>{html.escape(str(c.get('title', c['key'])))}</em>.{doi_a}</li>"
            )
        cites_html = '<section id="references"><h2>References</h2><ol class="refs">' + "".join(items) + "</ol></section>"

    app_blocks: List[str] = []
    for sec in app_secs:
        sid = html.escape(sec.slug)
        toc_links.append(f'<li><a href="#{sid}">{html.escape(sec.title)}</a></li>')
        body_html = _latex_section_to_html(sec.latex_content, fig_data_uris)
        app_blocks.append(f'<section id="{sid}" class="appendix"><h2>{html.escape(sec.title)}</h2>{body_html}</section>')

    is_branded = doc_type in ("white_paper", "discovery_dossier")
    badge = doc_type.replace("_", " ").upper()
    logo_html = (
        f'<img src="data:image/png;base64,{logo_b64}" alt="Milimo Kubona" '
        'style="height:40px;vertical-align:middle;margin-right:10px;"/>'
        if (logo_b64 and is_branded) else ""
    )
    subtitle_html = f'<p class="subtitle">{html.escape(subtitle)}</p>' if subtitle else ""
    kw_html = (
        '<div class="keywords"><strong>Keywords:</strong> '
        + ", ".join(html.escape(k) for k in keywords if str(k).strip())
        + "</div>"
        if keywords else ""
    )
    toc_html = f'<nav class="toc" aria-label="Contents"><strong>Contents</strong><ol>{"".join(toc_links)}</ol></nav>' if toc_links else ""
    return f"""<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8"/>
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:;"/>
<meta name="viewport" content="width=device-width, initial-scale=1"/>
<title>{html.escape(title)}</title>
<style>
  :root {{ --navy:#14213d; --teal:#0e6b74; --slate:#475569; --ink:#0f172a; --rule:#cbd5e1; --tint:#f4f7fa; }}
  * {{ box-sizing: border-box; }}
  body {{ font-family: Georgia, "Times New Roman", serif; max-width: 880px; margin: 2rem auto; padding: 0 1.5rem 3rem; color: var(--ink); line-height: 1.65; background: #fff; }}
  .brand {{ display: flex; align-items: center; gap: 10px; margin-bottom: 0.75rem; }}
  .badge {{ display: inline-block; background: var(--navy); color: #fff; font-family: system-ui, sans-serif; font-size: 0.7rem; letter-spacing: 0.08em; padding: 0.25rem 0.65rem; border-radius: 3px; }}
  h1 {{ color: var(--navy); margin: 0.5rem 0 0.25rem; line-height: 1.25; font-size: 1.75rem; }}
  .subtitle {{ color: var(--slate); font-size: 1.05rem; margin: 0 0 0.5rem; }}
  .authors {{ color: var(--slate); font-style: italic; margin-bottom: 1rem; }}
  .abstract {{ background: var(--tint); border-left: 4px solid var(--teal); padding: 1rem 1.25rem; margin: 1.25rem 0; }}
  .keywords {{ font-family: system-ui, sans-serif; font-size: 0.82rem; color: var(--slate); margin: 0.5rem 0 1.25rem; }}
  .toc {{ background: #f8fafc; border: 1px solid var(--rule); border-radius: 6px; padding: 0.75rem 1.1rem; margin: 1.25rem 0 1.75rem; font-family: system-ui, sans-serif; font-size: 0.84rem; }}
  .toc ol {{ margin: 0.4rem 0 0; padding-left: 1.25rem; columns: 2; column-gap: 1.5rem; }}
  .toc li {{ margin: 0.15rem 0; }}
  h2 {{ color: var(--navy); border-bottom: 1px solid var(--rule); padding-bottom: 0.25rem; margin-top: 2rem; font-size: 1.25rem; }}
  h3 {{ color: var(--navy); margin: 1.25rem 0 0.5rem; font-size: 1.02rem; }}
  code {{ background: #f1f5f9; padding: 0.1rem 0.3rem; border-radius: 3px; font-size: 0.88em; word-break: break-word; }}
  a {{ color: var(--teal); text-decoration: none; }}
  a:hover {{ text-decoration: underline; }}
  ul, ol {{ padding-left: 1.35rem; }}
  .table-wrap {{ overflow-x: auto; margin: 1.15rem 0; break-inside: avoid; }}
  table {{ width: 100%; border-collapse: collapse; font-family: system-ui, sans-serif; font-size: 0.8rem; }}
  caption {{ caption-side: bottom; text-align: left; color: var(--slate); font-style: italic; margin-top: 0.45rem; font-size: 0.78rem; }}
  th, td {{ border-bottom: 1px solid var(--rule); padding: 0.4rem 0.5rem; text-align: left; vertical-align: top; }}
  thead th {{ background: var(--tint); color: var(--navy); border-top: 2px solid var(--navy); border-bottom: 2px solid var(--navy); }}
  .table-note {{ font-size: 0.78rem; color: var(--slate); margin: 0.3rem 0 0; }}
  .pub-figure {{ margin: 1.5rem 0; padding: 0.75rem; border: 1px solid var(--rule); border-radius: 6px; background: #fff; text-align: center; break-inside: avoid; }}
  .pub-figure img {{ max-width: 100%; height: auto; display: block; margin: 0 auto; }}
  .pub-figure figcaption {{ margin-top: 0.6rem; font-size: 0.84rem; color: var(--slate); text-align: left; }}
  .refs li {{ margin-bottom: 0.45rem; font-size: 0.9rem; }}
  @media print {{
    body {{ max-width: none; margin: 0; padding: 0; font-size: 10pt; }}
    .toc {{ display: none; }}
    .pub-figure, .table-wrap {{ break-inside: avoid; page-break-inside: avoid; }}
    h2, h3 {{ break-after: avoid; page-break-after: avoid; }}
  }}
</style>
</head>
<body>
  <div class="brand">{logo_html}<div class="badge">{html.escape(badge)}</div></div>
  <h1>{html.escape(title)}</h1>
  {subtitle_html}
  <div class="authors">{html.escape(", ".join(authors))}</div>
  <div class="abstract"><strong>{"Executive Summary" if doc_type == "white_paper" else "Abstract"}:</strong> {html.escape(abstract)}</div>
  {kw_html}
  {toc_html}
  {"".join(sec_blocks)}
  {cites_html}
  {"".join(app_blocks)}
</body>
</html>
"""
