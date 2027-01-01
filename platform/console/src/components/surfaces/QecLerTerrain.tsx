'use client';

import React, { useEffect, useMemo, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { Select } from '@/components/ui/Forms';
import { fetchQecRuns, type QecRunRecord } from '@/domain/research';
import { formatLER } from '@/lib/format-science';

const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));

/**
 * Non-chemistry 3D-mode stand-in for a QEC campaign: a measured LER terrain
 * over (physical error p, code distance d). Every cell is an inverse-distance
 * interpolation of settled `qec_runs`; the panel never extrapolates or invents
 * a point when a campaign has no measured runs.
 */
export function QecLerTerrain({ sessionId, target }: { sessionId?: string; target?: string }) {
  const [runs, setRuns] = useState<QecRunRecord[]>([]);
  const [loading, setLoading] = useState(false);
  const [selectedFamily, setSelectedFamily] = useState<string>('auto');
  const [showBloodTerrain, setShowBloodTerrain] = useState(false);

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
  const allMeasured = useMemo(() => runs.filter((r) => Number.isFinite(r.p_physical) && effDist(r) > 0), [runs]);
  const families = useMemo(() => {
    const counts = new Map<string, number>();
    for (const r of allMeasured) {
      const fam = r.code_family || 'css';
      counts.set(fam, (counts.get(fam) ?? 0) + 1);
    }
    return [...counts.entries()].sort((a, b) => b[1] - a[1]);
  }, [allMeasured]);
  const activeFamily = selectedFamily === 'auto' ? (families[0]?.[0] ?? 'all') : selectedFamily;
  const measured = useMemo(
    () => (activeFamily === 'all' ? allMeasured : allMeasured.filter((r) => (r.code_family || 'css') === activeFamily)),
    [allMeasured, activeFamily],
  );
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
  const H = 340;
  const PAD_L = 56;
  const PAD_R = 96;
  const PAD_T = 28;
  const PAD_B = 38;
  const plotW = W - PAD_L - PAD_R;
  const plotH = H - PAD_T - PAD_B;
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
        out.push({
          p,
          d,
          ler,
          x: PAD_L + (ix + 0.5) * (plotW / cols),
          y: PAD_T + plotH - (iy + 0.5) * (plotH / rows),
        });
      }
    }
    return out;
  }, [bounds, measured, plotW, plotH]);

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
            {measured.length} settled run{measured.length === 1 ? '' : 's'} ({activeFamily}) · inverse-distance interpolation inside measured family box
          </div>
        </div>
        <div className="flex items-center gap-2">
          {families.length > 1 && (
            <Select
              label="Filter QEC terrain code family"
              hideLabel
              value={activeFamily}
              onChange={(e) => setSelectedFamily(e.target.value)}
              options={[
                ...families.map(([fam, count]) => ({ value: fam, label: `${fam} (${count})` })),
                { value: 'all', label: `all families (${allMeasured.length})` },
              ]}
            />
          )}
          <Badge tone="info">non-chemistry 3D mode</Badge>
        </div>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" role="img" aria-label="Measured logical error rate terrain over physical error and code distance">
        <rect x={0} y={0} width={W} height={H} className="fill-card" />
        <rect x={PAD_L} y={PAD_T} width={plotW} height={plotH} fill="none" stroke="var(--color-border)" strokeWidth="1" />
        {cells.map((c, i) => {
          if (c.ler == null || !lerRange) return null;
          const t = lerRange.max > lerRange.min
            ? (Math.log10(c.ler) - Math.log10(lerRange.min)) / (Math.log10(lerRange.max) - Math.log10(lerRange.min))
            : 0.5;
          return (
            <rect
              key={i}
              x={c.x - plotW / cols / 2}
              y={c.y - plotH / rows / 2}
              width={plotW / cols + 0.6}
              height={plotH / rows + 0.6}
              fill="#22d3ee"
              fillOpacity={0.08 + 0.72 * t}
            />
          );
        })}
        {measured.map((r) => {
          if (!bounds) return null;
          const dVal = effDist(r);
          const x = PAD_L + ((r.p_physical - bounds.pMin) / Math.max(bounds.pMax - bounds.pMin, 1e-9)) * plotW;
          const y = PAD_T + plotH - ((dVal - bounds.dMin) / Math.max(bounds.dMax - bounds.dMin, 1e-9)) * plotH;
          const labelLeft = x > PAD_L + plotW - 70;
          const labelBelow = y < PAD_T + 18;
          return (
            <g key={r.run_id}>
              <circle cx={x} cy={y} r={4.5} className="fill-warning" stroke="currentColor" strokeOpacity="0.85" />
              <text
                x={labelLeft ? x - 7 : x + 7}
                y={labelBelow ? y + 14 : y - 6}
                textAnchor={labelLeft ? 'end' : 'start'}
                className="fill-current text-caption font-mono"
              >
                {formatLER(r.logical_error_rate)}
              </text>
              <title>{`${r.code_family} d=${dVal} p=${r.p_physical} LER=${formatLER(r.logical_error_rate)} (${r.decoder})`}</title>
            </g>
          );
        })}
        {/* Explicit axis ticks & log-scale colorbar */}
        {bounds && (
          <>
            <text x={PAD_L} y={H - 12} className="fill-current text-caption font-mono">p={bounds.pMin}</text>
            <text x={PAD_L + plotW / 2} y={H - 12} textAnchor="middle" className="fill-current text-caption font-mono">Physical error rate p →</text>
            <text x={PAD_L + plotW} y={H - 12} textAnchor="end" className="fill-current text-caption font-mono">p={bounds.pMax}</text>
            <text x={PAD_L - 8} y={PAD_T + plotH} textAnchor="end" className="fill-current text-caption font-mono">d={bounds.dMin}</text>
            <text x={PAD_L - 8} y={PAD_T + 6} textAnchor="end" className="fill-current text-caption font-mono">d={bounds.dMax}</text>
          </>
        )}
        {lerRange && (
          <g>
            <text x={PAD_L + plotW + 14} y={PAD_T + 8} className="fill-current text-caption font-mono">log LER</text>
            {[0, 0.25, 0.5, 0.75, 1].map((frac, idx) => (
              <rect
                key={idx}
                x={PAD_L + plotW + 14}
                y={PAD_T + 18 + (4 - idx) * 18}
                width={12}
                height={18}
                fill="#22d3ee"
                fillOpacity={0.08 + 0.72 * frac}
              />
            ))}
            <text x={PAD_L + plotW + 30} y={PAD_T + 28} className="fill-current text-caption font-mono">{formatLER(lerRange.max)}</text>
            <text x={PAD_L + plotW + 30} y={PAD_T + 106} className="fill-current text-caption font-mono">{formatLER(lerRange.min)}</text>
          </g>
        )}
      </svg>
      <ul className="grid grid-cols-1 sm:grid-cols-2 gap-1 text-caption font-mono text-muted">
        {measured.slice(0, 6).map((r) => (
          <li key={r.run_id} className="rounded-control border border-border bg-card px-2 py-1">
            {r.code_family} · d={effDist(r)} · p={r.p_physical} · {r.decoder} · {formatLER(r.logical_error_rate)}
          </li>
        ))}
      </ul>
      <div className="pt-2 border-t border-border space-y-2">
        <Button variant="secondary" size="compact" onClick={() => setShowBloodTerrain((v) => !v)}>
          {showBloodTerrain ? 'Hide Blood WebGPU Cividis Terrain' : 'Open Blood WebGPU Cividis Terrain'}
        </Button>
        {showBloodTerrain && (
          <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood WebGPU QEC terrain…</div>}>
            <LazyBloodShaderViewport
              defaultShader="qec_ler_terrain"
              compact
              initialParams={{
                meas_p: measured[0]?.p_physical ?? 0.005,
                meas_d: measured[0] ? effDist(measured[0]) : 5,
                null_mask: 0,
              }}
            />
          </React.Suspense>
        )}
      </div>
    </div>
  );
}
