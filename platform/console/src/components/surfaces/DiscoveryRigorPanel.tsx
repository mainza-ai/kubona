'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { formatLER } from '@/lib/format-science';
import {
  commitSessionPreregistration,
  fetchSessionAlphaWealth,
  fetchSessionFrontierMap,
  fetchSessionPreregistrations,
  runSessionEIGSelection,
  type AlphaWealthState,
  type EIGSelectionResult,
  type FrontierMapState,
  type PreregistrationRecord,
} from '@/lib/rigor';
import { fetchHypotheses } from '@/lib/api';

/**
 * Console surface for P2 Statistical Rigor (Ed25519 preregistrations + anytime-valid
 * e-GAI alpha-wealth) and P3 Closed-Loop Discovery (EIG rival discriminator +
 * strict server_measured Pareto Frontier) (GA-07).
 */
export function DiscoveryRigorPanel({ sessionId }: { sessionId?: string }) {
  const [alphaWealth, setAlphaWealth] = useState<AlphaWealthState | null>(null);
  const [preregs, setPreregs] = useState<PreregistrationRecord[]>([]);
  const [frontier, setFrontier] = useState<FrontierMapState | null>(null);
  const [eigSelected, setEigSelected] = useState<EIGSelectionResult | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [endpoint, setEndpoint] = useState('logical_error_rate');
  const [nullHyp, setNullHyp] = useState('H0: candidate shows no statistically significant improvement over baseline');
  const [stopRule, setStopRule] = useState('e_value >= 20');
  const [alphaBudget, setAlphaBudget] = useState('0.05');
  const [sampleRule, setSampleRule] = useState('shots >= 2000');
  const [noiseModel, setNoiseModel] = useState('si1000');
  const [decoder, setDecoder] = useState('bplsd');
  const [preregShots, setPreregShots] = useState('2000');

  // Editable rival hypotheses (hydrated from live session hypotheses when present)
  const [rivalAId, setRivalAId] = useState('H_candidate');
  const [rivalAStmt, setRivalAStmt] = useState('Candidate protocol improves primary endpoint over baseline');
  const [rivalBId, setRivalBId] = useState('H_baseline');
  const [rivalBStmt, setRivalBStmt] = useState('Baseline matches or outperforms candidate under matched noise');
  const [priorA, setPriorA] = useState('0.5');
  const [candExpId, setCandExpId] = useState('exp_matched_discriminating');
  const [candExpDesc, setCandExpDesc] = useState('Matched discriminating experiment at target shots');
  const [candExpCost, setCandExpCost] = useState('0');
  const [candSensitivity, setCandSensitivity] = useState('0.90');

  const load = useCallback(async () => {
    if (!sessionId) return;
    const [aw, pr, fr, hyps] = await Promise.all([
      fetchSessionAlphaWealth(sessionId),
      fetchSessionPreregistrations(sessionId),
      fetchSessionFrontierMap(sessionId),
      fetchHypotheses(sessionId).catch(() => null),
    ]);
    setAlphaWealth(aw);
    setPreregs(pr);
    setFrontier(fr);
    const activeHyps = Array.isArray(hyps?.hypotheses)
      ? hyps.hypotheses.filter((h) => h.status !== 'rejected' && h.status !== 'retired')
      : [];
    if (activeHyps.length >= 2) {
      setRivalAId(activeHyps[0].id);
      setRivalAStmt(activeHyps[0].statement);
      setRivalBId(activeHyps[1].id);
      setRivalBStmt(activeHyps[1].statement);
    } else if (activeHyps.length === 1) {
      setRivalAId(activeHyps[0].id);
      setRivalAStmt(activeHyps[0].statement);
    }
  }, [sessionId]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleCommitPrereg = async () => {
    if (!sessionId) return;
    const alpha = Number(alphaBudget);
    const shots = Number(preregShots);
    if (!Number.isFinite(alpha) || alpha <= 0 || alpha >= 1) {
      setError('alpha_budget must be in (0, 1).');
      return;
    }
    if (!Number.isFinite(shots) || shots < 16) {
      setError('shots must be >= 16.');
      return;
    }
    setBusy('prereg');
    setError(null);
    setNotice(null);
    const res = await commitSessionPreregistration(sessionId, {
      primary_endpoint: endpoint.trim() || 'logical_error_rate',
      null_hypothesis: nullHyp.trim() || 'H0: no improvement',
      alpha_budget: alpha,
      sample_size_rule: sampleRule.trim() || `shots >= ${shots}`,
      stop_rule: stopRule.trim() || 'e_value >= 20',
      protocol_spec: {
        noise_model: noiseModel.trim() || 'si1000',
        decoder: decoder.trim() || 'bplsd',
        shots: Math.round(shots),
      },
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setNotice(`Committed Ed25519-sealed preregistration ${res.preregistration.id}`);
      await load();
    }
    setBusy(null);
  };

  const handleRunEIG = async () => {
    if (!sessionId) return;
    const pA = Math.max(0.05, Math.min(0.95, Number(priorA) || 0.5));
    const sens = Math.max(0.51, Math.min(0.99, Number(candSensitivity) || 0.9));
    const cost = Math.max(0, Number(candExpCost) || 0);
    const hA = rivalAId.trim() || 'H_candidate';
    const hB = rivalBId.trim() || 'H_baseline';
    setBusy('eig');
    setError(null);
    setNotice(null);
    const res = await runSessionEIGSelection(sessionId, {
      hypotheses: [
        { hypothesis_id: hA, statement: rivalAStmt.trim() || hA, prior_prob: pA },
        { hypothesis_id: hB, statement: rivalBStmt.trim() || hB, prior_prob: Number((1 - pA).toFixed(4)) },
      ],
      candidates: [
        {
          experiment_id: 'exp_low_power_control',
          description: 'Low-power control probe (near-null discrimination)',
          estimated_usd: 0,
          likelihoods: { [hA]: [0.52, 0.48], [hB]: [0.48, 0.52] },
        },
        {
          experiment_id: candExpId.trim() || 'exp_matched_discriminating',
          description: candExpDesc.trim() || 'Matched discriminating experiment',
          estimated_usd: cost,
          likelihoods: {
            [hA]: [sens, Number((1 - sens).toFixed(4))],
            [hB]: [Number((1 - sens).toFixed(4)), sens],
          },
        },
      ],
      sim_calibration_residual: 0.002,
      sim_calibration_tolerance: 0.005,
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setEigSelected(res.selected);
      setNotice(`EIG selected ${res.selected.experiment_id} (${res.selected.adjusted_bits.toFixed(3)} bits).`);
    }
    setBusy(null);
  };

  return (
    <section
      data-testid="discovery-rigor-panel"
      aria-labelledby="discovery-rigor-title"
      className="rounded-row border border-border bg-card p-3 space-y-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 id="discovery-rigor-title" className="text-label font-semibold text-text">
            Statistical Rigor (P2) &amp; Closed-Loop Discovery (P3)
          </h3>
          <p className="text-caption text-muted">
            Ed25519-sealed preregistrations, anytime-valid e-GAI alpha-wealth, EIG rival discrimination, and strict server-measured QEC Pareto frontier.
          </p>
        </div>
        {sessionId && (
          <Button size="compact" variant="ghost" onClick={() => void load()} disabled={busy !== null}>
            Refresh P2/P3
          </Button>
        )}
      </div>

      {!sessionId && (
        <p className="text-caption text-warning-ink">
          Select or create a campaign session to inspect alpha-wealth, commit preregistrations, or run EIG selection.
        </p>
      )}
      {error && <p role="alert" className="text-caption text-danger-ink">{error}</p>}
      {notice && <p role="status" className="text-caption font-mono text-info-ink">{notice}</p>}

      {sessionId && (
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-3">
          {/* P2 Preregistration + e-GAI Alpha-Wealth */}
          <div className="rounded-row border border-border bg-surface p-3 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-label font-semibold text-text">P2 Anytime-Valid Alpha-Wealth &amp; Preregistration</span>
              <Badge tone="info">
                wealth {alphaWealth ? `${alphaWealth.wealth_remaining.toFixed(4)} / ${alphaWealth.alpha_initial.toFixed(2)}` : '—'}
              </Badge>
            </div>
            {alphaWealth && (
              <div className="font-mono text-caption tabular-nums text-muted">
                tests: {alphaWealth.tests_count} · rejections: {alphaWealth.rejections_count} · preregistrations: {preregs.length}
              </div>
            )}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <Field label="Primary endpoint" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
              <Field label="Stopping rule" value={stopRule} onChange={(e) => setStopRule(e.target.value)} />
              <Field label="Alpha budget" value={alphaBudget} onChange={(e) => setAlphaBudget(e.target.value)} />
              <Field label="Sample size rule" value={sampleRule} onChange={(e) => setSampleRule(e.target.value)} />
              <Field label="Noise model" value={noiseModel} onChange={(e) => setNoiseModel(e.target.value)} />
              <Field label="Decoder / Shots" value={`${decoder}:${preregShots}`} onChange={(e) => {
                const [d, s] = e.target.value.split(':');
                setDecoder(d ?? '');
                if (s !== undefined) setPreregShots(s);
              }} />
            </div>
            <Field label="Null hypothesis (H0)" value={nullHyp} onChange={(e) => setNullHyp(e.target.value)} />
            <Button size="compact" variant="primary" pending={busy === 'prereg'} onClick={() => void handleCommitPrereg()}>
              Commit Ed25519 Preregistration
            </Button>
            {preregs.length > 0 && (
              <ul className="space-y-1 text-caption font-mono text-muted">
                {preregs.slice(0, 4).map((p) => (
                  <li key={p.id} className="flex flex-wrap items-center justify-between gap-1 rounded-control border border-border bg-card px-2 py-1">
                    <span className="text-text">{p.id}</span>
                    <span>{p.primary_endpoint} · α={p.alpha_budget}</span>
                    {p.signature_hex && <ProvenanceBadge kind="recorded" detail="Ed25519 sealed" />}
                  </li>
                ))}
              </ul>
            )}
          </div>

          {/* P3 EIG Rival Discriminator + Server-Measured Pareto Frontier */}
          <div className="rounded-row border border-border bg-surface p-3 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-label font-semibold text-text">P3 EIG Discriminator &amp; Pareto Frontier</span>
              <Button size="compact" variant="secondary" pending={busy === 'eig'} onClick={() => void handleRunEIG()}>
                Run EIG Rival Selection
              </Button>
            </div>
            <details className="rounded-control border border-border bg-card px-2.5 py-1.5 text-caption">
              <summary className="cursor-pointer font-medium text-text">
                Configure rival hypotheses &amp; candidate experiment ({rivalAId} vs {rivalBId})
              </summary>
              <div className="mt-2 grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Rival A ID" value={rivalAId} onChange={(e) => setRivalAId(e.target.value)} />
                <Field label="Rival B ID" value={rivalBId} onChange={(e) => setRivalBId(e.target.value)} />
                <Field label="Rival A statement" value={rivalAStmt} onChange={(e) => setRivalAStmt(e.target.value)} />
                <Field label="Rival B statement" value={rivalBStmt} onChange={(e) => setRivalBStmt(e.target.value)} />
                <Field label="Prior P(A)" value={priorA} onChange={(e) => setPriorA(e.target.value)} />
                <Field label="Sensitivity P(hit|A)" value={candSensitivity} onChange={(e) => setCandSensitivity(e.target.value)} />
                <Field label="Candidate experiment ID" value={candExpId} onChange={(e) => setCandExpId(e.target.value)} />
                <Field label="Estimated cost ($)" value={candExpCost} onChange={(e) => setCandExpCost(e.target.value)} />
              </div>
            </details>
            {eigSelected && (
              <div data-testid="rigor-eig-result" className="rounded-control border border-info-edge bg-info-wash/30 p-2 font-mono text-caption space-y-1">
                <div className="text-text font-semibold">{eigSelected.experiment_id}</div>
                <div className="text-muted">
                  Discriminates {eigSelected.rival_a} vs {eigSelected.rival_b} · {eigSelected.adjusted_bits.toFixed(3)} bits · est. ${eigSelected.estimated_usd.toFixed(2)}
                </div>
                {eigSelected.simulator_trust_warning && (
                  <div className="text-warning-ink">{eigSelected.simulator_trust_warning}</div>
                )}
              </div>
            )}
            {frontier && (
              <div className="space-y-1.5">
                <div className="flex flex-wrap gap-1.5 font-mono text-caption">
                  <Badge tone="success">admitted {frontier.admitted_count}</Badge>
                  <Badge tone="neutral">dominated {frontier.dominated_count}</Badge>
                  <Badge tone="neutral">unproved d {frontier.unproved_distance_count ?? 0}</Badge>
                  <Badge tone={frontier.rejected_untrusted_count > 0 ? 'warning' : 'neutral'}>
                    untrusted rejected {frontier.rejected_untrusted_count}
                  </Badge>
                </div>
                {frontier.frontier.length > 0 && (
                  <ul className="space-y-1 font-mono text-caption">
                    {frontier.frontier.slice(0, 5).map((entry) => (
                      <li key={entry.run_id} className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-card px-2 py-1">
                        <span className="text-text">
                          {entry.code_family} [[{entry.n},{entry.k},{entry.d_proved}]] · FOM {entry.fom.toFixed(2)}
                        </span>
                        <span className="text-muted">CI↑ {formatLER(entry.ci_high)}</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </div>
        </div>
      )}
    </section>
  );
}
