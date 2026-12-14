'use client';

import React, { useEffect, useMemo, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { EmptyState } from '@/components/ui/EmptyState';
import { fetchQecRuns, type QecRunRecord } from '@/domain/research';
import { formatLER } from '@/lib/format-science';

/**
 * Non-chemistry 3D-mode stand-in for a QEC campaign: a measured LER terrain
 * over (physical error p, code distance d). Every cell is an inverse-distance
 * interpolation of settled `qec_runs`; the panel never extrapolates or invents
 * a point when a campaign has no measured runs.
 */
export function QecLerTerrain({ sessionId, target }: { sessionId?: string; target?: string }) {
  const [runs, setRuns] = useState<QecRunRecord[]>([]);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    if (!sessionId) return;
    let live = true;
    void fetchQecRuns({ session_id: sessionId, limit: 200 })
      .then((list) => { if (live) setRuns(list.filter((r) => r.shots > 0 && r.logical_error_rate > 0)); })
      .finally(() => { if (live) setLoading(false); });
    return () => { live = false; };
  }, [sessionId]);

  const effDist = (r: QecRunRecord) => {
    const dCirc = (r as QecRunRecord & { d_circ?: number }).d_circ;
    if (Number.isFinite(r.d_proved) && r.d_proved > 0) return r.d_proved;
    if (typeof dCirc === 'number' && Number.isFinite(dCirc) && dCirc > 0) return dCirc;
    return 0;
  };
  const measured = useMemo(() => runs.filter((r) => Number.isFinite(r.p_physical) && effDist(r) > 0), [runs]);
  const bounds = useMemo(() => {
    if (measured.length === 0) return null;
    const ps = measured.map((r) => r.p_physical);
    const ds = measured.map((r) => effDist(r));
    const pMin = Math.min(...ps), pMax = Math.max(...ps);
    const dMin = Math.min(...ds), dMax = Math.max(...ds);
    return {
      pMin: pMin === pMax ? pMin * 0.8 : pMin,
      pMax: pMin === pMax ? pMax * 1.2 : pMax,
      dMin: dMin === dMax ? Math.max(1, dMin - 1) : dMin,
      dMax: dMin === dMax ? dMax + 1 : dMax,
    };
  }, [measured]);

  const W = 720;
  const H = 320;
  const rows = 10;
  const cols = 18;

  const cells = useMemo(() => {
    if (!bounds) return [] as Array<{ p: number; d: number; ler: number | null; x: number; y: number }>;
    const out: Array<{ p: number; d: number; ler: number | null; x: number; y: number }> = [];
    for (let iy = 0; iy < rows; iy += 1) {
      for (let ix = 0; ix < cols; ix += 1) {
        const p = bounds.pMin + ((ix + 0.5) / cols) * (bounds.pMax - bounds.pMin);
        const d = bounds.dMin + ((iy + 0.5) / rows) * (bounds.dMax - bounds.dMin);
        let wsum = 0;
        let vsum = 0;
        for (const r of measured) {
          const dp = (p - r.p_physical) / Math.max(bounds.pMax - bounds.pMin, 1e-9);
          const dd = (d - effDist(r)) / Math.max(bounds.dMax - bounds.dMin, 1e-9);
          const w = 1 / (dp * dp + dd * dd + 1e-4);
          wsum += w; vsum += w * Math.log10(r.logical_error_rate);
        }
        const ler = wsum > 0 ? 10 ** (vsum / wsum) : null;
        out.push({ p, d, ler, x: (ix + 0.5) * (W / cols), y: (iy + 0.5) * (H / rows) });
      }
    }
    return out;
  }, [bounds, measured]);

  const lerRange = useMemo(() => {
    const vals = cells.map((c) => c.ler).filter((v): v is number => v != null && v > 0);
    if (vals.length === 0) return null;
    return { min: Math.min(...vals), max: Math.max(...vals) };
  }, [cells]);

  if (!sessionId) {
    return <EmptyState title="No campaign session">Select a QEC campaign to read its settled runs.</EmptyState>;
  }
  if (loading && measured.length === 0) {
    return <div className="p-6 text-label text-muted">Loading settled QEC runs…</div>;
  }
  if (measured.length === 0) {
    return (
      <EmptyState title="No measured QEC runs">
        The terrain is drawn only from settled runs with a positive LER. Record a run for {target || 'this campaign'}; nothing is synthesized.
      </EmptyState>
    );
  }

  return (
    <div className="space-y-2 rounded-card border border-border bg-surface p-3" data-testid="qec-ler-terrain">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Logical-error terrain over (p, d)</div>
          <div className="text-caption text-muted">
            {measured.length} settled run{measured.length === 1 ? '' : 's'} · inverse-distance interpolation inside the measured box only
          </div>
        </div>
        <Badge tone="info">non-chemistry 3D mode</Badge>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" role="img" aria-label="Measured logical error rate terrain over physical error and code distance">
        <rect x={0} y={0} width={W} height={H} className="fill-card" />
        {cells.map((c, i) => {
          if (c.ler == null || !lerRange) return null;
          const t = lerRange.max > lerRange.min
            ? (Math.log10(c.ler) - Math.log10(lerRange.min)) / (Math.log10(lerRange.max) - Math.log10(lerRange.min))
            : 0.5;
          return (
            <rect
              key={i}
              x={c.x - W / cols / 2}
              y={c.y - H / rows / 2}
              width={W / cols + 0.5}
              height={H / rows + 0.5}
              fill="#22d3ee"
              fillOpacity={0.08 + 0.72 * t}
            />
          );
        })}
        {measured.map((r, i) => {
          if (!bounds) return null;
          const dVal = effDist(r);
          const x = ((r.p_physical - bounds.pMin) / Math.max(bounds.pMax - bounds.pMin, 1e-9)) * W;
          const y = H - ((dVal - bounds.dMin) / Math.max(bounds.dMax - bounds.dMin, 1e-9)) * H;
          return (
            <g key={r.run_id}>
              <circle cx={x} cy={y} r={4} className="fill-warning" stroke="currentColor" strokeOpacity="0.8" />
              <text x={x + 6} y={y - 5} className="fill-current text-caption font-mono">
                {formatLER(r.logical_error_rate)}
              </text>
              <title>{`${r.code_family} d=${dVal} p=${r.p_physical} LER=${formatLER(r.logical_error_rate)} (${r.decoder})`}</title>
              {i === measured.length - 1 && (
                <text x={W - 8} y={14} textAnchor="end" className="fill-current text-caption font-mono">LER (log color)</text>
              )}
            </g>
          );
        })}
        <text x={8} y={H - 6} className="fill-current text-caption font-mono">p ↑ →</text>
        <text x={8} y={12} className="fill-current text-caption font-mono">d {bounds?.dMin}–{bounds?.dMax}</text>
      </svg>
      <ul className="grid grid-cols-1 sm:grid-cols-2 gap-1 text-caption font-mono text-muted">
        {measured.slice(0, 6).map((r) => (
          <li key={r.run_id} className="rounded-control border border-border bg-card px-2 py-1">
            {r.code_family} · d={effDist(r)} · p={r.p_physical} · {r.decoder} · {formatLER(r.logical_error_rate)}
          </li>
        ))}
      </ul>
    </div>
  );
}
