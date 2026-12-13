'use client';

import React, { useId } from 'react';
import { ProvenanceBadge, type ProvenanceKind } from '@/components/common/ProvenanceBadge';
import { formatCI, formatDeltaMHa, formatLER, isFiniteNumber } from '@/lib/format-science';

export interface QuantileDotplotProps {
  label: string;
  estimate: number;
  ciLow: number;
  ciHigh: number;
  ciLevel?: number;
  unit?: 'ler' | 'mHa';
  threshold?: number;
  thresholdLabel?: string;
  provenance?: ProvenanceKind;
  runId?: string;
  onInspectRun?: (runId: string) => void;
  dotCount?: number;
}

/**
 * Inverse standard normal CDF (Acklam rational approximation) for deterministic
 * 20-dot quantile dotplots (Kay et al., CHI 2016) representing 95% CI uncertainty.
 */
function normalInvCDF(p: number): number {
  const clamped = Math.min(1 - 1e-9, Math.max(1e-9, p));
  const a1 = -3.969683028665376e1;
  const a2 = 2.209460984245205e2;
  const a3 = -2.759285104469687e2;
  const a4 = 1.383577518672690e2;
  const a5 = -3.066479806614716e1;
  const a6 = 2.506628277459239e0;
  const b1 = -5.447609879822406e1;
  const b2 = 1.615858368580409e2;
  const b3 = -1.556989798598866e2;
  const b4 = 6.680131188771972e1;
  const b5 = -1.328068155288572e1;
  const c1 = -7.784894002430293e-3;
  const c2 = -3.223964580411365e-1;
  const c3 = -2.400758277161838e0;
  const c4 = -2.549732539343734e0;
  const c5 = 4.374664141464968e0;
  const c6 = 2.938163982698783e0;
  const d1 = 7.784695709041462e-3;
  const d2 = 3.224671290700398e-1;
  const d3 = 2.445134137142996e0;
  const d4 = 3.754408661907416e0;
  const pLow = 0.02425;
  const pHigh = 1 - pLow;
  if (clamped < pLow) {
    const q = Math.sqrt(-2 * Math.log(clamped));
    return (((((c1 * q + c2) * q + c3) * q + c4) * q + c5) * q + c6) / ((((d1 * q + d2) * q + d3) * q + d4) * q + 1);
  }
  if (clamped <= pHigh) {
    const q = clamped - 0.5;
    const r = q * q;
    return (((((a1 * r + a2) * r + a3) * r + a4) * r + a5) * r + a6) * q / (((((b1 * r + b2) * r + b3) * r + b4) * r + b5) * r + 1);
  }
  const q = Math.sqrt(-2 * Math.log(1 - clamped));
  return -(((((c1 * q + c2) * q + c3) * q + c4) * q + c5) * q + c6) / ((((d1 * q + d2) * q + d3) * q + d4) * q + 1);
}

/**
 * QuantileDotplot renders a finite-sample uncertainty distribution as discrete
 * equal-probability quantile dots over a 95% confidence interval (P5.1).
 */
export function QuantileDotplot({
  label,
  estimate,
  ciLow,
  ciHigh,
  ciLevel = 0.95,
  unit = 'ler',
  threshold,
  thresholdLabel = 'target',
  provenance = 'estimated',
  runId,
  onInspectRun,
  dotCount = 20,
}: QuantileDotplotProps) {
  const titleId = useId();
  const descId = useId();

  const valid = isFiniteNumber(estimate) && isFiniteNumber(ciLow) && isFiniteNumber(ciHigh) && ciHigh >= ciLow;
  if (!valid) {
    return (
      <div
        data-testid="quantile-dotplot-empty"
        className="rounded-row border border-border bg-card p-3 text-caption text-muted"
      >
        {label}: finite uncertainty bounds unavailable.
      </div>
    );
  }

  const resolvedLevel = isFiniteNumber(ciLevel) && ciLevel > 0 && ciLevel < 1 ? ciLevel : 0.95;
  const pctLabel = Math.round(resolvedLevel * 100);
  const zScore = Math.max(0.5, normalInvCDF(0.5 + resolvedLevel / 2));
  const nDots = Math.max(5, Math.min(40, Math.round(dotCount)));
  const halfWidth = Math.max((ciHigh - ciLow) / 2, 1e-9);
  const sigma = halfWidth / zScore;
  const rawSamples = Array.from({ length: nDots }, (_, i) => {
    const q = (i + 0.5) / nDots;
    const v = estimate + sigma * normalInvCDF(q);
    return unit === 'ler' ? Math.max(0, v) : v;
  });

  const minDomain = Math.min(ciLow, ...rawSamples, ...(isFiniteNumber(threshold) ? [threshold] : []));
  const maxDomain = Math.max(ciHigh, ...rawSamples, ...(isFiniteNumber(threshold) ? [threshold] : []));
  const span = Math.max(maxDomain - minDomain, 1e-9);
  const pad = span * 0.1;
  const lo = unit === 'ler' ? Math.max(0, minDomain - pad) : minDomain - pad;
  const hi = maxDomain + pad;

  const width = 320;
  const height = 74;
  const left = 14;
  const right = width - 14;
  const scaleX = (v: number) => left + ((v - lo) / Math.max(hi - lo, 1e-9)) * (right - left);

  // Bin dots into discrete x-columns so stacked quantile dots never overlap.
  const radius = 3.5;
  const binWidth = radius * 2.2;
  const bins = new Map<number, number>();
  const plotted = rawSamples.map((v) => {
    const x = scaleX(v);
    const b = Math.round(x / binWidth);
    const stack = bins.get(b) ?? 0;
    bins.set(b, stack + 1);
    return { v, x: b * binWidth, y: 44 - stack * (radius * 2.15) };
  });

  const summary =
    unit === 'mHa'
      ? `${formatDeltaMHa(estimate, halfWidth)} (${pctLabel}% CI [${ciLow.toFixed(2)}, ${ciHigh.toFixed(2)}] mHa)`
      : `LER ${formatLER(estimate)}, ${formatCI(ciLow, ciHigh, resolvedLevel)}`;

  return (
    <figure
      data-testid="quantile-dotplot"
      className="rounded-row border border-border bg-surface p-3 space-y-2"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <figcaption className="text-label font-semibold text-text">{label}</figcaption>
          <ProvenanceBadge kind={provenance} />
        </div>
        <div className="flex items-center gap-2 font-mono text-caption tabular-nums text-muted">
          <span>{summary}</span>
          {runId &&
            (onInspectRun ? (
              <button
                type="button"
                onClick={() => onInspectRun(runId)}
                className="rounded-capsule border border-border-strong bg-card px-2 py-0.5 text-caption text-info-ink hover:bg-info-wash focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-info-ink"
              >
                run {runId.slice(0, 12)}
              </button>
            ) : (
              <span className="rounded-capsule border border-border bg-card px-2 py-0.5 text-caption text-text">
                run {runId.slice(0, 12)}
              </span>
            ))}
        </div>
      </div>

      <svg
        role="img"
        aria-labelledby={titleId}
        aria-describedby={descId}
        viewBox={`0 0 ${width} ${height}`}
        className="w-full h-20 overflow-visible"
      >
        <title id={titleId}>{label} quantile dotplot</title>
        <desc id={descId}>
          {nDots} equal-probability quantile dots representing {summary}
          {isFiniteNumber(threshold) ? ` compared against ${thresholdLabel} ${threshold}` : ''}.
        </desc>

        {/* Axis baseline */}
        <line x1={left} y1={52} x2={right} y2={52} stroke="currentColor" strokeOpacity={0.25} strokeWidth={1} />

        {/* 95% confidence interval gradient bar */}
        <rect
          x={scaleX(ciLow)}
          y={49}
          width={Math.max(2, scaleX(ciHigh) - scaleX(ciLow))}
          height={6}
          rx={3}
          className="fill-info-wash stroke-info-edge"
          strokeWidth={1}
        />

        {/* Point estimate marker */}
        <line
          x1={scaleX(estimate)}
          y1={46}
          x2={scaleX(estimate)}
          y2={58}
          className="stroke-info-ink"
          strokeWidth={2}
        />

        {/* Optional scientific target threshold (e.g. 1.6 mHa chemical accuracy or baseline LER) */}
        {isFiniteNumber(threshold) && (
          <g>
            <line
              x1={scaleX(threshold)}
              y1={8}
              x2={scaleX(threshold)}
              y2={58}
              className="stroke-warning-ink"
              strokeDasharray="3 2"
              strokeWidth={1.5}
            />
            <text
              x={scaleX(threshold)}
              y={69}
              textAnchor="middle"
              className="fill-warning-ink font-mono text-caption"
            >
              {thresholdLabel}
            </text>
          </g>
        )}

        {/* Quantile dots */}
        {plotted.map((pt, idx) => (
          <circle
            key={idx}
            cx={pt.x}
            cy={Math.max(radius + 2, pt.y)}
            r={radius}
            className="fill-info-ink"
            fillOpacity={0.82}
          />
        ))}
      </svg>
    </figure>
  );
}
