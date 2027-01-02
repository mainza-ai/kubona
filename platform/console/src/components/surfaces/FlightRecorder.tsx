'use client';

import React, { useState, useEffect, useMemo, Suspense, lazy } from 'react';
import { 
  Play, Pause, RotateCcw, CheckCircle, Sparkles, ChevronDown, ChevronUp, FileCode
} from 'lucide-react';
import { Loop, LedgerEvent, CampaignState } from '@/types';
import { LoopControlList } from '@/components/common/LoopControlList';
import { Chart } from '@/components/data/LazyChart';
import { fetchEventsResult } from '@/lib/api';
import type { ChartSpec } from '@/components/data/chart';
import { SessionPortability } from '@/components/common/SessionPortability';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { LedgerVerifyPanel } from '@/components/common/LedgerVerifyPanel';
import { FlightRecorderCard } from '@/components/FlightRecorderCard';
import { probeBloodVisualCapability } from '@/lib/blood-capability';
import type { BloodOtelTelemetry } from '@/lib/blood-visual';
import { formatDecimal } from '@/lib/format-science';

const LazyBloodShaderViewport = lazy(() => import('@/components/common/BloodShaderViewport'));

interface FlightRecorderProps {
  loops?: Loop[];
  events?: LedgerEvent[];
  sessionId?: string | null;
  campaign?: CampaignState | null;
  onLoopsChanged?: () => void;
  onSessionImported?: (sessionId: string, replayed: boolean) => void;
}

interface StoryMilestone {
  step: number;
  title: string;
  verdict: 'keep' | 'discard' | 'baseline';
  summary: string;
  metric: number;
  deltaMHa: number;
  codeDiff?: string;
}

export function FlightRecorder({ loops = [], events = [], sessionId, campaign, onLoopsChanged, onSessionImported }: FlightRecorderProps) {
  const [olderEvents, setOlderEvents] = useState<LedgerEvent[]>([]);
  const [historyBusy, setHistoryBusy] = useState(false);
  const history = (() => {
    const byId = new Map<number, LedgerEvent>();
    for (const event of [...events, ...olderEvents]) byId.set(event.id, event);
    return Array.from(byId.values()).sort((a, b) => a.id - b.id);
  })();
  const loadOlderEvents = async () => {
    if (!sessionId || history.length === 0 || historyBusy) return;
    setHistoryBusy(true);
    try {
      const result = await fetchEventsResult(sessionId, Math.min(...history.map((event) => event.id)));
      if (result.ok) setOlderEvents((previous) => [...previous, ...result.data]);
    } finally {
      setHistoryBusy(false);
    }
  };
  const [isPlaying, setIsPlaying] = useState(false);
  const [currentStepIndex, setCurrentStepIndex] = useState(Number.MAX_SAFE_INTEGER);
  const [showCodeDiff, setShowCodeDiff] = useState(false);
  const [isStepping, setIsStepping] = useState(false);
  const [historyFilter, setHistoryFilter] = useState('');
  const [expandedEventId, setExpandedEventId] = useState<number | null>(null);
  const [otelTelemetry, setOtelTelemetry] = useState<BloodOtelTelemetry | null>(null);

  useEffect(() => {
    let active = true;
    void probeBloodVisualCapability().then(async (supported) => {
      if (!active || !supported) return;
      try {
        const { fetchBloodOtelTelemetry } = await import('@/lib/blood-visual');
        const tel = await fetchBloodOtelTelemetry();
        if (active && tel.ok) setOtelTelemetry(tel);
      } catch {
        // leave null on offline
      }
    });
    return () => {
      active = false;
    };
  }, []);

  const trajectory = campaign?.trajectory;
  const fciEnergy = campaign?.classical_anchor?.fci_exact_energy;
  const anchorComputed = campaign?.classical_anchor?.anchor_computed === true;
  const chemLimit = campaign?.classical_anchor?.chemical_accuracy_limit ?? 1.6;
  const targetSystem = campaign?.target_system || 'H₂';
  const ansatzFamily = campaign?.quantum_factors?.ansatz_family || 'TwoLocal';
  // F-27: a QEC/ML/math campaign has no molecular trajectory or FCI anchor;
  // never render chemistry labels for it.
  const isChemistryCampaign = Boolean(
    campaign?.quantum_factors || campaign?.classical_anchor || trajectory !== undefined,
  );

  // Dynamic narrative milestones derived from campaign trajectory and Karpathy loops
  const milestones: StoryMilestone[] = useMemo(() => {
    // Chemical Accuracy labels require a computed anchor — without one every
    // Δ is UNVERIFIED (-1), never a breakthrough.
    const anchorKnown = anchorComputed && typeof fciEnergy === 'number' && Number.isFinite(fciEnergy);
    if (trajectory && trajectory.length > 0) {
      const fci = anchorKnown ? (fciEnergy as number) : null;
      return trajectory.map((t, idx) => {
        const energyFinite = typeof t.energy === 'number' && Number.isFinite(t.energy);
        const deltaMHa = anchorKnown && energyFinite && fci != null ? Math.abs(t.energy - fci) * 1000 : -1;
        const isDiscard = t.watchdog?.toUpperCase().includes('TRIP') || t.watchdog?.toUpperCase().includes('DISCARD');
        const isBaseline = idx === 0;
        const isBreakthrough = anchorKnown && deltaMHa >= 0 && deltaMHa <= chemLimit;
        // Measured points (Source == "measured", e.g. Krylov energies folded
        // from real jobs) are observations, not optimizer steps: label them
        // as such so they never read as variational convergence. The
        // watchdog prefix is the legacy signal; Source wins when present.
        const isMeasured =
          (t as { source?: string }).source === 'measured' ||
          ((t as { source?: string }).source !== 'synthesized' &&
            (t.watchdog || '').toLowerCase().startsWith('measured'));

        let title = `Variational Optimization Step ${t.step}`;
        let verdict: 'keep' | 'discard' | 'baseline' = 'keep';
        if (isMeasured) {
          title = `Measured Point ${t.step} (${t.watchdog})`;
        } else if (isBaseline) {
          title = `Baseline ${targetSystem} Hypothesis`;
          verdict = 'baseline';
        } else if (isDiscard) {
          title = 'Ansatz Mutation Discarded';
          verdict = 'discard';
        } else if (isBreakthrough) {
          title = 'Chemical Accuracy Achieved';
          verdict = 'keep';
        }

        const summary = isMeasured
          ? `Directly measured energy ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha from job execution (${t.watchdog}) — an observation, not an optimizer step.`
          : isBaseline
          ? `Initial parameterized ansatz evaluated for ${targetSystem}. Baseline energy: ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha.`
          : isDiscard
          ? `Disconfirmation Officer triggered watchdog (${t.watchdog}). Mutation discarded to prevent barren plateau.`
          : isBreakthrough
          ? `Energy converged to ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha. Discrepancy against exact FCI is within ${deltaMHa >= 0 ? deltaMHa.toFixed(2) : 'UNVERIFIED'} mHa chemical threshold.`
          : `Ansatz parameter vector updated. Energy lowered to ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha (grad norm: ${typeof t.grad_norm === 'number' && Number.isFinite(t.grad_norm) ? t.grad_norm.toFixed(4) : 'UNVERIFIED'}).`;

        const thetaStr = t.theta && t.theta.length > 0
          ? t.theta.map((v) => (typeof v === 'number' && Number.isFinite(v) ? v.toFixed(3) : 'UNVERIFIED')).join(', ')
          : 'not recorded';

        const codeDiff = isMeasured
          ? `  # Measured observation (${t.watchdog})\n+ E = ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha (Δ = ${deltaMHa >= 0 ? deltaMHa.toFixed(2) : 'UNVERIFIED'} mHa)\n+ no optimizer state: not a gradient step`
          : isBaseline
          ? `+ # Initial Ansatz: ${ansatzFamily}\n+ theta = [${thetaStr}]\n+ E_init = ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha`
          : isDiscard
          ? `- # Watchdog trip: ${t.watchdog}\n- Reverted parameters\n+ Retained stable prior manifold`
          : `  # Gradient Step ${t.step}\n- grad_norm: ${typeof t.grad_norm === 'number' && Number.isFinite(t.grad_norm) ? t.grad_norm.toFixed(4) : 'UNVERIFIED'}\n+ theta = [${thetaStr}]\n+ E = ${energyFinite ? t.energy.toFixed(5) : 'UNVERIFIED'} Ha (Δ = ${deltaMHa >= 0 ? deltaMHa.toFixed(2) : 'UNVERIFIED'} mHa)`;

        return {
          step: t.step,
          title,
          verdict,
          summary,
          metric: t.loss,
          deltaMHa,
          codeDiff,
        };
      });
    }

    // Fresh campaign with no optimization steps executed yet: state what
    // exists (the anchor, if computed) and nothing else.
    if (trajectory !== undefined && trajectory.length === 0) {
      const anchorKnownEmpty = anchorComputed && typeof fciEnergy === 'number' && Number.isFinite(fciEnergy);
      return [
        {
          step: 0,
          title: `Initial ${targetSystem} Hypothesis`,
          verdict: 'baseline',
          summary: anchorKnownEmpty
            ? `Campaign initialized for ${targetSystem}. Classical anchor established at ${(fciEnergy as number).toFixed(5)} Ha. Awaiting first variational trial or Research Tribunal deliberation.`
            : `Campaign initialized for ${targetSystem}. No anchor computed and no trials run yet — nothing measured.`,
          metric: 0.0,
          deltaMHa: -1,
          codeDiff: `+ # Target Molecule: ${targetSystem}\n+ # Classical FCI Anchor: ${anchorKnownEmpty ? (fciEnergy as number).toFixed(5) + ' Ha' : 'UNVERIFIED'}\n+ # Status: Initial Hypothesis Formulated (Awaiting First Step)`,
        },
      ];
    }

    // BUG-VIS-06 fix: if ledger events exist even before a variational trajectory is
    // recorded, expose the settled ledger events as honest narrative observations.
    if (history.length > 0) {
      return history.slice(-8).map((ev, idx) => ({
        step: idx + 1,
        title: `Ledger Event #${ev.id} (${ev.event_type})`,
        verdict: idx === 0 ? ('baseline' as const) : ('keep' as const),
        summary: `Settled cryptographic event ${ev.event_type} recorded at ${ev.timestamp || 'session timeline'}.`,
        metric: 0.0,
        deltaMHa: -1,
        codeDiff: `+ # Event #${ev.id}: ${ev.event_type}\n+ # Payload: ${JSON.stringify(ev.payload ?? {}).slice(0, 140)}`,
      }));
    }

    // No campaign and no trajectory: a single explicitly UNVERIFIED
    // placeholder. Curated fiction (invented energies, metrics, verdicts)
    // is forbidden here — an empty recorder states that it is empty.
    return [
      {
        step: 0,
        title: 'No telemetry recorded',
        verdict: 'baseline',
        summary: 'No campaign is attached: no trials ran, no anchor computed, no verdicts rendered. Run a campaign to populate this recorder.',
        metric: 0.0,
        deltaMHa: -1,
        codeDiff: '+ # Status: UNVERIFIED — awaiting first campaign',
      },
    ];
  }, [trajectory, anchorComputed, fciEnergy, chemLimit, targetSystem, ansatzFamily, history]);

  const energyChart = useMemo<ChartSpec | null>(() => {
    if (!trajectory || trajectory.length === 0) return null;
    const anchorKnown =
      campaign?.classical_anchor?.anchor_computed === true &&
      typeof campaign?.classical_anchor?.fci_exact_energy === 'number' &&
      Number.isFinite(campaign.classical_anchor.fci_exact_energy);
    const anchor = anchorKnown ? campaign!.classical_anchor!.fci_exact_energy! : null;
    const finiteSteps = trajectory.filter(
      (step) => typeof step.step === 'number' && Number.isFinite(step.step) && Number.isFinite(step.energy),
    );
    // Prevent cross-molecule energies (e.g. LiH -7.86, H2O -74.95, N2 -107.45 Ha)
    // and bond-stretched PES scan points (watchdog="measured_vqe_pes" / "measured_hardware_pes")
    // from collapsing the scale or fabricating spikes against the equilibrium FCI anchor (BRW-12).
    const isPesPoint = (step: { watchdog?: string }) =>
      String(step.watchdog || '').toLowerCase().includes('_pes');
    const inScopeSteps = anchor != null
      ? finiteSteps.filter((step) => !isPesPoint(step) && Math.abs(step.energy - anchor) <= 2.0)
      : finiteSteps.filter((step) => !isPesPoint(step));
    const excludedCount = finiteSteps.length - inScopeSteps.length;
    const points = (inScopeSteps.length > 0 ? inScopeSteps : finiteSteps).map((step) => ({
      x: step.step,
      y: step.energy,
      display: `${step.energy.toFixed(5)} Ha`,
    }));
    if (points.length === 0) return null;
    const series: ChartSpec['series'] = [{ name: 'VQE energy', points }];
    if (anchorKnown && anchor != null && inScopeSteps.length > 0) {
      const band = Number.isFinite(chemLimit) && chemLimit > 0 ? chemLimit / 1000 : null;
      series.push({
        name: 'FCI anchor',
        points: points.map((point) => ({ x: point.x, y: anchor })),
      });
      if (band != null) {
        series.push({
          name: `FCI + ${chemLimit} mHa`,
          points: points.map((point) => ({ x: point.x, y: anchor + band, display: `${(anchor + band).toFixed(5)} Ha` })),
        });
        series.push({
          name: `FCI − ${chemLimit} mHa`,
          points: points.map((point) => ({ x: point.x, y: anchor - band, display: `${(anchor - band).toFixed(5)} Ha` })),
        });
      }
    }
    return {
      kind: 'line',
      title: `Energy trajectory · ${campaign?.target_system || 'H₂'}`,
      series,
      x: { label: 'Iteration', kind: 'linear' },
      y: { label: 'Energy', unit: 'Ha', format: 'number' },
      basis: anchorKnown
        ? `Measured equilibrium trajectory against the computed FCI anchor; dashed limits mark the ±${chemLimit} mHa chemical-accuracy band.${excludedCount > 0 ? ` (${excludedCount} PES scan / cross-molecule point${excludedCount === 1 ? '' : 's'} excluded.)` : ''}`
        : 'Measured trajectory; no computed FCI anchor, so no reference line.',
      detail: 'full',
    };
  }, [campaign, trajectory, chemLimit]);

  const errorChart = useMemo<ChartSpec | null>(() => {
    if (!trajectory || trajectory.length === 0) return null;
    const anchorKnown =
      campaign?.classical_anchor?.anchor_computed === true &&
      typeof campaign?.classical_anchor?.fci_exact_energy === 'number' &&
      Number.isFinite(campaign.classical_anchor.fci_exact_energy);
    if (!anchorKnown) return null;
    const anchor = campaign!.classical_anchor!.fci_exact_energy!;
    const points = trajectory
      .filter(
        (step) =>
          typeof step.step === 'number' &&
          Number.isFinite(step.step) &&
          Number.isFinite(step.energy) &&
          !String(step.watchdog || '').toLowerCase().includes('_pes') &&
          Math.abs(step.energy - anchor) <= 2.0,
      )
      .map((step) => ({
        x: step.step,
        y: Math.abs(step.energy - anchor) * 1000,
        display: `${(Math.abs(step.energy - anchor) * 1000).toFixed(3)} mHa`,
      }));
    if (points.length === 0) return null;
    return {
      kind: 'line',
      title: `Error against FCI · ${campaign?.target_system || 'H₂'}`,
      series: [
        { name: '|E − FCI|', points },
        { name: `Chemical-accuracy limit ${chemLimit} mHa`, points: points.map((point) => ({ x: point.x, y: chemLimit, display: `${chemLimit} mHa` })) },
      ],
      x: { label: 'Iteration', kind: 'linear' },
      y: { label: 'Absolute error', unit: 'mHa', format: 'number' },
      basis: 'Each point is |trajectory energy − computed FCI anchor| × 1000 for equilibrium target-molecule runs (PES scan and cross-molecule runs use their own per-geometry anchors).',
      detail: 'full',
    };
  }, [campaign, trajectory, chemLimit]);

  const safeIndex = Math.min(Math.max(0, currentStepIndex), Math.max(0, milestones.length - 1));
  const activeMilestone = milestones[safeIndex] || milestones[0];

  // Playback timer
  useEffect(() => {
    let timer: NodeJS.Timeout;
    if (isPlaying) {
      timer = setInterval(() => {
        setCurrentStepIndex((prev) => {
          if (prev >= milestones.length - 1) {
            setIsPlaying(false);
            return prev;
          }
          return prev + 1;
        });
      }, 2500);
    }
    return () => clearInterval(timer);
  }, [isPlaying, milestones.length]);

  // Playback-only stepping: scrubs the recorded narrative, dispatches
  // nothing. The label says preview so it can never read as an experiment.
  const handleStepPreview = () => {
    setIsStepping(true);
    try {
      if (currentStepIndex < milestones.length - 1) {
        setCurrentStepIndex((prev) => prev + 1);
      }
    } finally {
      setIsStepping(false);
    }
  };

  const eventTypes = useMemo(() => {
    const counts = new Map<string, number>();
    for (const ev of history) counts.set(ev.event_type, (counts.get(ev.event_type) ?? 0) + 1);
    return Array.from(counts.entries())
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .slice(0, 8);
  }, [history]);

  const filteredHistory = useMemo(() => {
    const q = historyFilter.trim().toLowerCase();
    const list = [...history].reverse();
    if (!q) return list;
    return list.filter(
      (ev) =>
        ev.event_type.toLowerCase().includes(q) ||
        String(ev.id).includes(q) ||
        JSON.stringify(ev.payload ?? '').toLowerCase().includes(q),
    );
  }, [history, historyFilter]);

  const exportHistory = () => {
    const blob = new Blob([JSON.stringify(filteredHistory, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `flight-recorder-${campaign?.session_id ?? 'session'}.json`;
    link.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="relative min-h-[640px] rounded-sheet overflow-hidden bg-page border border-border shadow-xl flex flex-col justify-between p-8">
      {/* Wave-2 a11y: polite live region announces the playback position.
          Text derives from safeIndex, so it only changes on step change. */}
      <div aria-live="polite" role="status" className="sr-only">
        {`Step ${safeIndex + 1} of ${milestones.length}: ${activeMilestone.title}`}
      </div>
      {/* Top Header */}
      <div className="flex flex-wrap items-center justify-between gap-4 border-b border-border pb-5">
        <div className="flex items-center space-x-3.5">
          <div className="w-10 h-10 rounded-card bg-tile border border-border flex items-center justify-center">
            <Sparkles className="w-5 h-5 text-info-ink" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <h2 className="text-body-large font-semibold text-text tracking-tight">
                Discovery Flight Recorder · {campaign?.target_system || 'No target'}
              </h2>
              {(campaign?.trajectory?.length ?? 0) > 0 && <ProvenanceBadge kind="measured" detail="Trajectory points folded from completed jobs." />}
            </div>
            <p className="text-label text-muted mt-0.5">
              Narrative playback of autonomous hypothesis evolution ({loops.length} loops, {events.length} ledger events)
            </p>
          </div>
        </div>

        {/* Step Playback Preview Button */}
        <button
          onClick={handleStepPreview}
          disabled={isStepping}
          title="Scrub forward through the recorded narrative (dispatches nothing)"
          className="px-4 py-2 rounded-row bg-tile hover:bg-fill-hover border border-border active:scale-[0.98] text-text text-label font-semibold flex items-center space-x-2 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-sm disabled:opacity-50"
        >
          <Sparkles className="w-3.5 h-3.5" />
          <span>{isStepping ? 'Scrubbing...' : 'Preview Next Step'}</span>
        </button>
      </div>

      {sessionId && (
        <div className="mt-4 space-y-3">
          <FlightRecorderCard sessionId={sessionId} />
          {otelTelemetry && (
            <div
              className="rounded-card border border-border bg-surface p-3.5 space-y-2.5 font-mono text-caption text-label-secondary"
              data-testid="blood-otel-telemetry-strip"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-text">Blood pkg/otel + pkg/sketch KLL Telemetry Waterfall</span>
                <div className="flex flex-wrap items-center gap-3">
                  <span>requests={otelTelemetry.requests_total ?? otelTelemetry.sketches?.requests_observed ?? 0}</span>
                  <span>p50={formatDecimal(otelTelemetry.p50_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p50 ?? 0, 2)} ms</span>
                  <span>p95={formatDecimal(otelTelemetry.p95_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p95 ?? 0, 2)} ms</span>
                  <span>p99={formatDecimal(otelTelemetry.p99_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p99 ?? 0, 2)} ms</span>
                  <span>HLL sessions={otelTelemetry.hll_unique_sessions ?? 1}</span>
                </div>
              </div>
              {/* Visual KLL Quantile & Live Trace Span Waterfall */}
              <div className="grid grid-cols-1 md:grid-cols-2 gap-3 pt-1">
                <div className="space-y-1.5" aria-label="KLL latency quantiles">
                  {[
                    { label: 'p50', val: otelTelemetry.p50_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p50 ?? 0, tone: 'bg-success' },
                    { label: 'p95', val: otelTelemetry.p95_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p95 ?? 0, tone: 'bg-accent' },
                    { label: 'p99', val: otelTelemetry.p99_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p99 ?? 0, tone: 'bg-warning' },
                  ].map((q) => {
                    const maxQ = Math.max(1, otelTelemetry.p99_ms ?? otelTelemetry.sketches?.latency_kll_ms?.p99 ?? 1);
                    const pct = Math.max(6, Math.min(100, Math.round((q.val / maxQ) * 100)));
                    return (
                      <div key={q.label} className="flex items-center gap-2">
                        <span className="w-8 text-muted">{q.label}</span>
                        <div className="h-2 flex-1 rounded-capsule bg-fill overflow-hidden">
                          <div className={`h-full rounded-capsule ${q.tone}`} style={{ width: `${pct}%` }} />
                        </div>
                        <span className="w-16 text-right text-text">{formatDecimal(q.val, 2)} ms</span>
                      </div>
                    );
                  })}
                </div>
                {otelTelemetry.recent_spans && otelTelemetry.recent_spans.length > 0 && (
                  <div className="space-y-1" data-testid="blood-otel-span-waterfall">
                    {otelTelemetry.recent_spans.slice(-5).map((sp, idx) => {
                      const maxS = Math.max(
                        0.5,
                        ...otelTelemetry.recent_spans!.slice(-5).map((s) => s.duration_ms || 0),
                      );
                      const pct = Math.max(8, Math.min(100, Math.round((sp.duration_ms / maxS) * 100)));
                      return (
                        <div key={`${sp.route}-${idx}`} className="flex items-center gap-2">
                          <span className="w-36 truncate text-muted" title={sp.route}>{sp.route}</span>
                          <div className="h-1.5 flex-1 rounded-capsule bg-fill overflow-hidden">
                            <div className="h-full rounded-capsule bg-info" style={{ width: `${pct}%` }} />
                          </div>
                          <span className="w-14 text-right text-label-secondary">{formatDecimal(sp.duration_ms, 2)} ms</span>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>
      )}

      <details open className="mt-4 scroll-mt-chromo rounded-card border border-border bg-surface p-3" data-testid="blood-cinema-panel">
        <summary className="cursor-pointer text-label font-semibold text-text">
          4D Scientific Cinema &amp; Chromosphere WebGPU Optical Bench (Lossless FFV1 / 16-bit PNG / Co-Optical)
        </summary>
        <div className="mt-3">
          <Suspense fallback={<p className="text-caption text-muted">Loading Chromosphere visual kernel…</p>}>
            <LazyBloodShaderViewport defaultShader="orbital_density" />
          </Suspense>
        </div>
      </details>

      {energyChart && (
        <div className="mt-5">
          <Chart spec={energyChart} />
        </div>
      )}
      {errorChart && (
        <div className="mt-5">
          <Chart spec={errorChart} />
        </div>
      )}

      {history.length > 0 && (
        <details className="mt-5 rounded-card border border-border bg-surface p-4" data-testid="ledger-history">
          <summary className="cursor-pointer text-label font-semibold text-text">
            Ledger history · {history.length} loaded{historyFilter.trim() ? ` (${filteredHistory.length} matched)` : ''}
          </summary>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <input
              type="text"
              value={historyFilter}
              onChange={(e) => setHistoryFilter(e.target.value)}
              placeholder="Filter by event type, #id, or payload…"
              aria-label="Filter ledger history"
              className="flex-1 min-w-44 rounded-control-compact border border-border bg-field px-2.5 py-1 text-[12px] text-text placeholder:text-faint focus:outline-none focus:border-info-edge"
            />
            <button type="button" onClick={() => { void loadOlderEvents(); }} disabled={!sessionId || historyBusy} className="rounded-control-compact border border-border bg-tile px-3 py-1 text-[12px] text-text disabled:opacity-40">
              {historyBusy ? 'Loading older…' : 'Load older events'}
            </button>
            <button type="button" onClick={exportHistory} className="rounded-control-compact border border-border bg-tile px-3 py-1 text-[12px] text-text">
              Export JSON
            </button>
          </div>
          <div className="mt-2 flex flex-wrap gap-1">
            {eventTypes.map(([type, count]) => (
              <button
                key={type}
                type="button"
                onClick={() => setHistoryFilter(historyFilter === type ? '' : type)}
                aria-pressed={historyFilter === type}
                className={`rounded-chip border px-2 py-0.5 font-mono text-caption ${historyFilter === type ? 'border-info-edge bg-info-wash text-info-ink' : 'border-border bg-tile text-label-secondary hover:text-text'}`}
              >
                {type} <span className="text-muted">{count}</span>
              </button>
            ))}
          </div>
          <ol className="mt-3 max-h-80 space-y-1 overflow-y-auto font-mono text-[12px] text-label-secondary">
            {filteredHistory.map((event) => {
              const expanded = expandedEventId === event.id;
              return (
                <li key={event.id} className="border-b border-border py-1">
                  <button
                    type="button"
                    onClick={() => setExpandedEventId(expanded ? null : event.id)}
                    className="w-full flex gap-2 text-left hover:text-text"
                  >
                    <span className="w-14 shrink-0 text-muted">#{event.id}</span>
                    <span className="min-w-0 flex-1 truncate">{event.event_type}</span>
                    <span className="shrink-0 text-muted">{String(event.timestamp).slice(11, 19)}</span>
                  </button>
                  {expanded && (
                    <pre className="mt-1.5 max-h-40 overflow-auto rounded-control border border-border bg-field p-2 text-caption text-label-secondary">
                      {JSON.stringify(event.payload ?? {}, null, 2)}
                    </pre>
                  )}
                </li>
              );
            })}
          </ol>
          {filteredHistory.length === 0 && (
            <p className="mt-2 text-caption text-muted" role="status">
              {history.length === 0 ? 'No ledger events recorded yet.' : 'No loaded events match this filter — load older events or clear the filter.'}
            </p>
          )}
          <p className="mt-1 text-caption text-muted">End of loaded history ({history.length} events).</p>
        </details>
      )}

      {/* U1-c: live loop override — pause/resume/kill in-flight loops.
          Renders nothing when the roster is empty. */}
      {onLoopsChanged && (
        <div className="mt-4">
          <LoopControlList loops={loops} onChanged={onLoopsChanged} />
        </div>
      )}

      {/* U2-a: session + ledger portability — export downloads, import
          switches to the resulting session via the parent. */}
      {onSessionImported && (
        <div className="mt-4 space-y-3">
          <SessionPortability sessionId={campaign?.session_id ?? null} onSessionImported={onSessionImported} />
          <LedgerVerifyPanel key={campaign?.session_id ?? 'none'} sessionId={campaign?.session_id ?? null} />
        </div>
      )}

      {/* Center Narrative Story Card */}
      <div className="flex-1 flex flex-col items-center justify-center my-8 max-w-xl mx-auto w-full">
        <div className="w-full bg-surface border border-border rounded-sheet p-7 shadow-lg space-y-5">
          <div className="flex items-center justify-between">
            <span className="text-[12px] font-mono font-bold px-3 py-1 rounded-capsule bg-tile text-label-secondary border border-border">
              Milestone {safeIndex + 1} of {milestones.length} · Iteration {activeMilestone.step}
            </span>

            <span className={`text-[12px] font-mono font-bold px-3 py-1 rounded-capsule flex items-center space-x-1.5 ${
              activeMilestone.verdict === 'keep' || activeMilestone.verdict === 'baseline'
                ? 'bg-success-wash text-success-ink border border-success-edge'
                : 'bg-warning-wash text-warning-ink border border-warning-edge'
            }`}>
              <CheckCircle className="w-3.5 h-3.5" />
              <span>{activeMilestone.verdict === 'keep' ? 'Champion Promoted' : activeMilestone.verdict === 'baseline' ? 'Baseline Established' : 'Hypothesis Discarded'}</span>
            </span>
          </div>

          <div>
            <h3 className="text-subtitle font-semibold text-text tracking-tight">
              {activeMilestone.title}
            </h3>
            <p className="text-body-strong text-label-secondary leading-relaxed mt-2 font-sans">
              {activeMilestone.summary}
            </p>
          </div>

          {/* Key metric readout: chemistry only. QEC/ML/math campaigns must
              not read as molecular VQE. */}
          {isChemistryCampaign ? (
          <div className="flex items-center justify-between pt-3 border-t border-border text-label font-mono">
            <span className="text-muted font-medium">Chemical Discrepancy:</span>
            {activeMilestone.deltaMHa < 0 ? (
              <span className="font-bold text-muted">Δ = UNVERIFIED (no measurement)</span>
            ) : (
              <span data-metric data-provenance="measured" className={`font-bold ${activeMilestone.deltaMHa <= chemLimit ? 'text-success-ink' : 'text-warning-ink'}`}>
                Δ = {activeMilestone.deltaMHa.toFixed(2)} mHa {activeMilestone.deltaMHa <= chemLimit ? '(Accuracy Met)' : '(Exploring)'}
              </span>
            )}
          </div>
          ) : (
            <p className="pt-3 border-t border-border text-label font-mono text-muted">
              No chemistry metrics for this {campaign?.quantum_factors ? 'chemistry' : 'campaign'} — the recorder shows recorded steps only.
            </p>
          )}

          {/* Progressive Disclosure Code Diff */}
          {showCodeDiff && activeMilestone.codeDiff && (
            <div className="pt-3 border-t border-border space-y-2">
              <span className="text-label font-medium text-label-secondary flex items-center space-x-1.5">
                <FileCode className="w-3.5 h-3.5 text-info-ink" />
                <span>Quantum Circuit Mutation</span>
              </span>
              <pre className="p-3 rounded-row bg-tile border border-border text-[12px] font-mono text-text overflow-x-auto leading-relaxed">
                {activeMilestone.codeDiff}
              </pre>
            </div>
          )}
        </div>

        {/* Toggle Code Mutation Diff */}
        <button
          onClick={() => setShowCodeDiff(!showCodeDiff)}
          className="mt-3 text-label text-label-secondary hover:text-text transition-colors flex items-center space-x-1 font-medium"
        >
          <span>{showCodeDiff ? 'Hide Circuit Code' : 'Inspect Circuit Code Mutation'}</span>
          {showCodeDiff ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
        </button>
      </div>

      {/* Bottom Cinematic Scrubber & Controls */}
      <div className="border-t border-border pt-6 space-y-4">
        {/* Play/Pause & Step Indicators */}
        <div className="flex items-center justify-between">
          <div className="flex items-center space-x-3">
            <button
              onClick={() => setIsPlaying(!isPlaying)}
              aria-label={isPlaying ? 'Pause narrative' : 'Play narrative'}
              className="w-9 h-9 rounded-capsule bg-tile hover:bg-fill-hover active:scale-95 text-text border border-border flex items-center justify-center transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-sm focus:outline-none"
              title={isPlaying ? 'Pause Narrative' : 'Play Narrative'}
            >
              {isPlaying ? <Pause className="w-4 h-4" /> : <Play className="w-4 h-4 ml-0.5" />}
            </button>
            <button
              onClick={() => {
                setIsPlaying(false);
                setCurrentStepIndex(0);
              }}
              aria-label="Reset timeline to start"
              className="p-2 rounded-control-compact text-label-secondary hover:text-text hover:bg-fill-hover transition-colors"
              title="Reset Timeline to Start"
            >
              <RotateCcw className="w-4 h-4" />
            </button>
          </div>

          <span className="text-label font-mono text-label-secondary font-medium">
            Playback Scrubbing • Step {safeIndex + 1} of {milestones.length}
          </span>
        </div>

        {/* Interactive Timeline Track */}
        <div className="relative flex items-center h-4">
          <input 
            type="range"
            aria-label="Playback scrubber"
            aria-valuetext={`Step ${safeIndex + 1} of ${milestones.length}`}
            min={0}
            max={milestones.length - 1}
            step={1}
            value={safeIndex}
            onChange={(e) => {
              setIsPlaying(false);
              setCurrentStepIndex(parseInt(e.target.value));
            }}
            className="w-full h-2 bg-tile rounded-control-compact appearance-none cursor-pointer accent-accent focus:outline-none"
          />
        </div>

        {/* Milestone Tick Labels (High-Contrast Tactile Cards) */}
        <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 pt-1 text-label font-mono">
          {milestones.map((m, idx) => (
            <button
              key={idx}
              onClick={() => {
                setIsPlaying(false);
                setCurrentStepIndex(idx);
              }}
              title={m.title}
              className={`p-2 rounded-row transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] text-left flex items-center space-x-2 border ${
                idx === safeIndex
                  ? 'text-info-ink font-bold bg-info-wash border-info-edge shadow-sm'
                  : 'text-label-secondary hover:text-text bg-tile hover:bg-fill-hover border-border'
              }`}
            >
              <span className={`w-4 h-4 rounded-capsule flex items-center justify-center text-[12px] shrink-0 font-bold ${
                idx === safeIndex ? 'bg-accent text-on-accent' : 'bg-fill text-label-secondary'
              }`}>
                {m.step}
              </span>
              <span className="truncate">{m.title}</span>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}
