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
  const [nullHyp, setNullHyp] = useState('LER(BB) >= LER(Surface d=3) under SI1000 p=0.003');
  const [stopRule, setStopRule] = useState('e_value >= 20');

  const load = useCallback(async () => {
    if (!sessionId) return;
    const [aw, pr, fr] = await Promise.all([
      fetchSessionAlphaWealth(sessionId),
      fetchSessionPreregistrations(sessionId),
      fetchSessionFrontierMap(sessionId),
    ]);
    setAlphaWealth(aw);
    setPreregs(pr);
    setFrontier(fr);
  }, [sessionId]);

  useEffect(() => {
    void load();
  }, [load]);

  const handleCommitPrereg = async () => {
    if (!sessionId) return;
    setBusy('prereg');
    setError(null);
    setNotice(null);
    const res = await commitSessionPreregistration(sessionId, {
      primary_endpoint: endpoint.trim() || 'logical_error_rate',
      null_hypothesis: nullHyp.trim() || 'H0: no improvement',
      alpha_budget: 0.05,
      sample_size_rule: 'shots >= 2000',
      stop_rule: stopRule.trim() || 'e_value >= 20',
      protocol_spec: { noise_model: 'si1000', decoder: 'bplsd', shots: 2000 },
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
    setBusy('eig');
    setError(null);
    setNotice(null);
    const res = await runSessionEIGSelection(sessionId, {
      hypotheses: [
        { hypothesis_id: 'H_bb', statement: 'Bivariate Bicycle lowers LER vs rotated surface at p=0.003', prior_prob: 0.5 },
        { hypothesis_id: 'H_surface', statement: 'Rotated surface matches or beats BB under SI1000 p=0.003', prior_prob: 0.5 },
      ],
      candidates: [
        {
          experiment_id: 'exp_uninformative_low_shots',
          description: 'Underpowered 128-shot probe',
          estimated_usd: 0,
          likelihoods: { H_bb: [0.52, 0.48], H_surface: [0.48, 0.52] },
        },
        {
          experiment_id: 'exp_si1000_matched_2000',
          description: 'Matched SI1000 p=0.003 BP+LSD vs PyMatching 2000-shot comparison',
          estimated_usd: 0,
          likelihoods: { H_bb: [0.92, 0.08], H_surface: [0.08, 0.92] },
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
