'use client';

import React, { useState, useEffect, useCallback } from 'react';
import { Compass, CheckCircle2, ChevronDown, ChevronUp, Scale, ShieldCheck, RefreshCw } from 'lucide-react';
import { CampaignState } from '@/types';
import { fetchEpistemics } from '@/lib/api';
import { subscribeInvalidation } from '@/domain/invalidation';
import { Chart } from '@/components/data/LazyChart';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { Button } from '@/components/ui/Button';
import type { ChartSpec } from '@/components/data/chart';

const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));

interface EpistemicWavefunction {
  claim_id: string;
  record_id?: string;
  statement: string;
  alpha_corr: number;
  beta_cont: number;
  gamma_unv: number;
  collapsed: boolean;
  status: string;
}

interface EpistemicResponse {
  active_wavefunctions?: EpistemicWavefunction[];
}

interface EpistemicManifoldProps {
  campaign?: CampaignState | null;
  sessionId?: string | null;
  onOpenTribunal?: () => void;
}

export function EpistemicManifold({ campaign, sessionId, onOpenTribunal }: EpistemicManifoldProps) {
  const [showDeepMath, setShowDeepMath] = useState(false);
  const [showBloodOrb, setShowBloodOrb] = useState(false);
  const [data, setData] = useState<EpistemicResponse | null>(null);
  const [selectedIndex, setSelectedIndex] = useState<number>(0);

  const effectiveSessionId = sessionId || campaign?.session_id;

  // Loading state: true until the first fetchEpistemics settles, so the
  // empty state never flashes as if it were a failed live claim.
  // Session-change resets happen during render (campaign-key guard); the
  // effect body only fetches (repo set-state-in-effect pattern).
  const [epistemicsLoading, setEpistemicsLoading] = useState(() => Boolean(effectiveSessionId));
  const [prevEpistemicSession, setPrevEpistemicSession] = useState<string | null>(null);
  const epistemicSessionKey = effectiveSessionId ?? '';
  if (epistemicSessionKey !== (prevEpistemicSession ?? '')) {
    setPrevEpistemicSession(epistemicSessionKey);
    setEpistemicsLoading(epistemicSessionKey !== '');
    setSelectedIndex(0);
  }

  const loadEpistemics = useCallback(() => {
    if (!effectiveSessionId) return;
    fetchEpistemics(effectiveSessionId)
      .then((d) => {
        if (d && Object.keys(d).length > 0) setData(d as unknown as EpistemicResponse);
      })
      .catch((err) => console.error('Failed to load epistemics data:', err))
      .finally(() => setEpistemicsLoading(false));
  }, [effectiveSessionId]);

  useEffect(() => {
    loadEpistemics();
  }, [loadEpistemics]);

  useEffect(() => {
    if (!effectiveSessionId) return;
    return subscribeInvalidation(['jobs', 'campaign'], () => {
      loadEpistemics();
    });
  }, [effectiveSessionId, loadEpistemics]);

  const wavefunctions = data?.active_wavefunctions ?? [];
  const campaignClaim: EpistemicWavefunction | undefined = campaign?.epistemics ? {
    claim_id: `claim-${(campaign.target_system ?? 'session').toLowerCase().replace(/[^a-z0-9]/g, '')}`,
    record_id: (wavefunctions[0] as EpistemicWavefunction | undefined)?.record_id,
    statement: campaign.epistemics.statement || 'Evaluated session epistemic state',
    alpha_corr: campaign.epistemics.alpha_corroborated,
    beta_cont: campaign.epistemics.beta_contested,
    gamma_unv: campaign.epistemics.gamma_unverified,
    collapsed: campaign.epistemics.status === 'COLLAPSED_VERIFIED',
    status: campaign.epistemics.status || 'UNVERIFIED',
  } : undefined;
  const allClaims: EpistemicWavefunction[] = wavefunctions.length > 0
    ? wavefunctions
    : (campaignClaim ? [campaignClaim] : []);
  const clampedIndex = selectedIndex < allClaims.length ? selectedIndex : 0;
  const campaignHasAmplitudes = Boolean(
    campaignClaim &&
    Number.isFinite(campaignClaim.alpha_corr) && campaignClaim.alpha_corr >= 0 &&
    Number.isFinite(campaignClaim.beta_cont) && campaignClaim.beta_cont >= 0 &&
    Number.isFinite(campaignClaim.gamma_unv) && campaignClaim.gamma_unv >= 0,
  );
  const firstEvaluatedWave = wavefunctions.find(
    (w) => Number.isFinite(w.alpha_corr) && w.alpha_corr >= 0 && Number.isFinite(w.beta_cont) && w.beta_cont >= 0 && Number.isFinite(w.gamma_unv) && w.gamma_unv >= 0,
  );
  const liveClaim = wavefunctions.length > 1
    ? allClaims[clampedIndex]
    : (campaignHasAmplitudes ? campaignClaim : (firstEvaluatedWave ?? campaignClaim ?? wavefunctions[0]));
  const hasLive = Boolean(liveClaim && (liveClaim.record_id || liveClaim.status !== 'UNVERIFIED'));
  const active = liveClaim ?? {
    claim_id: 'none',
    statement: 'No evaluated epistemic claim for this session.',
    alpha_corr: Number.NaN,
    beta_cont: Number.NaN,
    gamma_unv: Number.NaN,
    collapsed: false,
    status: 'UNVERIFIED',
  };

  // Verified chrome only on explicit collapse: high amplitudes alone
  // (e.g. template projections) must never render verified.
  const isVerified = hasLive && active.collapsed === true;
  const alpha = active.alpha_corr;
  const beta = active.beta_cont;
  const gamma = active.gamma_unv;
  const rawAlpha = typeof alpha === 'number' && Number.isFinite(alpha) && alpha >= 0 ? alpha : null;
  const rawBeta = typeof beta === 'number' && Number.isFinite(beta) && beta >= 0 ? beta : null;
  const rawGamma = typeof gamma === 'number' && Number.isFinite(gamma) && gamma >= 0 ? gamma : null;
  const amplitudesEvaluated = rawAlpha != null && rawBeta != null && rawGamma != null;
  // Normalize amplitudes to unit norm so |α|² + |β|² + |γ|² = 1.0 always holds
  // and sentinel negative values (-1 from VQE replan before claim_eval) never
  // render as -100% or (-1)² = 1.0000 bars.
  const norm = amplitudesEvaluated ? Math.hypot(rawAlpha, rawBeta, rawGamma) : 0;
  const alphaNum = amplitudesEvaluated ? (norm > 1e-9 ? rawAlpha / norm : 0) : null;
  const betaNum = amplitudesEvaluated ? (norm > 1e-9 ? rawBeta / norm : 0) : null;
  const gammaNum = amplitudesEvaluated ? (norm > 1e-9 ? rawGamma / norm : 1) : null;
  const discrepancy = campaign?.classical_anchor?.discrepancy_mha;
  const accuracyLimit = campaign?.classical_anchor?.chemical_accuracy_limit ?? 1.6;
  const anchorMethod = campaign?.classical_anchor?.method;
  const anchorComputed = campaign?.classical_anchor?.anchor_computed === true;
  const anchorStated =
    anchorComputed &&
    typeof discrepancy === 'number' &&
    Number.isFinite(discrepancy) &&
    Boolean(anchorMethod) &&
    anchorMethod !== 'uncomputed';
  const epistemicSpec: ChartSpec | undefined =
    hasLive && alphaNum != null && betaNum != null && gammaNum != null
      ? {
          kind: 'bars',
          title: 'Epistemic state probabilities',
          series: [
            {
              name: 'Probability',
              points: [
                { x: 'α corroborated', y: alphaNum * alphaNum, display: (alphaNum * alphaNum).toFixed(4) },
                { x: 'β contested', y: betaNum * betaNum, display: (betaNum * betaNum).toFixed(4) },
                { x: 'γ unverified', y: gammaNum * gammaNum, display: (gammaNum * gammaNum).toFixed(4) },
              ],
            },
          ],
          x: { label: 'Component', kind: 'category' },
          y: { label: 'Probability mass', format: 'number', min: 0, max: 1 },
          headline: { label: 'α²', value: (alphaNum * alphaNum).toFixed(4) },
          basis: `Normalized squared amplitudes (|α|²+|β|²+|γ|² = 1) from ${active.record_id ? `claim record ${active.record_id}` : 'the live campaign projection'}; not a fresh measurement of truth.`,
          detail: 'full',
        }
      : undefined;

  const claimBadgeLabel = (() => {
    if (!hasLive || !isVerified) return 'No verified claim — run the swarm';
    const stmt = (active.statement ?? '').toLowerCase();
    if (stmt.includes('pes') || stmt.includes('potential energy surface') || stmt.includes('dissociation')) {
      return 'PES Protocol Verified';
    }
    if (stmt.includes('qec') || stmt.includes('surface') || stmt.includes('steane') || stmt.includes('logical error')) {
      return 'QEC Protocol Verified';
    }
    if (stmt.includes('qaoa') || stmt.includes('maxcut')) {
      return 'QAOA Protocol Verified';
    }
    if (stmt.includes('spin') || stmt.includes('tfim') || stmt.includes('heisenberg')) {
      return 'Spin-Chain Protocol Verified';
    }
    return 'FCI Ground State Energy Verified';
  })();
  const showMolecularAnchorCopy =
    anchorStated &&
    !(active.statement ?? '').toLowerCase().includes('qaoa') &&
    !(active.statement ?? '').toLowerCase().includes('qec');

  return (
    <div data-provenance={hasLive ? 'measured' : undefined} className="relative min-h-[640px] rounded-sheet overflow-hidden bg-page border border-border shadow-xl flex flex-col justify-between p-8 select-none">
      {/* Ambient Radial Backlight */}
      <div 
        className="absolute inset-0 pointer-events-none opacity-40 transition-opacity duration-1000"
        style={{
          background: isVerified
            ? 'radial-gradient(circle 500px at 50% 45%, rgba(16, 185, 129, 0.15), transparent 70%)'
            : 'radial-gradient(circle 500px at 50% 45%, rgba(245, 158, 11, 0.15), transparent 70%)',
        }}
      />

      {/* Top Header */}
      <div className="relative z-10 flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center space-x-3.5">
          <div className="w-10 h-10 rounded-card bg-tile border border-border flex items-center justify-center">
            <Compass className="w-5 h-5 text-success-ink" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <h2 className="text-body-large font-semibold text-text tracking-tight">Epistemic Truth Gauge</h2>
              {hasLive && <ProvenanceBadge kind="measured" detail="Evaluated claim record or live campaign epistemics." />}
            </div>
            <p className="text-label text-muted mt-0.5">
              Continuous credibility collapse against classical anchors &amp; quantum evidence
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {allClaims.length > 1 && (
            <select
              aria-label="Select epistemic claim"
              value={String(clampedIndex)}
              onChange={(e) => setSelectedIndex(Number(e.target.value))}
              className="rounded-control-compact bg-field border border-border px-2.5 py-1 text-caption font-mono text-text max-w-[240px]"
            >
              {allClaims.map((c, idx) => (
                <option key={c.claim_id || idx} value={String(idx)}>
                  #{idx + 1}: {c.statement.slice(0, 42)} ({c.status})
                </option>
              ))}
            </select>
          )}
          <button
            type="button"
            disabled={!effectiveSessionId}
            onClick={() => loadEpistemics()}
            title="Re-read the evaluated claim records for this session"
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-capsule bg-surface border border-border text-caption font-mono text-muted hover:text-text disabled:opacity-40"
          >
            <Scale className="w-3 h-3" />
            <span>Evaluate</span>
          </button>
          <button
            type="button"
            onClick={() => setShowDeepMath((v) => !v)}
            title="Inspect the selected claim record and its wavefunction mathematics"
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-capsule bg-surface border border-border text-caption font-mono text-muted hover:text-text"
          >
            <CheckCircle2 className="w-3 h-3" />
            <span>Inspect record</span>
          </button>
          <button
            type="button"
            disabled={!onOpenTribunal}
            onClick={() => onOpenTribunal?.()}
            title="Challenge this claim in the Research Tribunal"
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-capsule bg-surface border border-border text-caption font-mono text-muted hover:text-text disabled:opacity-40"
          >
            <ShieldCheck className="w-3 h-3" />
            <span>Challenge in Tribunal</span>
          </button>
          <button
            type="button"
            disabled={!effectiveSessionId}
            onClick={() => loadEpistemics()}
            aria-label="Refresh epistemic claims"
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-capsule bg-surface border border-border text-caption font-mono text-muted hover:text-text disabled:opacity-40"
          >
            <RefreshCw className="w-3 h-3" />
            <span>Refresh</span>
          </button>
          <div className={`flex items-center space-x-2 px-3.5 py-1.5 rounded-capsule bg-surface border ${isVerified ? 'border-success-edge' : 'border-warning-edge'}`}>
            <ShieldCheck className={`w-4 h-4 ${isVerified ? 'text-success-ink' : 'text-warning-ink'}`} />
            <span className={`text-label font-mono font-medium ${isVerified ? 'text-success-ink' : 'text-warning-ink'}`}>
              {isVerified ? 'Ring 1 Epistemic Gate Active' : 'Gate unattested — no live claim'}
            </span>
          </div>
        </div>
      </div>

      {/* Center Stage: The Living Epistemic Truth Orb */}
      <div className="relative z-10 flex-1 flex flex-col items-center justify-center my-8">
        {/* The Radiant Orb */}
        <div
          className="relative w-64 h-64 flex items-center justify-center group"
          title="Deep mathematical evidence below"
        >
          {/* Outer Waveform Rings */}
          <div 
            className={`absolute inset-0 rounded-capsule border border-dashed transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-1000 ${
              isVerified ? 'border-success-edge' : 'border-warning-edge'
            }`} 
          />
          <div 
            className="absolute inset-4 rounded-capsule border border-border transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-700 group-hover:border-border-strong"
          />

          {/* Central Pulsing Sphere */}
          <div 
            className={`w-44 h-44 rounded-capsule transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-700 flex flex-col items-center justify-center text-center p-4 shadow-xl relative border-2 ${
              isVerified
                ? 'bg-success-wash border-success-edge text-success-ink'
                : 'bg-warning-wash border-warning-edge text-warning-ink'
            }`}
          >
            {/* P5.0 / PC-9: keep Greek α² lowercase (CSS uppercase turns α into A). */}
            <div className="text-caption font-bold tracking-wider text-label-secondary">
              <span className="uppercase">Corroborated</span> · <span className="font-mono">α² prob</span>
            </div>
            <div className="text-display-small font-extrabold tracking-tight font-mono tabular-nums mt-0.5 text-text">
              {hasLive && alphaNum != null ? `${Math.round(alphaNum * alphaNum * 100)}%` : '—'}
            </div>
            {hasLive && alphaNum != null && (
              <div className="text-[12px] font-mono tabular-nums text-label-secondary">
                α = {alphaNum.toFixed(3)}
              </div>
            )}
            <div className={`text-[12px] font-semibold mt-1 ${isVerified ? 'text-success-ink' : 'text-warning-ink'}`}>
              {hasLive ? (isVerified ? 'Verified True' : amplitudesEvaluated ? 'Evaluating' : 'Amplitudes pending') : 'Unverified'}
            </div>
            {!hasLive && !epistemicsLoading && (
              <div className="mt-1 px-2 py-0.5 rounded-capsule bg-surface border border-border text-[12px] font-mono text-label-secondary">
                no live claim — not session data
              </div>
            )}
            {!hasLive && epistemicsLoading && (
              <div className="mt-1 px-2 py-0.5 rounded-capsule bg-surface border border-border text-[12px] font-mono text-label-secondary animate-pulse">
                Loading epistemics…
              </div>
            )}
          </div>
        </div>

        {/* Clear Plain-English Verdict */}
        <div className="max-w-md text-center mt-6 space-y-2">
          <div className="inline-flex items-center space-x-1.5 px-3 py-1 rounded-capsule bg-tile border border-border text-label text-label-secondary">
            <CheckCircle2 className="w-3.5 h-3.5 text-success-ink" />
            <span>{claimBadgeLabel}</span>
          </div>
          <h3 className="text-body-strong font-semibold text-text">
            &ldquo;{active.statement}&rdquo;
          </h3>
          {/* Claim record: the evaluated verdict behind this statement, when one exists. */}
          {active.record_id ? (
            <p className="text-[12px] font-mono text-info-ink">record {active.record_id} · resolvable under session claims</p>
          ) : (
            <p className="text-[12px] text-muted">No evaluated record yet.</p>
          )}
          <p className="text-label text-label-secondary leading-relaxed">
            {showMolecularAnchorCopy ? (
              discrepancy! <= accuracyLimit ? (
                <>Corroborated within chemical accuracy (<span className="text-success-ink font-mono font-semibold">{discrepancy!.toFixed(2)} mHa &le; {typeof accuracyLimit === 'number' && Number.isFinite(accuracyLimit) ? accuracyLimit.toFixed(1) : '—'} mHa</span>) against {anchorMethod} benchmarks.</>
              ) : (
                <>Outside chemical accuracy (<span className="text-warning-ink font-mono font-semibold">{discrepancy!.toFixed(2)} mHa &gt; {typeof accuracyLimit === 'number' && Number.isFinite(accuracyLimit) ? accuracyLimit.toFixed(1) : '—'} mHa</span>) against {anchorMethod} benchmarks.</>
              )
            ) : anchorStated ? (
              <>Latest campaign anchor ({anchorMethod}, Δ={discrepancy!.toFixed(2)} mHa) belongs to the session&rsquo;s chemistry track; this claim&rsquo;s own evidence record governs its verdict.</>
            ) : (
              <>No anchor measured for this session — corroboration unattested.</>
            )}
          </p>
          {!hasLive && epistemicsLoading && (
            <p className="text-[12px] font-code text-muted animate-pulse">Loading epistemics…</p>
          )}
        </div>
        {epistemicSpec ? (
          <div className="mt-6 w-full max-w-2xl rounded-card border border-border bg-surface p-4">
            <Chart spec={epistemicSpec} />
          </div>
        ) : hasLive && !amplitudesEvaluated ? (
          <div className="mt-6 w-full max-w-2xl rounded-card border border-border bg-surface p-4 text-center text-label text-muted">
            Tripartite amplitudes (α, β, γ) have not been evaluated yet for this anchor. Run a Claim Evaluation or Epistemic Tribunal to compute normalized credibility probabilities.
          </div>
        ) : null}
      </div>

      {/* Progressive Disclosure (button reveals deep math; the orb itself is display-only) */}
      <div className="relative z-10 border-t border-border pt-4">
        <button
          onClick={() => setShowDeepMath(!showDeepMath)}
          className="w-full flex items-center justify-between text-label text-label-secondary hover:text-text transition-colors py-1 font-medium"
        >
          <span className="flex items-center space-x-2 font-medium">
            <Scale className="w-3.5 h-3.5 text-info-ink" />
            <span>{showDeepMath ? 'Hide Epistemic Wavefunction Mathematics' : 'Inspect Tripartite Wavefunction & Classical Anchors'}</span>
          </span>
          {showDeepMath ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
        </button>

        {showDeepMath && (
          <div className="mt-4 p-5 rounded-card bg-surface border border-border grid grid-cols-1 md:grid-cols-3 gap-4 text-label font-mono">
            <div className="space-y-1">
              <span className="text-label-secondary font-semibold">Corroborated (α):</span>
              <div className="text-body-large text-success-ink font-bold">{hasLive && alphaNum != null ? (alphaNum * alphaNum).toFixed(4) : '—'}</div>
              <p className="text-label text-muted font-sans">Probability mass in agreement with physical anchor</p>
            </div>

            <div className="space-y-1">
              <span className="text-label-secondary font-semibold">Contested (β):</span>
              <div className="text-body-large text-warning-ink font-bold">{hasLive && betaNum != null ? (betaNum * betaNum).toFixed(4) : '—'}</div>
              <p className="text-label text-muted font-sans">Active disconfirmation signal from tribunal</p>
            </div>

            <div className="space-y-1">
              <span className="text-label-secondary font-semibold">Unverified (γ):</span>
              <div className="text-body-large text-text font-bold">{hasLive && gammaNum != null ? (gammaNum * gammaNum).toFixed(4) : '—'}</div>
              <p className="text-label text-muted font-sans">Remaining epistemic uncertainty interval</p>
            </div>
          </div>
        )}

        <div className="mt-3 space-y-2">
          <Button variant="secondary" size="compact" onClick={() => setShowBloodOrb((v) => !v)}>
            {showBloodOrb ? 'Hide Blood WebGPU Epistemic Orb' : 'Open Blood WebGPU Epistemic Orb'}
          </Button>
          {showBloodOrb && (
            <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood WebGPU orb…</div>}>
              <LazyBloodShaderViewport
                defaultShader="epistemic_orb"
                compact
                initialParams={{
                  alpha: alphaNum ?? 0.5,
                  beta: betaNum ?? 0.15,
                  gamma: gammaNum ?? 0.35,
                  kappa: Math.min(1, (betaNum ?? 0.15) * 1.4),
                }}
              />
            </React.Suspense>
          )}
        </div>
      </div>
    </div>
  );
}
