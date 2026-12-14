'use client';

import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Field, Select, TextArea } from '@/components/ui/Forms';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { formatLER } from '@/lib/format-science';
import {
  checkProtocolDiff,
  commitSessionPreregistration,
  convertReviewToTasks,
  fetchSessionAlphaWealth,
  fetchSessionFrontierMap,
  fetchSessionPreregistrations,
  recordAlphaWealthTest,
  runConfirmatoryCheck,
  runSessionEIGSelection,
  runStoppedEBH,
  runTasteAudit,
  parseJudgeCases,
  JUDGE_MIN_CASES,
  JUDGE_MIN_LABELS,
  synthesizeContradictionExperiments,
  type AlphaWealthState,
  type EIGSelectionResult,
  type FrontierMapState,
  type PreregistrationRecord,
} from '@/lib/rigor';
import { fetchHypotheses, fetchQecRuns, type QecRunRecord } from '@/domain/research';

/**
 * Console surface for P2 Statistical Rigor (Ed25519 preregistrations + anytime-valid
 * e-GAI alpha-wealth) and P3 Closed-Loop Discovery (EIG rival discriminator +
 * strict server_measured Pareto Frontier) (GA-07).
 */
export function DiscoveryRigorPanel({ sessionId }: { sessionId?: string }) {
  const [alphaWealth, setAlphaWealth] = useState<AlphaWealthState | null>(null);
  const [preregs, setPreregs] = useState<PreregistrationRecord[]>([]);
  const [frontier, setFrontier] = useState<FrontierMapState | null>(null);
  const [qecRuns, setQecRuns] = useState<QecRunRecord[]>([]);
  const [selectedRunId, setSelectedRunId] = useState('');
  const [eigSelected, setEigSelected] = useState<EIGSelectionResult | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // A-11: real judge cases, never a canned "reliable" fixture.
  const [judgeCasesText, setJudgeCasesText] = useState('');

  const [endpoint, setEndpoint] = useState('');
  const [nullHyp, setNullHyp] = useState('');
  const [stopRule, setStopRule] = useState('');
  const [alphaBudget, setAlphaBudget] = useState('');
  const [sampleRule, setSampleRule] = useState('');
  const [noiseModel, setNoiseModel] = useState('');
  const [decoder, setDecoder] = useState('');
  const [preregShots, setPreregShots] = useState('');

  // Editable rival hypotheses (hydrated from live session hypotheses when present)
  const [rivalAId, setRivalAId] = useState('');
  const [rivalAStmt, setRivalAStmt] = useState('');
  const [rivalBId, setRivalBId] = useState('');
  const [rivalBStmt, setRivalBStmt] = useState('');
  const [priorA, setPriorA] = useState('0.5');
  const [candExpId, setCandExpId] = useState('');
  const [candExpCost, setCandExpCost] = useState('0');
  const [candSensitivity, setCandSensitivity] = useState('');

  // Advanced P2/P3 audit controls
  const [eTestId, setETestId] = useState('');
  const [eValueStr, setEValueStr] = useState('');
  const [eAlphaSpend, setEAlphaSpend] = useState('');
  const [ebhValues, setEbhValues] = useState('');
  const [selectedPreregId, setSelectedPreregId] = useState('');
  const [reviewCritique, setReviewCritique] = useState('');
  const [auditOutput, setAuditOutput] = useState<{ label: string; payload: unknown } | null>(null);

  const load = useCallback(async () => {
    if (!sessionId) return;
    const [aw, pr, fr, hyps, runs] = await Promise.all([
      fetchSessionAlphaWealth(sessionId),
      fetchSessionPreregistrations(sessionId),
      fetchSessionFrontierMap(sessionId),
      fetchHypotheses(sessionId).catch(() => null),
      fetchQecRuns({ session_id: sessionId, limit: 50 }).catch(() => [] as QecRunRecord[]),
    ]);
    setAlphaWealth(aw);
    setPreregs(pr);
    setFrontier(fr);
    setQecRuns(runs);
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
      setRivalBId('H_baseline');
      setRivalBStmt('Baseline matches or outperforms the candidate under matched conditions');
    } else {
      // No recorded hypotheses: derive the rivals from the measured frontier
      // rather than defaulting to a fixture.
      const first = fr?.frontier?.[0];
      if (first) {
        setRivalAId(`H_${first.code_family || 'candidate'}`);
        setRivalAStmt(`Candidate ${first.code_family || 'code'} improves the primary endpoint over baseline`);
        setRivalBId('H_baseline');
        setRivalBStmt('Baseline matches or outperforms the candidate under matched noise');
        setEndpoint('logical_error_rate');
        setNoiseModel(first.noise_model || '');
        setDecoder(first.decoder || '');
        setCandExpId(`exp_matched_${first.noise_model || 'noise'}`);
        setCandSensitivity('0.90');
      }
    }
  }, [sessionId]);

  useEffect(() => {
    const timer = setTimeout(() => {
      void load();
    }, 0);
    return () => clearTimeout(timer);
  }, [load]);

  // F-10: every EIG candidate comes from a measured frontier run, and the
  // simulator-trust residual is the spread of repeated runs on the same
  // configuration. No literals, no canned candidate list.
  const eigCandidates = useMemo(() => {
    const entries = frontier?.frontier ?? [];
    if (entries.length === 0) return [] as Array<{ id: string; description: string; spec: Record<string, unknown>; ler: number; se: number; baseline: number }>;
    const baseline = Math.max(...entries.map((e) => e.logical_error_rate));
    return entries.map((e) => ({
      id: `eig_${e.run_id}`,
      description: `Re-measure ${e.code_family || 'code'} [[${e.n},${e.k},${e.d_proved}]] at p=${e.noise_model || 'matched'} with ${e.decoder || 'decoder'}`,
      spec: {
        run_id: e.run_id, code_family: e.code_family, n: e.n, k: e.k, d: e.d_proved,
        noise_model: e.noise_model, decoder: e.decoder, baseline_ler: baseline,
      },
      ler: e.logical_error_rate,
      se: Math.max(e.ci_high - e.logical_error_rate, 1e-9),
      baseline,
    }));
  }, [frontier]);

  const simCalibrationResidual = useMemo(() => {
    const groups = new Map<string, number[]>();
    for (const r of qecRuns) {
      if (!(r.logical_error_rate > 0)) continue;
      const key = [r.code_family, r.n, r.k, r.d_proved, r.noise_model, r.decoder, r.p_physical].join('|');
      const list = groups.get(key) ?? [];
      list.push(Math.log(r.logical_error_rate));
      groups.set(key, list);
    }
    const spreads: number[] = [];
    for (const list of groups.values()) {
      if (list.length < 2) continue;
      const mean = list.reduce((a, b) => a + b, 0) / list.length;
      const variance = list.reduce((a, b) => a + (b - mean) ** 2, 0) / (list.length - 1);
      spreads.push(Math.sqrt(variance));
    }
    if (spreads.length === 0) return { residual: 0, basis: 'no repeated settled runs; EIG left uncorrected' };
    spreads.sort((a, b) => a - b);
    return { residual: spreads[Math.floor(spreads.length / 2)], basis: `median log-LER spread across ${spreads.length} repeated configuration(s)` };
  }, [qecRuns]);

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
    const cost = Math.max(0, Number(candExpCost) || 0);
    const hA = rivalAId.trim() || 'H_candidate';
    const hB = rivalBId.trim() || 'H_baseline';
    setBusy('eig');
    setError(null);
    setNotice(null);
    if (eigCandidates.length === 0) {
      setError('No measured frontier runs: record a settled QEC run before selecting an EIG experiment.');
      setBusy(null);
      return;
    }
    const candidates = eigCandidates.map((c) => {
      // The discrimination probability comes from the measured gap divided by
      // the run's own upper confidence width; no hand-entered fixture.
      const signal = Math.abs(c.baseline - c.ler) / c.se;
      const pSupportA = 1 / (1 + Math.exp(-2 * signal));
      return {
        experiment_id: c.id,
        description: c.description,
        spec: { ...c.spec, shots: Number(preregShots) || 2000 },
        estimated_usd: cost,
        likelihoods: { [hA]: [Number((1 - pSupportA).toFixed(6)), Number(pSupportA.toFixed(6))], [hB]: [Number(pSupportA.toFixed(6)), Number((1 - pSupportA).toFixed(6))] },
      };
    });
    const res = await runSessionEIGSelection(sessionId, {
      hypotheses: [
        { hypothesis_id: hA, statement: rivalAStmt.trim() || hA, prior_prob: pA },
        { hypothesis_id: hB, statement: rivalBStmt.trim() || hB, prior_prob: Number((1 - pA).toFixed(4)) },
      ],
      candidates,
      sim_calibration_residual: simCalibrationResidual.residual,
      sim_calibration_tolerance: 0.01,
    });
    if (!res.ok) {
      setError(res.error);
    } else {
      setEigSelected(res.selected);
      setNotice(`EIG selected ${res.selected.experiment_id} (${res.selected.adjusted_bits.toFixed(3)} bits).`);
    }
    setBusy(null);
  };

  const handleRecordAlphaTest = async () => {
    if (!sessionId) return;
    const eVal = Number(eValueStr);
    const aSpend = Number(eAlphaSpend);
    if (!Number.isFinite(eVal) || eVal < 0 || !Number.isFinite(aSpend) || aSpend <= 0) {
      setError('Enter valid e_value >= 0 and alpha_spend > 0.');
      return;
    }
    setBusy('alpha-test');
    setError(null);
    const res = await recordAlphaWealthTest(sessionId, {
      test_id: eTestId.trim() || `test_${Date.now()}`,
      e_value: eVal,
      alpha_spend: aSpend,
    });
    if (!res.ok) setError(res.error);
    else {
      setAlphaWealth(res.alpha_wealth);
      setAuditOutput({ label: 'Alpha-Wealth e-GAI Step', payload: res.step });
      setNotice(`Recorded e-GAI test (wealth remaining ${res.alpha_wealth.wealth_remaining.toFixed(4)}).`);
    }
    setBusy(null);
  };

  const handleProtocolDiff = async () => {
    if (!sessionId) return;
    const pid = selectedPreregId || preregs[0]?.id || '';
    if (!pid) {
      setError('Commit a preregistration first to check protocol diff.');
      return;
    }
    setBusy('protocol-diff');
    setError(null);
    const res = await checkProtocolDiff(sessionId, {
      preregistration_id: pid,
      executed_spec: { noise_model: noiseModel, decoder, shots: Number(preregShots) || 2000 },
    });
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: `Protocol Diff (${pid})`, payload: res.diff });
      setNotice(`Protocol diff checked against ${pid}.`);
    }
    setBusy(null);
  };

  const handleConfirmatoryCheck = async () => {
    if (!sessionId) return;
    const pid = selectedPreregId || preregs[0]?.id || '';
    setBusy('confirmatory');
    setError(null);
    const res = await runConfirmatoryCheck(sessionId, {
      preregistration_id: pid,
      executed_at: new Date().toISOString(),
      executed_spec: { noise_model: noiseModel, decoder, shots: Number(preregShots) || 2000 },
      e_value: Number(eValueStr) || 20,
      alpha_spend: Number(eAlphaSpend) || 0.01,
    });
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: 'Confirmatory Gate Verdict', payload: res.verdict });
      setNotice('Confirmatory claim gate evaluated.');
    }
    setBusy(null);
  };

  const handleRunEBH = async () => {
    if (!sessionId) return;
    const vals = ebhValues.split(/[,\s]+/).map((s) => Number(s)).filter((n) => Number.isFinite(n) && n >= 0);
    if (vals.length === 0) {
      setError('Enter comma-separated non-negative e-values.');
      return;
    }
    setBusy('ebh');
    setError(null);
    const res = await runStoppedEBH(sessionId, { e_values: vals, alpha: Number(alphaBudget) || 0.05 });
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: 'Stopped Closed e-BH (FDR)', payload: res.ebh });
      setNotice(`Evaluated e-BH across ${vals.length} e-values.`);
    }
    setBusy(null);
  };

  const handleContradictionSynth = async () => {
    if (!sessionId) return;
    setBusy('contradiction');
    setError(null);
    const res = await synthesizeContradictionExperiments(sessionId);
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: `Contradiction Experiments (${res.specs.length})`, payload: res.specs });
      setNotice(`Synthesized ${res.specs.length} discriminating experiment spec(s) from open disputes.`);
    }
    setBusy(null);
  };

  const handleReviewToTasks = async () => {
    if (!sessionId || !reviewCritique.trim()) return;
    setBusy('review-tasks');
    setError(null);
    const res = await convertReviewToTasks(sessionId, [
      { id: `crit_${Date.now()}`, severity: 'major', claim: reviewCritique.trim(), section: 'results' },
    ]);
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: `Review → Tasks (${res.tasks.length})`, payload: res.tasks });
      setNotice(`Converted review critique into ${res.tasks.length} actionable task(s).`);
    }
    setBusy(null);
  };

  const handleTasteAudit = async () => {
    if (!sessionId) return;
    const parsed = parseJudgeCases(judgeCasesText);
    if (parsed.error) {
      setError(parsed.error);
      return;
    }
    setBusy('taste-audit');
    setError(null);
    const res = await runTasteAudit(sessionId, parsed.cases as unknown as Array<Record<string, unknown>>);
    if (!res.ok) setError(res.error);
    else {
      setAuditOutput({ label: 'Automated Judge Taste Audit', payload: res.report });
      setNotice('Judge calibration taste audit completed.');
    }
    setBusy(null);
  };

  const judgeParse = parseJudgeCases(judgeCasesText);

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
              <div className="space-y-1.5">
                <div className="font-mono text-caption tabular-nums text-muted">
                  tests: {alphaWealth.tests_count} · rejections: {alphaWealth.rejections_count} · preregistrations: {preregs.length}
                </div>
                {Array.isArray(alphaWealth.history) && alphaWealth.history.length > 0 && (
                  <div className="overflow-x-auto rounded-control border border-border bg-card" data-testid="alpha-wealth-history">
                    <table className="w-full text-left font-mono text-caption">
                      <thead className="border-b border-border bg-surface text-muted">
                        <tr>
                          <th className="px-2 py-1 font-semibold">Test ID</th>
                          <th className="px-2 py-1 font-semibold">e-value</th>
                          <th className="px-2 py-1 font-semibold">α spend</th>
                          <th className="px-2 py-1 font-semibold">Verdict</th>
                          <th className="px-2 py-1 font-semibold">Wealth</th>
                        </tr>
                      </thead>
                      <tbody>
                        {alphaWealth.history.slice(-8).reverse().map((step, idx) => (
                          <tr key={`${step.test_id}-${idx}`} className="border-b border-border last:border-0 text-text">
                            <td className="px-2 py-1">{step.test_id}</td>
                            <td className="px-2 py-1">{String(Math.round(Number(step.e_value) * 1000) / 1000)}</td>
                            <td className="px-2 py-1">{String(Math.round(Number(step.alpha_spent) * 10000) / 10000)}</td>
                            <td className="px-2 py-1">
                              <Badge tone={step.rejected ? 'success' : 'neutral'}>{step.rejected ? 'rejected' : 'retained'}</Badge>
                            </td>
                            <td className="px-2 py-1">
                              {step.wealth_after != null ? String(Math.round(Number(step.wealth_after) * 10000) / 10000) : '—'}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
              </div>
            )}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <Field label="Primary endpoint" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
              <Field label="Stopping rule" value={stopRule} onChange={(e) => setStopRule(e.target.value)} />
              <Field label="Alpha budget" value={alphaBudget} onChange={(e) => setAlphaBudget(e.target.value)} />
              <Field label="Sample size rule" value={sampleRule} onChange={(e) => setSampleRule(e.target.value)} />
              <Select
                label="Settled run (fills protocol)"
                value={selectedRunId}
                onChange={(e) => {
                  const id = e.target.value;
                  setSelectedRunId(id);
                  const run = qecRuns.find((r) => r.run_id === id);
                  if (run) {
                    setNoiseModel(run.noise_model || '');
                    setDecoder(run.decoder || '');
                    setPreregShots(String(run.shots || ''));
                  }
                }}
                options={[
                  { value: '', label: qecRuns.length > 0 ? `Pick from ${qecRuns.length} settled run(s)…` : 'No settled runs recorded yet' },
                  ...qecRuns.map((r) => ({
                    value: r.run_id,
                    label: `${r.code_family || 'qec'} [[${r.n},${r.k},${r.d_proved || '?'}]] · ${r.noise_model || 'noise'} · ${r.run_id.slice(0, 10)}`,
                  })),
                ]}
              />
              <Field label="Noise model" value={noiseModel} onChange={(e) => setNoiseModel(e.target.value)} />
              <Field label="Decoder" value={decoder} onChange={(e) => setDecoder(e.target.value)} />
              <Field label="Shots" value={preregShots} onChange={(e) => setPreregShots(e.target.value)} />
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
            <p className="text-caption font-mono text-muted" data-testid="rigor-eig-sources">
              {eigCandidates.length} measured EIG candidate{eigCandidates.length === 1 ? '' : 's'} · residual {simCalibrationResidual.residual.toExponential(2)} ({simCalibrationResidual.basis})
            </p>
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
                  <Badge tone="neutral">unproved distance: {frontier.unproved_distance_count ?? 0}</Badge>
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
                        <span className="text-muted">
                          {entry.ci_high > 0 ? `CI↑ ${formatLER(entry.ci_high)}` : 'distance proof'}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {sessionId && (
        <details className="rounded-row border border-border bg-surface p-3 space-y-2.5" data-testid="rigor-advanced-audits">
          <summary className="cursor-pointer text-label font-semibold text-text">
            Advanced P2/P3 Audits (Alpha-Wealth Tests, Protocol Diff, Confirmatory Gate, e-BH, Contradictions &amp; Taste Audit)
          </summary>
          <div className="mt-2.5 grid grid-cols-1 md:grid-cols-2 gap-3 text-caption">
            <div className="rounded-control border border-border bg-card p-2.5 space-y-2">
              <div className="font-semibold text-text">P2 Statistical Controls</div>
              <div className="grid grid-cols-3 gap-1.5">
                <Field label="Test ID" value={eTestId} onChange={(e) => setETestId(e.target.value)} />
                <Field label="e-value" value={eValueStr} onChange={(e) => setEValueStr(e.target.value)} />
                <Field label="α spend" value={eAlphaSpend} onChange={(e) => setEAlphaSpend(e.target.value)} />
              </div>
              <Field label="e-BH e-values (comma-separated)" value={ebhValues} onChange={(e) => setEbhValues(e.target.value)} />
              {preregs.length > 0 && (
                <select
                  aria-label="Select preregistration for diff"
                  value={selectedPreregId || preregs[0]?.id || ''}
                  onChange={(e) => setSelectedPreregId(e.target.value)}
                  className="w-full rounded-control-compact bg-field border border-border px-2 py-1 text-caption font-mono text-text"
                >
                  {preregs.map((p) => (
                    <option key={p.id} value={p.id}>{p.id} · {p.primary_endpoint}</option>
                  ))}
                </select>
              )}
              <div className="flex flex-wrap gap-1.5">
                <Button size="compact" variant="secondary" pending={busy === 'alpha-test'} onClick={() => void handleRecordAlphaTest()}>
                  Record e-GAI Test
                </Button>
                <Button size="compact" variant="ghost" pending={busy === 'protocol-diff'} onClick={() => void handleProtocolDiff()}>
                  Protocol Diff
                </Button>
                <Button size="compact" variant="ghost" pending={busy === 'confirmatory'} onClick={() => void handleConfirmatoryCheck()}>
                  Confirmatory Check
                </Button>
                <Button size="compact" variant="ghost" pending={busy === 'ebh'} onClick={() => void handleRunEBH()}>
                  Run e-BH FDR
                </Button>
              </div>
            </div>

            <div className="rounded-control border border-border bg-card p-2.5 space-y-2">
              <div className="font-semibold text-text">P3 Closed-Loop Diagnostics</div>
              <Field label="Peer-review critique" value={reviewCritique} onChange={(e) => setReviewCritique(e.target.value)} />
              <div className="flex flex-wrap gap-1.5">
                <Button size="compact" variant="secondary" pending={busy === 'contradiction'} onClick={() => void handleContradictionSynth()}>
                  Synthesize Contradictions
                </Button>
                <Button size="compact" variant="ghost" pending={busy === 'review-tasks'} onClick={() => void handleReviewToTasks()}>
                  Review → Tasks
                </Button>
                <Button size="compact" variant="ghost" pending={busy === 'taste-audit'} onClick={() => void handleTasteAudit()}>
                  Run Taste Audit
                </Button>
              </div>
              <TextArea
                label="Judge cases (JSON)"
                hideLabel
                value={judgeCasesText}
                onChange={(e) => setJudgeCasesText(e.target.value)}
                rows={4}
                placeholder={'[{"id":"c1","chosen":"A","a_position":"first","a_labeled_expert":true,"human_choice":"A"}, …]'}
              />
              <div className="text-caption text-muted">
                {judgeParse.cases.length} case(s) · {judgeParse.labels} human label(s) · needs ≥{JUDGE_MIN_CASES} cases and ≥{JUDGE_MIN_LABELS} labels
                {judgeParse.error ? ` · ${judgeParse.error}` : ''}
              </div>
            </div>
          </div>
          {auditOutput && (
            <div className="rounded-control border border-info-edge bg-card p-2.5 space-y-1" data-testid="rigor-audit-output">
              <div className="font-semibold text-info-ink">{auditOutput.label}</div>
              <VerdictValue value={auditOutput.payload} />
            </div>
          )}
        </details>
      )}
    </section>
  );
}


/** Structured verdict card: labeled checks instead of a raw JSON dump. */
function VerdictValue({ value }: { value: unknown }) {
  if (value === null || value === undefined) return <span className="text-muted">—</span>;
  if (typeof value === 'boolean') {
    return <Badge tone={value ? 'success' : 'warning'}>{value ? 'pass' : 'fail'}</Badge>;
  }
  if (typeof value === 'number') {
    return <span className="font-mono tabular-nums text-text">{Number.isFinite(value) ? Number(value.toPrecision(6)).toString() : String(value)}</span>;
  }
  if (typeof value === 'string') return <span className="font-mono text-text break-words">{value}</span>;
  if (Array.isArray(value)) {
    if (value.length === 0) return <span className="text-muted">none</span>;
    return (
      <ul className="space-y-0.5 pl-3 list-disc">
        {value.map((item, i) => (
          <li key={i} className="text-caption"><VerdictValue value={item} /></li>
        ))}
      </ul>
    );
  }
  if (typeof value === 'object') {
    return (
      <dl className="space-y-0.5">
        {Object.entries(value as Record<string, unknown>).map(([key, item]) => (
          <div key={key} className="flex flex-wrap items-baseline gap-2 text-caption">
            <dt className="font-mono text-muted">{key}</dt>
            <dd><VerdictValue value={item} /></dd>
          </div>
        ))}
      </dl>
    );
  }
  return <span className="font-mono text-text">{String(value)}</span>;
}
