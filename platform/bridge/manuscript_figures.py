"""Deterministic Publication-Grade Figure Synthesizer for Kubona Manuscripts.

Renders crisp, anti-aliased, colorblind-safe (Okabe-Ito) 300-DPI publication
PNG charts directly from settled Kubona campaign rows using matplotlib (Agg
backend with deterministic metadata and pinned DejaVu fonts for byte-exact
reproducibility across builds), with Pillow retained for circuit schematics.

Figures are synthesized ONLY from real settled numerical rows in the campaign
projection; no placeholder or synthetic curve is ever invented.
"""

from __future__ import annotations

import io
import logging
import math
from typing import Any, Dict, List, Tuple

_LOG = logging.getLogger(__name__)

try:
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt
    HAS_MPL = True
except Exception:  # pragma: no cover
    HAS_MPL = False

try:
    from PIL import Image, ImageDraw, ImageFont
    HAS_PIL = True
except Exception:  # pragma: no cover
    HAS_PIL = False

# Okabe-Ito colorblind-safe publication palette
NAVY = (20, 33, 61)
TEAL = (14, 107, 116)
ORANGE = (213, 94, 0)
SKY = (86, 180, 233)
PURPLE = (128, 72, 168)
GREEN = (0, 158, 115)
RED = (196, 48, 43)
SLATE = (74, 85, 104)
GRID = (226, 232, 240)
BG = (255, 255, 255)
INK = (15, 23, 42)
SERIES_COLORS = [NAVY, TEAL, ORANGE, PURPLE, GREEN, SKY, RED]

HEX_NAVY = "#14213D"
HEX_TEAL = "#0E6B74"
HEX_ORANGE = "#D55E00"
HEX_SKY = "#56B4E9"
HEX_PURPLE = "#8048A8"
HEX_GREEN = "#009E73"
HEX_RED = "#C4302B"
HEX_SLATE = "#4A5568"
HEX_GRID = "#E2E8F0"
HEX_INK = "#0F172A"
HEX_SERIES = [HEX_NAVY, HEX_TEAL, HEX_ORANGE, HEX_PURPLE, HEX_GREEN, HEX_SKY, HEX_RED]


def _mpl_style():
    plt.rcParams.update({
        "font.family": "DejaVu Sans",
        "font.size": 9.5,
        "axes.titlesize": 11,
        "axes.titleweight": "bold",
        "axes.labelsize": 9.5,
        "axes.edgecolor": HEX_SLATE,
        "axes.linewidth": 0.9,
        "axes.spines.top": False,
        "axes.spines.right": False,
        "xtick.labelsize": 8.5,
        "ytick.labelsize": 8.5,
        "xtick.color": HEX_SLATE,
        "ytick.color": HEX_SLATE,
        "legend.fontsize": 8.5,
        "legend.framealpha": 0.92,
        "legend.edgecolor": HEX_GRID,
        "grid.color": HEX_GRID,
        "grid.linewidth": 0.7,
        "mathtext.fontset": "dejavusans",
        "figure.facecolor": "white",
        "axes.facecolor": "white",
        "savefig.facecolor": "white",
    })


def _fig_to_png(fig) -> bytes:
    buf = io.BytesIO()
    fig.savefig(
        buf,
        format="png",
        dpi=300,
        bbox_inches="tight",
        pad_inches=0.14,
        metadata={"Software": ""},
    )
    plt.close(fig)
    return buf.getvalue()


def _load_font(size: int):
    for path in (
        "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
        "/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
        "/System/Library/Fonts/Helvetica.ttc",
    ):
        try:
            return ImageFont.truetype(path, size)
        except Exception:
            continue
    return ImageFont.load_default()


def _to_png_bytes(img: "Image.Image") -> bytes:
    buf = io.BytesIO()
    img.save(buf, format="PNG", optimize=False, compress_level=6, dpi=(300, 300))
    return buf.getvalue()


def _new_canvas(w: int = 1600, h: int = 920):
    img = Image.new("RGB", (w, h), BG)
    draw = ImageDraw.Draw(img)
    return img, draw


def _short_backend_label(raw: Any) -> str:
    s = str(raw or "sim").strip().lower()
    if "aer" in s or "sim" in s:
        return "aer"
    if "pyscf" in s:
        return "pyscf+aer"
    if s.startswith("ibm_"):
        return s[4:][:11]
    return s[:11]


def _render_energy_benchmark(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    if not HAS_MPL:
        return None
    pts = []
    for r in rows:
        kind = str(r.get("kind") or "").lower()
        if "qaoa" in kind or kind.startswith("qec_") or kind in (
            "lattice_dynamics", "thermodynamic_limit", "conjecture", "conjecture_run",
            "hardware_pes", "pes", "codesign_run", "circuit_claim",
        ):
            continue
        delta = r.get("delta_mha")
        if delta is None:
            e = r.get("energy", r.get("ground_energy", r.get("ground_state_energy")))
            ex = r.get("fci_exact_energy", r.get("active_space_fci_energy", r.get("exact_energy", r.get("energy_exact"))))
            if e is not None and ex is not None:
                delta = abs(float(e) - float(ex)) * 1000.0
        if delta is None or not math.isfinite(float(delta)):
            continue
        ci = float(r.get("ci95_mha") or 0.0)
        jid = str(r.get("job_id") or "")[:6]
        be = _short_backend_label(r.get("backend"))
        k_short = kind.replace("geometry_optimization", "geom-opt").replace("_", "-")
        label = f"{jid}\n{k_short}\n({be})"
        color = HEX_TEAL if r.get("mitigated") else (HEX_ORANGE if r.get("hardware") else HEX_NAVY)
        pts.append((label, abs(float(delta)), max(0.0, ci), color, bool(r.get("mitigated")), bool(r.get("hardware"))))
    if len(pts) < 2:
        return None
    total_pts = len(pts)
    pts = pts[:12]

    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.6, 3.8))
    xs = list(range(len(pts)))
    vals = [p[1] for p in pts]
    cis = [p[2] for p in pts]
    colors = [p[3] for p in pts]
    labels = [p[0] for p in pts]

    pos_vals = [v for v in vals if v > 0]
    use_log = bool(pos_vals) and (max(pos_vals) / max(min(pos_vals), 1e-3) > 18.0)

    ax.bar(xs, vals, width=0.52, color=colors, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
    for x, v, ci in zip(xs, vals, cis):
        if ci > 0:
            lower = min(ci, v * 0.92) if use_log else min(ci, v)
            ax.errorbar(x, v, yerr=[[lower], [ci]], fmt="none", ecolor=HEX_INK, elinewidth=1.1, capsize=3.5, zorder=4)
        top_y = (v + ci) * (1.22 if use_log else 1.0) + (0.0 if use_log else max(vals) * 0.03)
        val_txt = f"{v:.3f}" if v < 0.1 else (f"{v:.2f}" if v < 1.0 else f"{v:.1f}")
        ax.text(x, top_y, val_txt, ha="center", va="bottom", fontsize=8, fontweight="bold", color=HEX_INK)

    ax.axhline(1.6, color=HEX_RED, linestyle="--", linewidth=1.2, label="Chemical accuracy (1.6 mHa)", zorder=2)
    if use_log:
        ax.set_yscale("log")
        y_floor = max(1e-3, min(min(pos_vals) * 0.35, 0.2))
        ax.set_ylim(y_floor, max(v + c for v, c in zip(vals, cis)) * 2.8)
    else:
        ax.set_ylim(0.0, max(max(v + c for v, c in zip(vals, cis)) * 1.25, 3.0))

    ax.set_xticks(xs)
    ax.set_xticklabels(labels, fontsize=7.5)
    ax.set_ylabel(r"$|E - E_{\mathrm{exact}}|$ (mHa)" + (" [log scale]" if use_log else ""))
    ax.set_xlabel("Settled Job, Protocol & Backend (Navy: Simulator, Orange: Hardware, Teal: QEM)")
    ax.set_title("Energy Discrepancy vs. Exact Classical Anchor")
    ax.yaxis.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="upper right", frameon=True)
    fig.tight_layout()

    shown_note = f"{len(pts)} of {total_pts}" if total_pts > len(pts) else f"{len(pts)}"
    scale_note = " on a logarithmic error axis" if use_log else ""
    caption = (
        f"Absolute energy discrepancy |E - E_exact| (mHa) across {shown_note} settled jobs{scale_note} "
        "(navy: simulator, orange: raw hardware, teal: error-mitigated; whiskers denote 95% CI when "
        "recorded; dashed red line marks the 1.6 mHa chemical-accuracy benchmark)."
    )
    return "fig_energy_benchmark.png", _fig_to_png(fig), caption


def _render_pes_curve(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render Potential Energy Surface (supports BOTH simulator `pes` and `hardware_pes`)."""
    if not HAS_MPL:
        return None
    pes_rows = [
        r for r in rows
        if str(r.get("kind") or "").lower() in ("hardware_pes", "pes")
        and isinstance(r.get("points"), list) and len(r["points"]) >= 2
    ]
    if not pes_rows:
        return None
    pts = [p for p in pes_rows[0]["points"] if isinstance(p, dict) and p.get("bond_distance") is not None]
    pts.sort(key=lambda p: float(p["bond_distance"]))
    if len(pts) < 2:
        return None
    rs = [float(p["bond_distance"]) for p in pts]
    es = [float(p["energy"]) for p in pts if p.get("energy") is not None]
    ex = [float(p["fci_exact_energy"]) for p in pts if p.get("fci_exact_energy") is not None]
    cis = [float(p.get("ci95_mha") or 0.0) / 1000.0 for p in pts]
    if len(es) != len(rs):
        return None

    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.2, 3.6))
    if len(ex) == len(rs):
        ax.plot(rs, ex, color=HEX_NAVY, linewidth=1.8, linestyle="-", label="Exact FCI Reference", zorder=2)
    is_hw = bool(pes_rows[0].get("hardware"))
    lbl = "Hardware VQE" if is_hw else "Measured VQE"
    clr = HEX_ORANGE if is_hw else HEX_TEAL
    if any(c > 0 for c in cis):
        ax.errorbar(rs, es, yerr=cis, color=clr, marker="o", markersize=5.5, linewidth=1.5, capsize=3, label=lbl, zorder=3)
    else:
        ax.plot(rs, es, color=clr, marker="o", markersize=5.5, linewidth=1.5, label=lbl, zorder=3)
    ax.set_xlabel(r"Bond Distance $R$ ($\mathrm{\AA}$)")
    ax.set_ylabel("Energy (Ha)")
    mol = str(pes_rows[0].get("molecule") or "Molecular")
    ax.set_title(f"{mol} Potential Energy Surface (VQE vs. Exact FCI)")
    ax.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="best", frameon=True)
    fig.tight_layout()
    caption = (
        f"Potential energy surface across {len(pts)} bond distances for {mol} "
        f"(R = {min(rs):.3f} to {max(rs):.3f} Å), comparing measured VQE energies against exact FCI."
    )
    return "fig_pes_curve.png", _fig_to_png(fig), caption


def _render_depth_scaling(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    if not HAS_MPL:
        return None
    by_layer: Dict[int, List[float]] = {}
    for r in rows:
        if r.get("layers") is not None and r.get("delta_mha") is not None:
            by_layer.setdefault(int(r["layers"]), []).append(abs(float(r["delta_mha"])))
    if len(by_layer) < 2:
        return None
    ls = sorted(by_layer.keys())
    means = [sum(by_layer[k]) / len(by_layer[k]) for k in ls]
    stds = [
        math.sqrt(sum((x - m) ** 2 for x in by_layer[k]) / max(1, len(by_layer[k]) - 1))
        if len(by_layer[k]) > 1 else 0.0
        for k, m in zip(ls, means)
    ]

    _mpl_style()
    fig, ax = plt.subplots(figsize=(6.8, 3.4))
    ax.errorbar(ls, means, yerr=stds, color=HEX_TEAL, marker="o", markersize=6, linewidth=1.8, capsize=3.5)
    ax.axhline(1.6, color=HEX_RED, linestyle="--", linewidth=1.1, label="Chemical accuracy (1.6 mHa)")
    ax.set_xticks(ls)
    ax.set_xlabel(r"Ansatz Depth $L$")
    ax.set_ylabel(r"Mean $|\Delta|$ (mHa)")
    ax.set_title("Ansatz Depth vs. Energy Discrepancy")
    ax.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="best", frameon=True)
    fig.tight_layout()
    caption = f"Mean energy discrepancy vs. ansatz repetition depth across L in {ls}."
    return "fig_depth_scaling.png", _fig_to_png(fig), caption


def _render_quench_dynamics(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render 2D TFIM non-equilibrium quench dynamics with global time axis & signed correlators."""
    if not HAS_MPL:
        return None
    dyn = [
        r for r in rows
        if str(r.get("kind") or "").lower() == "lattice_dynamics"
        and isinstance(r.get("times"), list) and len(r["times"]) >= 2
    ]
    if not dyn:
        return None

    _mpl_style()
    fig, (ax1, ax2) = plt.subplots(1, 2, figsize=(8.2, 3.5), sharex=True)
    t_min, t_max = float("inf"), float("-inf")
    zz_vals_all: List[float] = []

    for idx, r in enumerate(dyn[:5]):
        series = [p for p in r["times"] if isinstance(p, dict)]
        ts = [float(p.get("t", i)) for i, p in enumerate(series)]
        les = [float(p.get("loschmidt_echo", 0.0)) for p in series]
        zzs = [float(p.get("zz_correlator_mean", 0.0)) for p in series]
        if not ts:
            continue
        t_min = min(t_min, min(ts))
        t_max = max(t_max, max(ts))
        zz_vals_all.extend(zzs)
        clr = HEX_SERIES[idx % len(HEX_SERIES)]
        hq = r.get("quench_field", r.get("h_quench", idx))
        lbl = f"$h_q={hq}$"
        ax1.plot(ts, les, color=clr, marker="o", markersize=3.5, linewidth=1.7, label=lbl)
        ax2.plot(ts, zzs, color=clr, marker="s", markersize=3.5, linewidth=1.7, label=lbl)

    ax1.set_title(r"Loschmidt Echo $L(t)$")
    ax1.set_xlabel(r"Time $t$")
    ax1.set_ylabel(r"$L(t)$")
    ax1.set_ylim(-0.02, 1.05)
    ax1.grid(True, linestyle=":", zorder=0)
    ax1.legend(loc="best", frameon=True)

    ax2.set_title(r"Mean Spatial Correlator $\langle Z_i Z_j(t) \rangle$")
    ax2.set_xlabel(r"Time $t$")
    ax2.set_ylabel(r"$\langle Z_i Z_j(t) \rangle$")
    if zz_vals_all:
        lo = min(-0.05, min(zz_vals_all) - 0.1) if min(zz_vals_all) < 0 else max(-0.05, min(zz_vals_all) - 0.1)
        hi = min(1.05, max(zz_vals_all) + 0.1)
        ax2.set_ylim(lo, max(hi, lo + 0.2))
    ax2.grid(True, linestyle=":", zorder=0)
    if t_max > t_min:
        ax1.set_xlim(t_min, t_max)
    fig.tight_layout()
    caption = (
        f"Exact finite-size 2D TFIM non-equilibrium quench dynamics across {len(dyn[:5])} quench field(s): "
        "Loschmidt echo L(t) (left) and signed mean nearest-neighbor correlator ⟨Z_i Z_j(t)⟩ (right)."
    )
    return "fig_quench_dynamics.png", _fig_to_png(fig), caption


def _render_dmrg_scaling(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render DMRG finite-size energy-per-site scaling vs 1/N and thermodynamic limit."""
    if not HAS_MPL:
        return None
    dmrg_rows = [
        r for r in rows
        if str(r.get("kind") or "").lower() == "thermodynamic_limit"
        and (isinstance(r.get("finite_size"), list) or isinstance(r.get("sizes"), list))
    ]
    if not dmrg_rows:
        return None
    r0 = dmrg_rows[0]
    raw_pts = r0.get("finite_size") or r0.get("sizes") or []
    pts = [
        (int(p.get("n_sites", p.get("N", 0))), float(p["energy_per_site"]))
        for p in raw_pts
        if isinstance(p, dict) and p.get("energy_per_site") is not None and int(p.get("n_sites", p.get("N", 0))) > 0
    ]
    if len(pts) < 2:
        return None
    pts.sort(key=lambda x: x[0])
    inv_n = [1.0 / n for n, _ in pts]
    e_site = [e for _, e in pts]
    tl = r0.get("thermodynamic_limit") if isinstance(r0.get("thermodynamic_limit"), dict) else {}
    e_inf = tl.get("energy_per_site", r0.get("exact_energy_per_site"))

    _mpl_style()
    fig, ax = plt.subplots(figsize=(6.8, 3.5))
    ax.plot(inv_n, e_site, color=HEX_NAVY, marker="o", markersize=6, linewidth=1.6, label=r"Finite-size DMRG $E(N)/N$")
    for x, y, (n, _) in zip(inv_n, e_site, pts):
        ax.annotate(f"N={n}", (x, y), textcoords="offset points", xytext=(0, 7), ha="center", fontsize=8, color=HEX_SLATE)
    if e_inf is not None:
        e_inf_f = float(e_inf)
        ax.plot([0.0, max(inv_n)], [e_inf_f, e_site[0]], color=HEX_TEAL, linestyle="--", linewidth=1.3, label=f"Extrapolated $E_\\infty/N = {e_inf_f:.5f}$ Ha")
        ax.scatter([0.0], [e_inf_f], color=HEX_ORANGE, s=60, marker="D", zorder=5, label=r"$N \to \infty$ limit")
    ax.set_xlim(-0.008, max(inv_n) * 1.15)
    ax.set_xlabel(r"Inverse System Size $1/N$")
    ax.set_ylabel(r"Energy per Site $E/N$ (Ha)")
    ax.set_title("DMRG Finite-Size Scaling & Thermodynamic-Limit Extrapolation")
    ax.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="best", frameon=True)
    fig.tight_layout()
    caption = (
        f"DMRG finite-size energy-per-site scaling across N = {', '.join(str(n) for n, _ in pts)} sites "
        "extrapolated to the thermodynamic limit (1/N -> 0)."
    )
    return "fig_dmrg_scaling.png", _fig_to_png(fig), caption


def _render_qaoa_utility(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    if not HAS_MPL:
        return None
    qaoa = [r for r in rows if "qaoa" in str(r.get("kind") or "").lower() and r.get("approximation_ratio") is not None]
    if not qaoa:
        return None
    qaoa = qaoa[:10]
    _mpl_style()
    fig, ax = plt.subplots(figsize=(6.8, 3.4))
    xs = list(range(len(qaoa)))
    ratios = [float(r["approximation_ratio"]) for r in qaoa]
    colors = [HEX_ORANGE if r.get("hardware") else HEX_TEAL for r in qaoa]
    labels = [f"{str(r.get('job_id') or '')[:6]}\n{_short_backend_label(r.get('backend'))}" for r in qaoa]

    ax.bar(xs, ratios, width=0.5, color=colors, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
    for x, r, val in zip(xs, qaoa, ratios):
        iv = r.get("ratio_ci95")
        top = val
        if isinstance(iv, (list, tuple)) and len(iv) == 2:
            lo, hi = float(iv[0]), float(iv[1])
            ax.errorbar(x, val, yerr=[[max(0.0, val - lo)], [max(0.0, hi - val)]], fmt="none", ecolor=HEX_INK, capsize=3.5, zorder=4)
            top = hi
        ax.text(x, min(1.04, top + 0.025), f"{val:.3f}", ha="center", va="bottom", fontsize=8.5, fontweight="bold", color=HEX_INK)

    ax.axhline(1.0, color=HEX_NAVY, linestyle="--", linewidth=1.1, label="Exact Classical Cut (1.0)")
    ax.set_ylim(0.0, 1.14)
    ax.set_xticks(xs)
    ax.set_xticklabels(labels)
    ax.set_ylabel("Approximation Ratio")
    ax.set_xlabel("Settled QAOA Job & Backend")
    ax.set_title("QAOA MaxCut Approximation Ratio vs. Exact Classical Cut")
    ax.yaxis.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="lower right", frameon=True)
    fig.tight_layout()
    caption = (
        f"QAOA MaxCut approximation ratio across {len(qaoa)} settled run(s) relative to the exact "
        "classical cut (dashed line = 1.0; whiskers denote count-derived 95% CI when retained)."
    )
    return "fig_qaoa_utility.png", _fig_to_png(fig), caption


def _render_qec_benchmark(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render log-scale QEC Logical Error Rate benchmark with Wilson CI error bars."""
    if not HAS_MPL:
        return None
    qec_sims = [
        r for r in rows
        if str(r.get("kind") or "").lower() in ("qec_memory_sim", "qec_campaign_b")
        and r.get("ler") is not None
    ]
    if not qec_sims:
        return None
    qec_sims = qec_sims[:10]

    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.6, 3.6))
    xs = list(range(len(qec_sims)))
    lers = [max(float(r["ler"]), 1e-6) for r in qec_sims]
    labels = []
    for r in qec_sims:
        code = str(r.get("code_name") or r.get("best_schedule") or r.get("kind") or "code")[:16]
        dec = str(r.get("decoder") or "dec")
        jid = str(r.get("job_id") or "")[:6]
        labels.append(f"{jid}\n{code}\n({dec})")

    colors = [HEX_PURPLE if str(r.get("kind") or "").lower() == "qec_campaign_b" else HEX_TEAL for r in qec_sims]
    ax.bar(xs, lers, width=0.52, color=colors, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
    for x, r, val in zip(xs, qec_sims, lers):
        lo = r.get("ci_low")
        hi = r.get("ci_high")
        top = val
        if lo is not None and hi is not None:
            lo_f = max(float(lo), 1e-6)
            hi_f = max(float(hi), val)
            ax.errorbar(x, val, yerr=[[max(0.0, val - lo_f)], [max(0.0, hi_f - val)]], fmt="none", ecolor=HEX_INK, capsize=3.5, zorder=4)
            top = hi_f
        ax.text(x, top * 1.18, f"{val:.4f}", ha="center", va="bottom", fontsize=8, fontweight="bold", color=HEX_INK)

    ax.set_yscale("log")
    ax.set_ylim(max(1e-5, min(lers) * 0.25), max(lers) * 3.0)
    ax.set_xticks(xs)
    ax.set_xticklabels(labels, fontsize=7.5)
    ax.set_ylabel("Logical Error Rate (LER, log scale)")
    ax.set_xlabel("QEC Memory / Schedule Optimization Runs")
    ax.set_title("Circuit-Level QEC Logical Error Rates (Stim + Decoder)")
    ax.yaxis.grid(True, which="both", linestyle=":", zorder=0)
    fig.tight_layout()
    caption = (
        f"Circuit-level logical error rates (log scale) across {len(qec_sims)} QEC memory and schedule "
        "optimization runs with Wilson confidence intervals when shot counts are retained."
    )
    return "fig_qec_benchmark.png", _fig_to_png(fig), caption


def _render_qec_code_pareto(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render QEC code rate k/n vs relative distance d/n & magic-state overhead gamma."""
    if not HAS_MPL:
        return None
    codes = [
        r for r in rows
        if str(r.get("kind") or "").lower() in ("qec_code_eval", "qec_distance", "qec_campaign_a", "qec_magic_state_search")
        and not bool(r.get("degenerate"))
        and str(r.get("scientific_outcome") or "").lower() != "degenerate_k0"
        and (str(r.get("kind") or "").lower() != "qec_magic_state_search" or bool(r.get("verified")))
        and r.get("n") and int(r.get("k") or 0) > 0 and r.get("d") and int(r.get("d") or 0) > 0
    ]
    if len(codes) < 2:
        return None
    uniq = []
    seen = set()
    for r in codes:
        key = (str(r.get("code_name") or ""), int(r["n"]), int(r["k"]), int(r["d"]))
        if key not in seen:
            seen.add(key)
            uniq.append(r)
    if len(uniq) < 2:
        return None

    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.4, 3.8))
    points_meta = []
    for r in uniq[:10]:
        n, k, d = int(r["n"]), int(r["k"]), int(r["d"])
        rate = k / n
        rel_d = d / n
        fom = float(r.get("fom") or (k * d * d / n))
        is_ms = str(r.get("kind") or "").lower() == "qec_magic_state_search"
        clr = HEX_ORANGE if is_ms else HEX_NAVY
        mk = "^" if is_ms else "o"
        ax.scatter([rate], [rel_d], s=max(55, min(260, fom * 45)), color=clr, marker=mk, edgecolor=HEX_INK, alpha=0.88, zorder=4)
        raw_name = str(r.get("code_name") or "code").strip()
        lbl = raw_name if "[[" in raw_name else f"{raw_name} [[{n},{k},{d}]]"
        if r.get("gamma") is not None:
            lbl += f" ($\\gamma$={float(r['gamma']):.2f})"
        points_meta.append([rate, rel_d, lbl])

    xs_all = [p[0] for p in points_meta]
    ys_all = [p[1] for p in points_meta]
    x_span = max(0.05, max(xs_all) - min(xs_all))
    y_span = max(0.05, max(ys_all) - min(ys_all))
    # 18% right & top padding so annotations never clip at axes boundary (RT-24).
    ax.set_xlim(max(0.0, min(xs_all) - 0.10 * x_span), max(xs_all) + 0.35 * x_span)
    ax.set_ylim(max(0.0, min(ys_all) - 0.14 * y_span), max(ys_all) + 0.22 * y_span)

    # Collision-repulsion vertical offsets for nearby scatter labels.
    placed: List[Tuple[float, float]] = []
    for idx, (rx, ry, lbl) in enumerate(sorted(points_meta, key=lambda p: (p[0], p[1]))):
        dy_pts = 7 if idx % 2 == 0 else -12
        for px, py in placed:
            if abs(rx - px) < 0.22 * x_span and abs(ry - py) < 0.14 * y_span:
                dy_pts = dy_pts + 14 if dy_pts >= 0 else dy_pts - 14
        placed.append((rx, ry))
        ax.annotate(
            lbl,
            (rx, ry),
            textcoords="offset points",
            xytext=(6, dy_pts),
            fontsize=7.3,
            color=HEX_INK,
            bbox={"boxstyle": "round,pad=0.15", "fc": "white", "ec": "none", "alpha": 0.78},
            arrowprops={"arrowstyle": "-", "color": HEX_SLATE, "lw": 0.6} if abs(dy_pts) > 14 else None,
        )

    ax.set_xlabel(r"Encoding Rate $k / n$")
    ax.set_ylabel(r"Relative Distance $d / n$")
    ax.set_title(r"QEC Code Space: Rate ($k/n$) vs. Relative Distance ($d/n$)")
    ax.grid(True, linestyle=":", zorder=0)
    fig.tight_layout()
    caption = (
        f"Rate-distance profile across {len(uniq)} evaluated QEC codes and verified magic-state distillation "
        "factories (circles: stabilizer/qLDPC codes sized by k d² / n; triangles: verified triorthogonal magic-state factories)."
    )
    return "fig_qec_code_pareto.png", _fig_to_png(fig), caption


def _render_qem_ablation(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render same-batch 4-layer QEM ablation (Raw -> Readout -> Z2 -> CDR)."""
    if not HAS_MPL:
        return None
    ab_rows = [r for r in rows if isinstance(r.get("ablation_layers"), dict) and r["ablation_layers"]]
    if not ab_rows:
        return None
    ab = ab_rows[0]["ablation_layers"]
    order = [
        ("raw_unmitigated", "Raw"),
        ("live_readout_mitigated", "Readout"),
        ("symmetry_verified", "Z2 Sym"),
        ("cdr_mitigated", "ODR CDR"),
    ]
    labels, deltas, cis = [], [], []
    for k, lbl in order:
        entry = ab.get(k)
        if isinstance(entry, dict) and entry.get("delta_mha") is not None:
            labels.append(lbl)
            deltas.append(abs(float(entry["delta_mha"])))
            cis.append(float(entry.get("ci95_mha") or 0.0))
    if len(labels) < 2:
        return None

    _mpl_style()
    fig, ax = plt.subplots(figsize=(6.8, 3.4))
    xs = list(range(len(labels)))
    clrs = [HEX_SLATE, HEX_SKY, HEX_TEAL, HEX_GREEN][:len(labels)]
    ax.bar(xs, deltas, width=0.52, color=clrs, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
    ax.errorbar(xs, deltas, yerr=cis, fmt="none", ecolor=HEX_INK, capsize=3.5, zorder=4)
    for x, d, c in zip(xs, deltas, cis):
        ax.text(x, d + c + max(deltas) * 0.04, f"{d:.2f}", ha="center", va="bottom", fontsize=8.5, fontweight="bold")
    ax.axhline(1.6, color=HEX_RED, linestyle="--", linewidth=1.2, label="Chemical accuracy (1.6 mHa)")
    ax.set_xticks(xs)
    ax.set_xticklabels(labels)
    ax.set_ylabel(r"$|\Delta|$ vs. Exact Anchor (mHa)")
    ax.set_title("Same-Batch Error-Mitigation Ablation Progression")
    ax.yaxis.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="upper right", frameon=True)
    fig.tight_layout()
    caption = "Four-layer same-batch error-mitigation ablation from raw counts to ODR CDR with 95% CI whiskers."
    return "fig_qem_ablation.png", _fig_to_png(fig), caption


def _render_transpile_overhead(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Phase 2: render two-qubit gate count and QASM gate-line summary for hardware jobs."""
    if not HAS_MPL:
        return None
    hw = [
        r for r in rows
        if (bool(r.get("hardware")) or r.get("circuit_sha256"))
        and (r.get("two_qubit_gate_count") is not None or r.get("qasm_gate_lines") is not None)
    ]
    if not hw:
        return None
    hw = hw[:12]
    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.4, 3.4))
    xs = list(range(len(hw)))
    vals = [float(r.get("two_qubit_gate_count") or r.get("qasm_gate_lines") or 0) for r in hw]
    clrs = [HEX_ORANGE if bool(r.get("hardware")) else HEX_TEAL for r in hw]
    lbls = [f"{str(r.get('job_id') or '')[:6]}\n{_short_backend_label(r.get('backend'))}" for r in hw]
    ax.bar(xs, vals, width=0.52, color=clrs, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
    for x, v in zip(xs, vals):
        ax.text(x, v + max(vals) * 0.03, f"{int(v)}", ha="center", va="bottom", fontsize=8, fontweight="bold")
    ax.set_xticks(xs)
    ax.set_xticklabels(lbls, fontsize=7.8)
    ax.set_ylabel("Two-Qubit Gates / Gate Lines")
    ax.set_xlabel("Settled Job & Backend (full OpenQASM archived in supplement/qasm/)")
    ax.set_title("Circuit Two-Qubit Gate & Transpilation Footprint")
    ax.yaxis.grid(True, linestyle=":", zorder=0)
    fig.tight_layout()
    hashes = [str(r.get("circuit_sha256") or "")[:8] for r in hw if r.get("circuit_sha256")]
    hash_note = f" (circuit SHA-256 prefixes: {', '.join(hashes[:4])})" if hashes else ""
    caption = (
        f"Circuit two-qubit gate / gate-line footprint across {len(hw)} settled circuit jobs"
        f"{hash_note}. Complete OpenQASM sources are archived in supplement/qasm/."
    )
    return "fig_transpile_overhead.png", _fig_to_png(fig), caption


def _render_calibration_overview(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Phase 2: render processor calibration metrics (median 2Q & readout error) across snapshots."""
    if not HAS_MPL:
        return None
    cals = []
    seen = set()
    for r in rows:
        cal = r.get("calibration")
        if not isinstance(cal, dict):
            continue
        snap = str(cal.get("snapshot_id") or r.get("calibration_snapshot_id") or r.get("backend") or "")
        if not snap or snap in seen:
            continue
        e2q = cal.get("median_two_qubit_error", cal.get("median_2q_error", cal.get("two_qubit_error")))
        ero = cal.get("median_readout_error", cal.get("readout_error"))
        if e2q is None and ero is None:
            continue
        seen.add(snap)
        cals.append((str(r.get("backend") or "qpu"), snap[:12], float(e2q or 0.0) * 100.0, float(ero or 0.0) * 100.0))
    if not cals:
        return None
    cals = cals[:10]
    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.4, 3.4))
    xs = list(range(len(cals)))
    w = 0.34
    ax.bar([x - w / 2 for x in xs], [c[2] for c in cals], width=w, color=HEX_NAVY, edgecolor=HEX_INK, linewidth=0.6, label="Median 2Q Error (%)", zorder=3)
    ax.bar([x + w / 2 for x in xs], [c[3] for c in cals], width=w, color=HEX_TEAL, edgecolor=HEX_INK, linewidth=0.6, label="Median Readout Error (%)", zorder=3)
    ax.set_xticks(xs)
    ax.set_xticklabels([f"{_short_backend_label(c[0])}\n{c[1]}" for c in cals], fontsize=7.8)
    ax.set_ylabel("Error Rate (%)")
    ax.set_xlabel("Backend & Calibration Snapshot")
    ax.set_title("QPU Calibration Snapshot Error Rates")
    ax.yaxis.grid(True, linestyle=":", zorder=0)
    ax.legend(loc="best", frameon=True)
    fig.tight_layout()
    caption = (
        f"Hardware processor calibration error rates across {len(cals)} execution snapshot(s) "
        "(navy: median two-qubit gate error %, teal: median readout error %)."
    )
    return "fig_calibration_overview.png", _fig_to_png(fig), caption


def _parse_qasm_for_schematic(qasm: str) -> Tuple[int, List[Tuple[str, List[int]]], int, int]:
    """Parse OpenQASM 2/3 text (including multi-register declarations and OQ3 if-blocks)
    into (n_qubits, gates, total_gates, two_qubit_gates)."""
    import re

    n_qubits = 0
    reg_offsets: Dict[str, int] = {}
    gates: List[Tuple[str, List[int]]] = []
    two_q = 0
    qreg_re = re.compile(r"(?:qreg\s+(\w+)\[(\d+)\]|qubit\[(\d+)\]\s+(\w+))", re.IGNORECASE)
    ref_re = re.compile(r"(\w+)\[(\d+)\]")
    if_prefix_re = re.compile(r"^if\s*\([^)]*\)\s*", re.IGNORECASE)

    def _resolve_qubits(expr: str) -> List[int]:
        nonlocal n_qubits
        out_qs: List[int] = []
        for rname, idx_s in ref_re.findall(expr):
            idx = int(idx_s)
            off = reg_offsets.get(rname, 0)
            gidx = off + idx
            out_qs.append(gidx)
            n_qubits = max(n_qubits, gidx + 1)
        return out_qs

    for raw_line in qasm.splitlines():
        line = raw_line.split("//", 1)[0].strip().rstrip(";")
        if not line:
            continue
        low = line.lower()
        if low.startswith(("openqasm", "include ", "creg ", "bit", "barrier")):
            continue
        m_reg = qreg_re.search(line)
        if m_reg:
            rname = m_reg.group(1) or m_reg.group(4) or "q"
            rsize = int(m_reg.group(2) or m_reg.group(3) or 0)
            if rname not in reg_offsets:
                reg_offsets[rname] = n_qubits
                n_qubits += rsize
            continue
        # R-D: strip OpenQASM 2/3 classical conditional prefix `if (c == 1) x q[0]`
        line = if_prefix_re.sub("", line).strip()
        if not line:
            continue
        low = line.lower()
        if low.startswith("measure"):
            qs = _resolve_qubits(line.split("->", 1)[0])
            if qs:
                gates.append(("M", [qs[0]]))
            continue
        # Gate statement: name[(params)] reg[i], reg[j]
        tok = line.split(None, 1)
        if len(tok) < 2:
            continue
        gname = tok[0].split("(", 1)[0].strip().upper()[:5]
        qs = _resolve_qubits(tok[1])
        if not qs:
            continue
        if len(qs) >= 2:
            two_q += 1
        gates.append((gname, qs))
    return n_qubits, gates, len(gates), two_q


def _render_circuit_schematics(
    rows: List[Dict[str, Any]],
    circuit_samples: Dict[str, str] | None = None,
) -> List[Tuple[str, bytes, str]]:
    """R1: Render deterministic 300-DPI gate-grid circuit schematics (<= 1 per family)."""
    if not HAS_PIL or not circuit_samples:
        return []
    import hashlib
    import re

    rows_by_id = {str(r.get("job_id") or ""): r for r in rows if r.get("job_id")}
    out: List[Tuple[str, bytes, str]] = []
    seen_families: set[str] = set()

    for jid in sorted(circuit_samples.keys()):
        qasm = str(circuit_samples.get(jid) or "").strip()
        if not qasm:
            continue
        row = rows_by_id.get(jid, {})
        raw_kind = str(row.get("kind") or "circuit").strip().lower()
        fam = re.sub(r"[^a-z0-9]+", "_", raw_kind).strip("_") or "circuit"
        if fam in seen_families:
            continue
        n_q, gates, total_gates, two_q = _parse_qasm_for_schematic(qasm)
        if n_q <= 0 or not gates:
            continue
        seen_families.add(fam)

        # Pack gates greedily into parallel layers; display up to 18 layers and 12 wires
        max_wires = min(n_q, 12)
        layers: List[List[Tuple[str, List[int]]]] = []
        wire_free = [0] * n_q
        for gname, qs in gates:
            col = max((wire_free[q] for q in qs if q < n_q), default=0)
            while len(layers) <= col:
                layers.append([])
            layers[col].append((gname, qs))
            for q in qs:
                if q < n_q:
                    wire_free[q] = col + 1

        total_depth = len(layers)
        shown_layers = layers[:18]
        prefix_truncated = "KUBONA_PREFIX_TRUNCATED" in qasm
        folded = prefix_truncated or total_depth > len(shown_layers) or n_q > max_wires

        w, h = 1600, max(540, 210 + max_wires * 58)
        img, draw = _new_canvas(w, h)
        font_title = _load_font(26)
        font_sub = _load_font(18)
        font_gate = _load_font(15)
        q_sha = str(row.get("circuit_sha256") or hashlib.sha256(qasm.encode("utf-8")).hexdigest())[:12]
        be = _short_backend_label(row.get("backend"))
        shots = row.get("shots")
        seed = row.get("seed")
        title = f"Circuit Schematic: {raw_kind} ({n_q}Q, depth {total_depth}, {two_q} 2Q gates)"
        sub = f"Job {jid[:8]} · backend={be} · shots={shots if shots is not None else '--'} · seed={seed if seed is not None else '--'} · sha256={q_sha}"
        draw.text((60, 24), title, fill=INK, font=font_title)
        draw.text((60, 62), sub, fill=SLATE, font=font_sub)

        x_start, x_end = 130, w - 90
        y_top = 125
        y_step = 56
        col_w = max(58, min(86, (x_end - x_start) // max(len(shown_layers) + (1 if folded else 0), 1)))

        for q in range(max_wires):
            wy = y_top + q * y_step
            draw.text((48, wy - 10), f"q[{q}]", fill=SLATE, font=font_gate)
            draw.line([(x_start - 10, wy), (x_end, wy)], fill=SLATE, width=2)

        for ci, layer in enumerate(shown_layers):
            cx = x_start + int((ci + 0.5) * col_w)
            for gname, qs in layer:
                vis_qs = [q for q in qs if q < max_wires]
                if not vis_qs:
                    continue
                if len(qs) >= 2:
                    ys = [y_top + q * y_step for q in vis_qs]
                    if len(ys) >= 2:
                        draw.line([(cx, min(ys)), (cx, max(ys))], fill=TEAL, width=3)
                    # Draw the gate according to its semantics: CX/CCX use
                    # control dots + target box, CZ uses dots only, SWAP uses
                    # X boxes, and multi-qubit rotations use a labelled box on
                    # every wire. A CNOT glyph for CZ/SWAP would misstate the
                    # circuit.
                    if gname in ("CX", "CNOT", "CCX", "TOFFOLI"):
                        for q in vis_qs[:-1]:
                            c_y = y_top + q * y_step
                            draw.ellipse([cx - 7, c_y - 7, cx + 7, c_y + 7], fill=TEAL, outline=INK, width=1)
                        t_y = y_top + vis_qs[-1] * y_step
                        draw.rectangle([cx - 22, t_y - 16, cx + 22, t_y + 16], fill=ORANGE, outline=INK, width=2)
                        draw.text((cx, t_y), gname[:4], fill=BG, font=font_gate, anchor="mm")
                    elif gname == "CZ":
                        for q in vis_qs:
                            c_y = y_top + q * y_step
                            draw.ellipse([cx - 7, c_y - 7, cx + 7, c_y + 7], fill=TEAL, outline=INK, width=1)
                            draw.text((cx, c_y), "Z", fill=BG, font=font_gate, anchor="mm")
                    elif gname in ("SWAP",):
                        for q in vis_qs:
                            c_y = y_top + q * y_step
                            draw.rectangle([cx - 22, c_y - 16, cx + 22, c_y + 16], fill=ORANGE, outline=INK, width=2)
                            draw.text((cx, c_y), "X", fill=BG, font=font_gate, anchor="mm")
                    else:
                        for q in vis_qs:
                            c_y = y_top + q * y_step
                            draw.rectangle([cx - 22, c_y - 16, cx + 22, c_y + 16], fill=NAVY, outline=INK, width=2)
                            draw.text((cx, c_y), gname[:4], fill=BG, font=font_gate, anchor="mm")
                else:
                    qy = y_top + vis_qs[0] * y_step
                    fill = NAVY if gname != "M" else PURPLE
                    draw.rectangle([cx - 22, qy - 16, cx + 22, qy + 16], fill=fill, outline=INK, width=2)
                    draw.text((cx, qy), gname[:4], fill=BG, font=font_gate, anchor="mm")

        if folded:
            note = (
                f"Schematic shows first {len(shown_layers)}/{total_depth} layers and "
                f"{max_wires}/{n_q} qubits ({total_gates} total gates); full OpenQASM in supplement/qasm/{jid[:8]}..."
            )
            draw.text((60, h - 42), note, fill=SLATE, font=font_sub)

        fname = f"fig_circuit_{fam}.png"
        trunc_note = " (rendered from 32 KiB prefix)" if prefix_truncated else ""
        caption = (
            f"Representative quantum circuit schematic for {raw_kind}{trunc_note} "
            f"(n={n_q} qubits, depth={total_depth}, {two_q} two-qubit gates, "
            f"shots={shots if shots is not None else 'n/a'}, seed={seed if seed is not None else 'n/a'}, "
            f"circuit SHA-256 prefix {q_sha}). Complete OpenQASM source archived in supplement/qasm/."
        )
        out.append((fname, _to_png_bytes(img), caption))
        if len(out) >= 6:
            break
    return out


def generate_campaign_figures(
    rows: List[Dict[str, Any]],
    *,
    circuit_samples: Dict[str, str] | None = None,
) -> List[Tuple[str, bytes, str]]:
    """Synthesize deterministic 300-DPI PNG figures from settled campaign rows."""
    if (not HAS_MPL and not HAS_PIL) or not rows:
        return []
    out: List[Tuple[str, bytes, str]] = []
    for fn in (
        _render_energy_benchmark,
        _render_pes_curve,
        _render_depth_scaling,
        _render_qem_ablation,
        _render_quench_dynamics,
        _render_dmrg_scaling,
        _render_qaoa_utility,
        _render_qec_benchmark,
        _render_qec_code_pareto,
        _render_transpile_overhead,
        _render_calibration_overview,
    ):
        try:
            res = fn(rows)
            if res is not None:
                out.append(res)
        except Exception as exc:
            _LOG.warning("figure renderer %s skipped: %s", fn.__name__, exc)
            continue
    if circuit_samples and HAS_PIL:
        try:
            out.extend(_render_circuit_schematics(rows, circuit_samples))
        except Exception as exc:
            _LOG.warning("circuit schematic renderer skipped: %s", exc)
    return out
