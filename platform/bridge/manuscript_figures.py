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


def _short_system_label(r: Dict[str, Any]) -> str:
    kind = str(r.get("kind") or "").lower().strip()
    mol = str(r.get("molecule_label") or r.get("label") or r.get("molecule") or "").strip()
    if mol.lower() == "custom" and r.get("atom"):
        from collections import Counter
        syms = [tok.split()[0] for tok in str(r["atom"]).split(";") if tok.strip()]
        if syms:
            cnt = Counter(syms)
            mol = "".join(f"{el}{n if n > 1 else ''}" for el, n in cnt.items())
    if kind in ("reaction", "reaction_energy"):
        return "Rxn"
    if kind == "excited_state":
        return f"{mol or 'Mol'} S1"
    if kind == "geometry_optimization":
        return f"{mol or 'Mol'} opt"
    if kind in ("spin_chain", "spin_chain_hardware"):
        m = str(r.get("model") or "spin").upper()
        n = r.get("n_sites")
        return f"{m} N={int(n)}" if n is not None else m
    if mol:
        asp = r.get("active_space")
        if isinstance(asp, (list, tuple)) and len(asp) == 2:
            return f"{mol}({asp[0]},{asp[1]})"
        return mol
    return kind.replace("_", "-")[:10]


def _render_energy_benchmark(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    if not HAS_MPL:
        return None
    from manuscript_datasheet import normalize_energy_delta

    mol_pts = []
    spin_pts = []
    seen_sig = set()
    for r in rows:
        kind = str(r.get("kind") or "").lower().strip()
        if "qaoa" in kind or kind.startswith("qec_") or kind in (
            "lattice_dynamics", "thermodynamic_limit", "conjecture", "conjecture_run",
            "hardware_pes", "pes", "codesign_run", "circuit_claim",
        ):
            continue
        _, _, delta, unit = normalize_energy_delta(r)
        if delta is None or not math.isfinite(float(delta)):
            continue
        delta_f = abs(float(delta))
        ci = float(r.get("ci95_mha") or 0.0) if unit == "mHa" else float(r.get("ci95") or 0.0)
        sys_lbl = _short_system_label(r)
        be = _short_backend_label(r.get("backend"))
        # AUD-07: deduplicate identical repeated runs (e.g. identical seed repeats)
        sig = (kind, sys_lbl, round(delta_f, 4), round(ci, 4), be, bool(r.get("mitigated")), bool(r.get("hardware")))
        if sig in seen_sig:
            continue
        seen_sig.add(sig)
        jid = str(r.get("job_id") or "")[:6]
        label = f"{sys_lbl}\n({jid})"
        color = HEX_TEAL if r.get("mitigated") else (HEX_ORANGE if r.get("hardware") else HEX_NAVY)
        entry = (label, delta_f, max(0.0, ci), color, bool(r.get("mitigated")), bool(r.get("hardware")))
        if unit == "mHa":
            mol_pts.append(entry)
        else:
            spin_pts.append(entry)

    if len(mol_pts) + len(spin_pts) < 2:
        return None
    total_pts = len(mol_pts) + len(spin_pts)
    mol_pts = mol_pts[:16]
    spin_pts = spin_pts[:8]

    _mpl_style()
    if mol_pts and spin_pts:
        fig, (ax_m, ax_s) = plt.subplots(
            1, 2, figsize=(8.8, 3.9),
            gridspec_kw={"width_ratios": [max(2.0, len(mol_pts)), max(1.2, len(spin_pts))]},
        )
    elif mol_pts:
        fig, ax_m = plt.subplots(figsize=(7.8, 3.9))
        ax_s = None
    else:
        fig, ax_s = plt.subplots(figsize=(7.2, 3.8))
        ax_m = None

    use_log = False
    if ax_m is not None and mol_pts:
        xs = list(range(len(mol_pts)))
        vals = [p[1] for p in mol_pts]
        cis = [p[2] for p in mol_pts]
        colors = [p[3] for p in mol_pts]
        labels = [p[0] for p in mol_pts]
        pos_vals = [v for v in vals if v > 0]
        use_log = bool(pos_vals) and (max(pos_vals) / max(min(pos_vals), 1e-3) > 18.0)
        ax_m.bar(xs, vals, width=0.56, color=colors, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
        for x, v, ci in zip(xs, vals, cis):
            if ci > 0:
                lower = min(ci, v * 0.92) if use_log else min(ci, v)
                ax_m.errorbar(x, v, yerr=[[lower], [ci]], fmt="none", ecolor=HEX_INK, elinewidth=1.0, capsize=3.0, zorder=4)
            top_y = (v + ci) * (1.22 if use_log else 1.0) + (0.0 if use_log else max(vals) * 0.03)
            val_txt = f"{v:.3f}" if v < 0.1 else (f"{v:.2f}" if v < 1.0 else f"{v:.1f}")
            ax_m.text(x, top_y, val_txt, ha="center", va="bottom", fontsize=7.4, fontweight="bold", color=HEX_INK)
        ax_m.axhline(1.6, color=HEX_RED, linestyle="--", linewidth=1.2, label="Chemical accuracy (1.6 mHa)", zorder=2)
        if use_log:
            ax_m.set_yscale("log")
            y_floor = max(1e-3, min(min(pos_vals) * 0.35, 0.2))
            ax_m.set_ylim(y_floor, max(v + c for v, c in zip(vals, cis)) * 3.0)
        else:
            ax_m.set_ylim(0.0, max(max(v + c for v, c in zip(vals, cis)) * 1.28, 3.0))
        ax_m.set_xticks(xs)
        ax_m.set_xticklabels(labels, fontsize=7.3, rotation=28, ha="right")
        ax_m.set_ylabel(r"$|E - E_{\mathrm{exact}}|$ (mHa)" + (" [log]" if use_log else ""))
        ax_m.set_title("Molecular Chemistry (mHa)")
        ax_m.yaxis.grid(True, linestyle=":", zorder=0)
        ax_m.legend(loc="upper right", frameon=True, fontsize=7.8)

    if ax_s is not None and spin_pts:
        xs = list(range(len(spin_pts)))
        vals = [p[1] for p in spin_pts]
        cis = [p[2] for p in spin_pts]
        colors = [p[3] for p in spin_pts]
        labels = [p[0] for p in spin_pts]
        ax_s.bar(xs, vals, width=0.52, color=colors, edgecolor=HEX_INK, linewidth=0.7, zorder=3)
        for x, v, ci in zip(xs, vals, cis):
            if ci > 0:
                ax_s.errorbar(x, v, yerr=[[min(ci, v)], [ci]], fmt="none", ecolor=HEX_INK, elinewidth=1.0, capsize=3.0, zorder=4)
            top_y = v + ci + max(max(vals) * 0.04, 1e-4)
            val_txt = f"{v:.4f}" if v < 0.01 else f"{v:.3f}"
            ax_s.text(x, top_y, val_txt, ha="center", va="bottom", fontsize=7.5, fontweight="bold", color=HEX_INK)
        ax_s.set_ylim(0.0, max(max(v + c for v, c in zip(vals, cis)) * 1.28, 1e-3))
        ax_s.set_xticks(xs)
        ax_s.set_xticklabels(labels, fontsize=7.5, rotation=24, ha="right")
        ax_s.set_ylabel(r"$|E - E_{\mathrm{exact}}|$ ($J = 1$)")
        ax_s.set_title(r"Spin Models (Dimensionless $J=1$)")
        ax_s.yaxis.grid(True, linestyle=":", zorder=0)

    fig.tight_layout()
    shown_n = len(mol_pts) + len(spin_pts)
    shown_note = f"{shown_n} of {total_pts}" if total_pts > shown_n else f"{shown_n}"
    scale_note = " on a logarithmic error axis" if use_log else ""
    caption = (
        f"Absolute energy discrepancy $|E - E_{{\\mathrm{{exact}}}}|$ across {shown_note} unique settled "
        f"benchmarks{scale_note}, separating molecular chemistry (mHa, dashed red line at 1.6 mHa) "
        "from dimensionless lattice models ($J = 1$). Navy: simulator, orange: raw hardware, teal: QEM; "
        "whiskers show 95\\% CI when retained."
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
        r"Loschmidt echo $L(t)$ (left) and signed mean nearest-neighbor correlator $\langle Z_i Z_j(t)\rangle$ (right)."
    )
    return "fig_quench_dynamics.png", _fig_to_png(fig), caption


def _render_dmrg_scaling(rows: List[Dict[str, Any]]) -> Tuple[str, bytes, str] | None:
    """Render DMRG finite-size energy-per-site scaling vs 1/N for ALL settled models (AUD-07)."""
    if not HAS_MPL:
        return None
    dmrg_rows = [
        r for r in rows
        if str(r.get("kind") or "").lower() == "thermodynamic_limit"
        and (isinstance(r.get("finite_size"), list) or isinstance(r.get("sizes"), list))
    ]
    if not dmrg_rows:
        return None
    # Collect unique models with >=2 finite-size points
    panels = []
    seen_models = set()
    for r in dmrg_rows:
        model_name = str(r.get("model") or "1D Spin Chain").strip()
        raw_pts = r.get("finite_size") or r.get("sizes") or []
        pts = [
            (int(p.get("n_sites", p.get("N", 0))), float(p["energy_per_site"]))
            for p in raw_pts
            if isinstance(p, dict) and p.get("energy_per_site") is not None and int(p.get("n_sites", p.get("N", 0))) > 0
        ]
        if len(pts) < 2:
            continue
        key = (model_name.lower(), tuple(n for n, _ in pts))
        if key in seen_models:
            continue
        seen_models.add(key)
        pts.sort(key=lambda x: x[0])
        tl = r.get("thermodynamic_limit") if isinstance(r.get("thermodynamic_limit"), dict) else {}
        e_inf = tl.get("energy_per_site", r.get("exact_energy_per_site"))
        panels.append((model_name, pts, e_inf))
    if not panels:
        return None
    panels = panels[:3]

    _mpl_style()
    n_panels = len(panels)
    fig, axes = plt.subplots(1, n_panels, figsize=(4.6 * n_panels if n_panels > 1 else 6.8, 3.6))
    if n_panels == 1:
        axes = [axes]

    model_summaries = []
    for idx, (ax, (model_name, pts, e_inf)) in enumerate(zip(axes, panels)):
        inv_n = [1.0 / n for n, _ in pts]
        e_site = [e for _, e in pts]
        clr = HEX_SERIES[idx % len(HEX_SERIES)]
        ax.plot(inv_n, e_site, color=clr, marker="o", markersize=5.8, linewidth=1.6, label=r"DMRG $E(N)/N$")
        for x, y, (n, _) in zip(inv_n, e_site, pts):
            ax.annotate(f"N={n}", (x, y), textcoords="offset points", xytext=(0, 7), ha="center", fontsize=7.6, color=HEX_SLATE)
        if e_inf is not None:
            e_inf_f = float(e_inf)
            ax.plot([0.0, max(inv_n)], [e_inf_f, e_site[0]], color=HEX_TEAL, linestyle="--", linewidth=1.3,
                    label=rf"$E_\infty/N = {e_inf_f:.5f}$ ($J=1$)")
            ax.scatter([0.0], [e_inf_f], color=HEX_ORANGE, s=55, marker="D", zorder=5, label=r"$N \to \infty$ anchor")
        ax.set_xlim(-0.008, max(inv_n) * 1.18)
        ax.set_xlabel(r"Inverse System Size $1/N$")
        ax.set_ylabel(r"Energy per Site $E/N$ ($J = 1$)")
        ax.set_title(f"1D {model_name.upper()} DMRG Scaling")
        ax.grid(True, linestyle=":", zorder=0)
        ax.legend(loc="best", frameon=True, fontsize=7.6)
        model_summaries.append(f"{model_name} (N={','.join(str(n) for n, _ in pts)})")

    fig.tight_layout()
    caption = (
        f"DMRG finite-size energy-per-site scaling in dimensionless coupling units ($J = 1$) across "
        f"{'; '.join(model_summaries)}, extrapolated to the thermodynamic limit ($1/N \\to 0$)."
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
    """Render QEC Logical Error Rate benchmark: log-log threshold-crossing curve
    (LER vs physical error rate p) when multi-p sweeps exist, otherwise log-scale
    bar chart with Wilson CI whiskers (AUD-07)."""
    if not HAS_MPL:
        return None
    qec_sims = [
        r for r in rows
        if str(r.get("kind") or "").lower() in ("qec_memory_sim", "qec_campaign_b")
        and r.get("ler") is not None
    ]
    if not qec_sims:
        return None

    # Check if we have multi-p sweep data across >= 1 code family
    series_by_code: Dict[str, List[Dict[str, Any]]] = {}
    for r in qec_sims:
        p_val = r.get("p_physical", r.get("physical_error_rate"))
        if p_val is None or float(p_val) <= 0:
            continue
        code = str(r.get("code_name") or r.get("best_schedule") or r.get("family") or "QEC").strip()
        d_val = r.get("d") or r.get("distance") or r.get("d_circ")
        if d_val is not None and f"d={int(d_val)}" not in code and f"d{int(d_val)}" not in code.lower() and "[[" not in code:
            code = f"{code} (d={int(d_val)})"
        series_by_code.setdefault(code, []).append(r)

    has_threshold_sweep = any(
        len({round(float(r.get("p_physical", r.get("physical_error_rate"))), 8) for r in pts}) >= 2
        for pts in series_by_code.values()
    )

    _mpl_style()
    if has_threshold_sweep:
        fig, ax = plt.subplots(figsize=(7.6, 3.8))
        markers = ["o", "s", "^", "D", "v", "P", "X"]
        all_p, all_y = [], []
        for idx, (code_lbl, pts) in enumerate(sorted(series_by_code.items())):
            # Deduplicate by p keeping highest-shot run
            by_p: Dict[float, Dict[str, Any]] = {}
            for r in pts:
                pv = float(r.get("p_physical", r.get("physical_error_rate")))
                prev = by_p.get(pv)
                if prev is None or int(r.get("shots") or 0) > int(prev.get("shots") or 0):
                    by_p[pv] = r
            ordered = sorted(by_p.items(), key=lambda kv: kv[0])
            clr = HEX_SERIES[idx % len(HEX_SERIES)]
            mk = markers[idx % len(markers)]

            # Separate nonzero LER points from 0/N upper-bound points
            pos_ps, pos_ys, pos_lo, pos_hi = [], [], [], []
            ub_ps, ub_hi = [], []
            for pv, r in ordered:
                ler_f = float(r["ler"])
                ci_lo = r.get("ci_low")
                ci_hi = r.get("ci_high")
                shots = max(1, int(r.get("shots") or 1000))
                all_p.append(pv)
                if ler_f > 0:
                    pos_ps.append(pv)
                    pos_ys.append(ler_f)
                    lo_e = max(0.0, ler_f - float(ci_lo)) if ci_lo is not None else 0.0
                    hi_e = max(0.0, float(ci_hi) - ler_f) if ci_hi is not None else 0.0
                    pos_lo.append(min(lo_e, ler_f * 0.9))
                    pos_hi.append(hi_e)
                    all_y.append(ler_f)
                else:
                    ub = float(ci_hi) if ci_hi is not None and float(ci_hi) > 0 else (3.0 / shots)
                    ub_ps.append(pv)
                    ub_hi.append(ub)
                    all_y.append(ub)

            if pos_ps:
                ax.errorbar(
                    pos_ps, pos_ys, yerr=[pos_lo, pos_hi],
                    color=clr, marker=mk, markersize=5.8, linewidth=1.7, capsize=3.0,
                    label=code_lbl, zorder=4,
                )
            if ub_ps:
                # Plot 0/N observations at their 95% Wilson upper bound with downward arrow
                yerr_dn = [u * 0.45 for u in ub_hi]
                ax.errorbar(
                    ub_ps, ub_hi, yerr=yerr_dn, uplims=True,
                    fmt=mk, color=clr, markerfacecolor="white", markersize=6.0,
                    linewidth=1.2, capsize=3.0,
                    label=(f"{code_lbl} (0/N 95% UB)" if not pos_ps else None),
                    zorder=4,
                )
                if pos_ps:
                    # Connect with dashed guide line to the adjacent nonzero point
                    comb_p = pos_ps + ub_ps
                    comb_y = pos_ys + ub_hi
                    pairs = sorted(zip(comb_p, comb_y))
                    ax.plot([a for a, _ in pairs], [b for _, b in pairs], color=clr, linestyle=":", linewidth=1.0, alpha=0.65, zorder=3)

        if all_p:
            p_lo, p_hi = min(all_p), max(all_p)
            ax.plot([p_lo * 0.8, p_hi * 1.25], [p_lo * 0.8, p_hi * 1.25], color=HEX_SLATE, linestyle="--", linewidth=1.0, alpha=0.7, label=r"Break-even ($\mathrm{LER} = p$)")
        ax.set_xscale("log")
        ax.set_yscale("log")
        if all_y:
            ax.set_ylim(max(1e-5, min(all_y) * 0.25), min(1.0, max(all_y) * 3.0))
        ax.set_xlabel(r"Physical Error Rate $p$ (log scale)")
        ax.set_ylabel(r"Logical Error Rate $\mathrm{LER}$ (log scale)")
        ax.set_title("Circuit-Level QEC Threshold Scaling (Stim + Decoder)")
        ax.grid(True, which="both", linestyle=":", zorder=0)
        ax.legend(loc="best", frameon=True, fontsize=7.6)
        fig.tight_layout()
        caption = (
            f"Log-log circuit-level QEC logical error rate ($\\mathrm{{LER}}$ vs. physical error rate $p$) across "
            f"{len(series_by_code)} code family/distance curves ({len(qec_sims)} runs) with Wilson 95\\% CI whiskers; "
            "open markers with downward arrows mark zero-failure ($0/N$) 95\\% upper bounds and the dashed diagonal shows break-even ($\\mathrm{LER}=p$)."
        )
        return "fig_qec_benchmark.png", _fig_to_png(fig), caption

    qec_sims = qec_sims[:10]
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
    """Render QEC code rate k/n vs relative distance d/n & magic-state overhead gamma,
    merging identical (k/n, d/n) points and applying deterministic 2D label repulsion (AUD-07)."""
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

    # Group identical (rate, rel_d) coordinates so overlapping markers merge cleanly
    grouped: Dict[Tuple[float, float], List[Dict[str, Any]]] = {}
    for r in uniq[:14]:
        n, k, d = int(r["n"]), int(r["k"]), int(r["d"])
        coord = (round(k / n, 6), round(d / n, 6))
        grouped.setdefault(coord, []).append(r)

    _mpl_style()
    fig, ax = plt.subplots(figsize=(7.6, 4.1))
    points_meta = []
    for (rate, rel_d), group in sorted(grouped.items()):
        fom = max(float(r.get("fom") or (int(r["k"]) * int(r["d"]) ** 2 / int(r["n"]))) for r in group)
        is_ms = any(str(r.get("kind") or "").lower() == "qec_magic_state_search" for r in group)
        clr = HEX_ORANGE if is_ms else HEX_NAVY
        mk = "^" if is_ms else "o"
        ax.scatter([rate], [rel_d], s=max(55, min(260, fom * 42)), color=clr, marker=mk, edgecolor=HEX_INK, alpha=0.88, zorder=4)
        names = []
        for r in group:
            n, k, d = int(r["n"]), int(r["k"]), int(r["d"])
            raw_name = str(r.get("code_name") or "code").strip()
            short_n = raw_name.split("[[")[0].strip()
            if short_n not in names:
                names.append(short_n)
        n0, k0, d0 = int(group[0]["n"]), int(group[0]["k"]), int(group[0]["d"])
        lbl = " / ".join(names[:2]) + (f" (+{len(names)-2})" if len(names) > 2 else "")
        lbl = f"{lbl} [[{n0},{k0},{d0}]]"
        gammas = [float(r["gamma"]) for r in group if r.get("gamma") is not None]
        if gammas:
            lbl += f" ($\\gamma$={min(gammas):.2f})"
        points_meta.append([rate, rel_d, lbl])

    xs_all = [p[0] for p in points_meta]
    ys_all = [p[1] for p in points_meta]
    x_span = max(0.05, max(xs_all) - min(xs_all))
    y_span = max(0.05, max(ys_all) - min(ys_all))
    x_lo = max(0.0, min(xs_all) - 0.14 * x_span)
    x_hi = max(xs_all) + 0.48 * x_span
    y_lo = max(0.0, min(ys_all) - 0.22 * y_span)
    y_hi = max(ys_all) + 0.30 * y_span
    ax.set_xlim(x_lo, x_hi)
    ax.set_ylim(y_lo, y_hi)

    # Deterministic 2D text-width-aware box-repulsion loop in normalized axes
    # coordinates so zero labels overlap (BRW-02). Each entry stores:
    # [x_left, y_center, ux, uy, box_w, box_h, lbl].
    pts_sorted = sorted(points_meta, key=lambda p: (p[0], p[1]))
    nx_span = max(1e-6, x_hi - x_lo)
    ny_span = max(1e-6, y_hi - y_lo)
    lpos = []
    for idx, (rx, ry, lbl) in enumerate(pts_sorted):
        ux = (rx - x_lo) / nx_span
        uy = (ry - y_lo) / ny_span
        # Estimate normalized box width from character count (fontsize=7.0 on 7.6 in wide axes)
        clean_len = len(lbl.replace("$\\gamma$", "g"))
        bw = min(0.56, max(0.18, clean_len * 0.0118 + 0.045))
        bh = 0.095
        # Place rightmost labels to the left of their marker if they would clip the right edge
        if ux + 0.03 + bw > 0.97:
            lx = max(0.02, ux - 0.03 - bw)
        else:
            lx = max(0.02, min(0.97 - bw, ux + 0.025))
        ly = min(0.91, max(0.08, uy + (0.09 if idx % 2 == 0 else -0.10)))
        lpos.append([lx, ly, ux, uy, bw, bh, lbl])

    pad_x, pad_y = 0.015, 0.018
    for _ in range(120):
        moved = False
        for i in range(len(lpos)):
            xi, yi, _, _, wi, hi, _ = lpos[i]
            for j in range(i + 1, len(lpos)):
                xj, yj, _, _, wj, hj, _ = lpos[j]
                # True bounding-box overlap test using left/right edges & center-y
                overlap_x = min(xi + wi, xj + wj) - max(xi, xj) + pad_x
                overlap_y = (hi + hj) * 0.5 + pad_y - abs(yi - yj)
                if overlap_x > 0 and overlap_y > 0:
                    push_y = overlap_y * 0.55 + 0.008
                    if yi <= yj:
                        lpos[i][1] = max(0.06, yi - push_y)
                        lpos[j][1] = min(0.93, yj + push_y)
                    else:
                        lpos[i][1] = min(0.93, yi + push_y)
                        lpos[j][1] = max(0.06, yj - push_y)
                    # Gentle horizontal nudge if vertical bounds are saturated
                    if lpos[i][1] <= 0.07 or lpos[j][1] >= 0.92 or lpos[j][1] <= 0.07 or lpos[i][1] >= 0.92:
                        push_x = min(0.04, overlap_x * 0.35)
                        if xi <= xj:
                            lpos[i][0] = max(0.01, xi - push_x)
                            lpos[j][0] = min(0.98 - wj, xj + push_x)
                        else:
                            lpos[j][0] = max(0.01, xj - push_x)
                            lpos[i][0] = min(0.98 - wi, xi + push_x)
                    moved = True
            # Also keep label boxes clear of all scatter markers
            for k in range(len(lpos)):
                mx, my = lpos[k][2], lpos[k][3]
                if (lpos[i][0] - 0.025) <= mx <= (lpos[i][0] + wi + 0.025) and abs(lpos[i][1] - my) < (hi * 0.5 + 0.032):
                    lpos[i][1] = min(0.93, lpos[i][1] + 0.045) if lpos[i][1] >= my else max(0.06, lpos[i][1] - 0.045)
                    moved = True
        if not moved:
            break

    for lx, ly, ux, uy, _bw, _bh, lbl in lpos:
        tx = x_lo + lx * nx_span
        ty = y_lo + ly * ny_span
        rx = x_lo + ux * nx_span
        ry = y_lo + uy * ny_span
        ax.annotate(
            lbl,
            xy=(rx, ry),
            xytext=(tx, ty),
            ha="left",
            va="center",
            fontsize=7.0,
            color=HEX_INK,
            bbox={"boxstyle": "round,pad=0.18", "fc": "white", "ec": HEX_GRID, "alpha": 0.92},
            arrowprops={"arrowstyle": "-", "color": HEX_SLATE, "lw": 0.65, "shrinkA": 2, "shrinkB": 4},
            zorder=5,
        )

    ax.set_xlabel(r"Encoding Rate $k / n$")
    ax.set_ylabel(r"Relative Distance $d / n$")
    ax.set_title(r"QEC Code Space: Rate ($k/n$) vs. Relative Distance ($d/n$)")
    ax.grid(True, linestyle=":", zorder=0)
    fig.tight_layout()
    caption = (
        f"Rate-distance profile across {len(uniq)} evaluated QEC codes ({len(grouped)} distinct $(k/n, d/n)$ coordinates) "
        r"and verified magic-state factories (circles sized by $k d^2 / n$; triangles: verified triorthogonal factories)."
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
