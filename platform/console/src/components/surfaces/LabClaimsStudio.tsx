'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { Checkbox, Field, Select } from '@/components/ui/Forms';
import { authWhoami, fetchAccess, hasOperatorBearer } from '@/domain/auth-state';
import { synthesizeContradictionExperiments } from '@/lib/rigor';
import { setLabClaimStatus, saveSessionMission } from '@/domain/research';
import { fetchJobs } from '@/domain/jobs';
import {
  fetchLabClaims,
  fetchLabDisputes,
  fetchQecRuns,
  reconcileMemoryLessons,
  recordLabClaim,
  resolveLabDispute,
  type LabClaimRecord,
  type LabDisputeRecord,
  type QecRunRecord,
} from '@/domain/research';

function claimTone(status: string): 'success' | 'warning' | 'danger' | 'info' | 'neutral' {
  const s = status.toLowerCase();
  if (s === 'executed' || s === 'reproduced' || s === 'accepted') return 'success';
  if (s === 'contested' || s === 'disputed') return 'danger';
  if (s === 'superseded' || s === 'retracted') return 'warning';
  if (s === 'proposed') return 'info';
  return 'neutral';
}

export function LabClaimsStudio({ sessionId }: { sessionId: string | null }) {
  const [claims, setClaims] = useState<LabClaimRecord[]>([]);
  const [disputes, setDisputes] = useState<LabDisputeRecord[]>([]);
  const [authBlocked, setAuthBlocked] = useState(false);
  const [needsSession, setNeedsSession] = useState(false);
  const [includeHistorical, setIncludeHistorical] = useState(false);
  const [includeProposed, setIncludeProposed] = useState(false);
  const [tableFilter, setTableFilter] = useState('');
  const [qecRuns, setQecRuns] = useState<QecRunRecord[]>([]);
  const [condNoise, setCondNoise] = useState('');
  const [condDecoder, setCondDecoder] = useState('');
  const [condRounds, setCondRounds] = useState('');
  const [condP, setCondP] = useState('');
  const [condDomain, setCondDomain] = useState<'qec' | 'chemistry'>('qec');
  const [condMolecule, setCondMolecule] = useState('');
  const [condBond, setCondBond] = useState('');
  const [condBasis, setCondBasis] = useState('');
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  // New claim form (placeholders only — never pre-fill synthetic defaults, RT-23)
  const [subject, setSubject] = useState('');
  const [predicate, setPredicate] = useState('');
  const [conditionsJson, setConditionsJson] = useState('');
  const [valueStr, setValueStr] = useState('');
  const [ciLowStr, setCiLowStr] = useState('');
  const [ciHighStr, setCiHighStr] = useState('');
  const [shotsStr, setShotsStr] = useState('');
  const [polarity, setPolarity] = useState<'positive' | 'negative'>('positive');
  const [evidenceRunIds, setEvidenceRunIds] = useState('');
  const [author, setAuthor] = useState('');
  const [lastRelation, setLastRelation] = useState<string | null>(null);
  const loadSeqRef = useRef(0);

  // Dispute resolution form
  const [resolvingId, setResolvingId] = useState<string | null>(null);
  const [winningClaimId, setWinningClaimId] = useState('');
  const [resolutionText, setResolutionText] = useState('');
  const [reconcileSummary, setReconcileSummary] = useState<{ retired: string[]; promoted: string[] } | null>(null);
  const [synthSpecs, setSynthSpecs] = useState<Record<string, Record<string, unknown>>>({});
  const [jobs, setJobs] = useState<Array<{ id: string; job_type: string }>>([]);
  const [inspectClaim, setInspectClaim] = useState<LabClaimRecord | null>(null);
  const [supersedeFor, setSupersedeFor] = useState<string | null>(null);
  const [supersedeBy, setSupersedeBy] = useState('');

  const handleSynthesizeDisputeExperiment = async (disputeId: string) => {
    if (!sessionId) {
      setErrorMsg('Select a campaign session first to synthesize a discriminating experiment.');
      return;
    }
    setBusy(true);
    setErrorMsg(null);
    try {
      const res = await synthesizeContradictionExperiments(sessionId, disputeId);
      if (!res.ok) {
        setErrorMsg(res.error);
      } else if (res.specs.length > 0) {
        setSynthSpecs((prev) => ({ ...prev, [disputeId]: res.specs[0] }));
        setStatusMsg(`Synthesized discriminating experiment spec for dispute ${disputeId.slice(0, 10)}.`);
      } else {
        setStatusMsg('No discriminating experiment spec returned for this dispute.');
      }
    } finally {
      setBusy(false);
    }
  };

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    setLoading(true);
    try {
      const access = await fetchAccess().catch(() => null);
      if (seq !== loadSeqRef.current) return;
      if (access?.mode === 'multi_lab' && !hasOperatorBearer()) {
        const me = await authWhoami().catch(() => null);
        if (seq !== loadSeqRef.current) return;
        if (!me?.authenticated) {
          setAuthBlocked(true);
          setClaims([]);
          setDisputes([]);
          return;
        }
      }
      setAuthBlocked(false);
      if (!sessionId && !hasOperatorBearer()) {
        setClaims([]);
        setDisputes([]);
        setQecRuns([]);
        setNeedsSession(true);
        setLoading(false);
        return;
      }
      setNeedsSession(false);
      const [c, d, runs] = await Promise.all([
        fetchLabClaims({
          session_id: sessionId || undefined,
          include_historical: includeHistorical,
          include_proposed: includeProposed,
        }),
        fetchLabDisputes({
          session_id: sessionId || undefined,
        }),
        sessionId ? fetchQecRuns({ session_id: sessionId, limit: 50 }).catch(() => []) : Promise.resolve([]),
      ]);
      if (seq !== loadSeqRef.current) return;
      setClaims(c);
      setDisputes(d);
      setQecRuns(runs);
    } catch (err) {
      if (seq === loadSeqRef.current) {
        setErrorMsg(err instanceof Error ? err.message : 'Failed to load lab claims');
      }
    } finally {
      if (seq === loadSeqRef.current) setLoading(false);
    }
  }, [includeHistorical, includeProposed, sessionId]);

  useEffect(() => {
    if (!sessionId) { queueMicrotask(() => setJobs([])); return; }
    let alive = true;
    void fetchJobs(sessionId).then((list) => {
      if (alive) setJobs(list
        .filter((j) => String(j.status).replace(/^JOB_STATUS_/i, '').toLowerCase() === 'completed')
        .map((j) => ({ id: j.id, job_type: j.job_type })));
    });
    return () => { alive = false; };
  }, [sessionId]);

  useEffect(() => {
    const timer = setTimeout(() => { void load(); }, 0);
    return () => clearTimeout(timer);
  }, [load]);

  const handleRecordClaim = async () => {
    setBusy(true);
    setErrorMsg(null);
    setLastRelation(null);
    try {
      let parsedConditions: Record<string, unknown> = {};
      if (condNoise.trim()) parsedConditions.noise = condNoise.trim();
      if (condDecoder.trim()) parsedConditions.decoder = condDecoder.trim();
      if (condRounds.trim() && Number.isFinite(Number(condRounds))) parsedConditions.rounds = Number(condRounds);
      if (condP.trim() && Number.isFinite(Number(condP))) parsedConditions.p = Number(condP);
      if (condMolecule.trim()) parsedConditions.molecule = condMolecule.trim();
      if (condBond.trim() && Number.isFinite(Number(condBond))) parsedConditions.bond_distance = Number(condBond);
      if (condBasis.trim()) parsedConditions.basis = condBasis.trim();
      if (conditionsJson.trim()) {
        try {
          const parsed = JSON.parse(conditionsJson);
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            parsedConditions = { ...parsedConditions, ...(parsed as Record<string, unknown>) };
          } else {
            throw new Error('Conditions must be a JSON object.');
          }
        } catch (err) {
          setErrorMsg(err instanceof Error ? err.message : 'Invalid conditions JSON.');
          return;
        }
      }
      const val = Number(valueStr);
      const lo = Number(ciLowStr);
      const hi = Number(ciHighStr);
      const sh = Number(shotsStr);
      const res = await recordLabClaim({
        session_id: sessionId || undefined,
        campaign_id: sessionId || 'default-qec-campaign',
        subject: subject.trim(),
        predicate: predicate.trim(),
        conditions: parsedConditions,
        value: Number.isFinite(val) ? val : undefined,
        has_value: valueStr.trim() !== '' && Number.isFinite(val),
        ci_low: Number.isFinite(lo) ? lo : undefined,
        ci_high: Number.isFinite(hi) ? hi : undefined,
        has_ci: ciLowStr.trim() !== '' && ciHighStr.trim() !== '' && Number.isFinite(lo) && Number.isFinite(hi),
        shots: Number.isFinite(sh) ? sh : 0,
        polarity,
        evidence_run_ids: evidenceRunIds.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean),
        author: author.trim() || 'researcher',
        status: 'proposed',
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setLastRelation(res.result.relation);
        setIncludeProposed(true);
        setStatusMsg(
          `Claim ${res.result.claim.claim_id.slice(0, 12)} classified as ${res.result.relation.toUpperCase()}` +
          (res.result.dispute ? ` — opened dispute ${res.result.dispute.dispute_id.slice(0, 10)}` : ' (proposed — now visible in table).'),
        );
        const [refreshedClaims, refreshedDisputes] = await Promise.all([
          fetchLabClaims({
            session_id: sessionId || undefined,
            include_historical: includeHistorical,
            include_proposed: true,
          }),
          fetchLabDisputes({ session_id: sessionId || undefined }),
        ]);
        setClaims(refreshedClaims);
        setDisputes(refreshedDisputes);
      }
    } finally {
      setBusy(false);
    }
  };

  const handleResolveDispute = async (dispute: LabDisputeRecord) => {
    if (!winningClaimId.trim()) {
      setErrorMsg('Select the winning claim ID to resolve the dispute.');
      return;
    }
    setBusy(true);
    setErrorMsg(null);
    try {
      const res = await resolveLabDispute(dispute.dispute_id, {
        session_id: sessionId || undefined,
        winning_claim_id: winningClaimId.trim(),
        resolution: resolutionText.trim() || 'Resolved via discriminating experiment evidence.',
        resolved_by: author.trim() || 'researcher',
      });
      if (!res.ok) {
        setErrorMsg(res.error ?? 'Dispute resolution refused.');
      } else {
        setResolvingId(null);
        setWinningClaimId('');
        setResolutionText('');
        setStatusMsg(`Resolved dispute ${dispute.dispute_id.slice(0, 10)}.`);
        await load();
      }
    } finally {
      setBusy(false);
    }
  };

  const handleReconcileLessons = async () => {
    setBusy(true);
    setErrorMsg(null);
    try {
      const res = await reconcileMemoryLessons(sessionId || undefined);
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setReconcileSummary({ retired: res.retired, promoted: res.promoted });
        setStatusMsg(
          `Hindsight lesson reconciliation complete: ${res.promoted.length} promoted, ${res.retired.length} retired.`,
        );
      }
    } finally {
      setBusy(false);
    }
  };

  const openDisputes = disputes.filter((d) => d.status === 'open');
  const activeCount = claims.filter((c) => ['executed', 'reproduced', 'accepted'].includes(c.status)).length;
  const disputedCount = claims.filter((c) => c.status === 'contested').length;

  return (
    <div className="space-y-4" data-testid="lab-claims-studio">
      {/* KPI Header */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-2">
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Active Claims (t_valid)</div>
          <div className="text-title font-code font-semibold text-text mt-0.5">{activeCount}</div>
        </div>
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Open Contradiction Disputes</div>
          <div className="text-title font-code font-semibold text-text mt-0.5">{openDisputes.length}</div>
        </div>
        <div className="rounded-row border border-border bg-card p-3">
          <div className="text-caption text-muted">Disputed Claims</div>
          <div className="text-title font-code font-semibold text-text mt-0.5">{disputedCount}</div>
        </div>
        <div className="rounded-row border border-border bg-card p-3 flex flex-col justify-between gap-1">
          <div className="text-caption text-muted">Hindsight Lesson Memory</div>
          <Button size="compact" variant="secondary" pending={busy} onClick={() => void handleReconcileLessons()}>
            Reconcile Lessons
          </Button>
        </div>
      </div>

      {needsSession && (
        <div role="status" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-caption text-warning-ink">
          Select or create a campaign to read lab claims and disputes. Unscoped reads are refused in multi-lab mode.
        </div>
      )}
      {authBlocked && (
        <div role="status" data-testid="claims-auth-notice" className="rounded-row border border-warning-edge bg-warning-wash px-3 py-2 text-caption text-warning-ink">
          Sign in to a Lab (Operations → Laboratories) to load claims and disputes in this multi-lab deployment.
        </div>
      )}
      {statusMsg && <p role="status" className="text-caption font-code text-info-ink">{statusMsg}</p>}
      {errorMsg && <p role="alert" className="text-caption font-code text-danger-ink">{errorMsg}</p>}
      {reconcileSummary && (
        <div className="rounded-row border border-border bg-card p-2.5 text-caption font-code text-muted">
          Reconciliation result · promoted: {reconcileSummary.promoted.length} · retired: {reconcileSummary.retired.length}
        </div>
      )}

      {/* Record & Classify Claim Form */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Record &amp; Classify Scientific Claim (M3)</div>
            <p className="text-caption text-muted">
              Automatic 5-way classification (`novel`, `duplicate`, `supports`, `condition-dependent`, `contradicts`, `supersedes`) with lineage-aware corroboration.
            </p>
          </div>
          {lastRelation && <Badge tone={lastRelation === 'contradicts' ? 'danger' : 'success'}>Relation: {lastRelation}</Badge>}
        </div>

        <div className="grid grid-cols-1 md:grid-cols-3 gap-2 text-caption">
          <Field label="Subject" placeholder="e.g. weight5_bb_18_4_3" value={subject} onChange={(e) => setSubject(e.target.value)} />
          <Field label="Predicate" placeholder="e.g. ler_at_p003" value={predicate} onChange={(e) => setPredicate(e.target.value)} />
          <Select
            label="Polarity"
            value={polarity}
            onChange={(e) => setPolarity(e.target.value as 'positive' | 'negative')}
            options={[
              { value: 'positive', label: 'positive' },
              { value: 'negative', label: 'negative' },
            ]}
          />
          <Field label="Value" placeholder="e.g. 0.012" value={valueStr} onChange={(e) => setValueStr(e.target.value)} />
          <div className="grid grid-cols-2 gap-1.5">
            <Field label="CI Low" placeholder="0.008" value={ciLowStr} onChange={(e) => setCiLowStr(e.target.value)} />
            <Field label="CI High" placeholder="0.018" value={ciHighStr} onChange={(e) => setCiHighStr(e.target.value)} />
          </div>
          <div className="grid grid-cols-2 gap-1.5">
            <Field label="Shots" placeholder="1000" value={shotsStr} onChange={(e) => setShotsStr(e.target.value)} />
            <Field label="Author" placeholder="researcher" value={author} onChange={(e) => setAuthor(e.target.value)} />
          </div>
          <div className="md:col-span-3 grid grid-cols-2 sm:grid-cols-4 gap-2">
            <Select
              label="Condition domain"
              value={condDomain}
              onChange={(e) => setCondDomain(e.target.value as 'qec' | 'chemistry')}
              options={[
                { value: 'qec', label: 'QEC (noise, decoder, rounds, p)' },
                { value: 'chemistry', label: 'Chemistry (molecule, bond, basis)' },
              ]}
            />
            {condDomain === 'qec' ? (
              <>
                <Field label="Condition: noise" placeholder="si1000" value={condNoise} onChange={(e) => setCondNoise(e.target.value)} />
                <Field label="Condition: decoder" placeholder="bplsd" value={condDecoder} onChange={(e) => setCondDecoder(e.target.value)} />
                <Field label="Condition: rounds" placeholder="2" value={condRounds} onChange={(e) => setCondRounds(e.target.value)} />
                <Field label="Condition: p" placeholder="0.003" value={condP} onChange={(e) => setCondP(e.target.value)} />
              </>
            ) : (
              <>
                <Field label="Condition: molecule" placeholder="H2 / LiH / H2O" value={condMolecule} onChange={(e) => setCondMolecule(e.target.value)} />
                <Field label="Condition: bond distance (Å)" placeholder="0.7414" value={condBond} onChange={(e) => setCondBond(e.target.value)} />
                <Field label="Condition: basis" placeholder="sto-3g" value={condBasis} onChange={(e) => setCondBasis(e.target.value)} />
              </>
            )}
          </div>
          <Field label="Extra Conditions (optional JSON)" placeholder='{"basis":"z"}' className="md:col-span-1" value={conditionsJson} onChange={(e) => setConditionsJson(e.target.value)} />
          <Select
            label="Add settled QEC run"
            value=""
            onChange={(e) => {
              const id = e.target.value;
              if (!id) return;
              const existing = evidenceRunIds.split(/[,\s]+/).map((s) => s.trim()).filter(Boolean);
              if (!existing.includes(id)) setEvidenceRunIds([...existing, id].join(', '));
            }}
            options={[
              {
                value: '',
                label: (qecRuns.length + jobs.length) > 0
                  ? `Pick from ${qecRuns.length + jobs.length} settled run(s)…`
                  : 'No settled runs recorded yet',
              },
              ...qecRuns.map((r) => ({
                value: r.run_id,
                label: `${r.code_family || 'css'} [[${r.n},${r.k},${r.d_proved || '?'}]] · ${r.run_id.slice(0, 12)}`,
              })),
              ...jobs.map((j) => ({
                value: j.id,
                label: `${j.job_type} job · ${j.id.slice(0, 12)}`,
              })),
            ]}
          />
          <Field label="Evidence Run IDs" placeholder="run_1, run_2" value={evidenceRunIds} onChange={(e) => setEvidenceRunIds(e.target.value)} />
        </div>

        <Button size="compact" variant="primary" pending={busy} onClick={() => void handleRecordClaim()}>
          Record &amp; Classify Claim
        </Button>
      </div>

      {/* Bitemporal Active Claims Table */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-label font-semibold text-text">Bitemporal Lab Claims Table</div>
            <p className="text-caption text-muted">
              Default query strictly excludes superseded &amp; retracted claims (0% stale leakage). Toggle audit mode to inspect full history.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-3 text-caption text-muted">
            <Field
              label="Filter subject / predicate"
              hideLabel
              placeholder="Filter subject or predicate…"
              value={tableFilter}
              onChange={(e) => setTableFilter(e.target.value)}
            />
            <Checkbox label="Show historical / superseded" checked={includeHistorical} onChange={(e) => setIncludeHistorical(e.target.checked)} />
            <Checkbox label="Include proposed" checked={includeProposed} onChange={(e) => setIncludeProposed(e.target.checked)} />
            <Button size="compact" variant="ghost" onClick={() => void load()} disabled={loading}>
              {loading ? 'Loading…' : 'Refresh'}
            </Button>
          </div>
        </div>

        {claims.length === 0 ? (
          <EmptyState title="No claims recorded yet">
            Submit a structured claim above to exercise bitemporal storage and 5-way contradiction detection.
          </EmptyState>
        ) : (
          <div
            tabIndex={0}
            role="region"
            aria-labelledby="bitemporal-claims-caption"
            className="overflow-auto max-w-full max-h-72 rounded-row border border-border bg-surface"
          >
            <table className="w-full border-separate border-spacing-0 text-left text-caption font-code">
              <caption id="bitemporal-claims-caption" className="sr-only">
                Bitemporal Scientific Claims
              </caption>
              <thead className="sticky top-0 z-10 bg-surface text-muted">
                <tr>
                  <th className="px-3 py-2 border-b border-border font-semibold">Subject / Predicate</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Value ± CI</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Conditions</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Corroboration / Lineage</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Status</th>
                  <th className="px-3 py-2 border-b border-border font-semibold">Actions</th>
                </tr>
              </thead>
              <tbody>
                {claims
                  .filter((c) => {
                    const q = tableFilter.trim().toLowerCase();
                    if (!q) return true;
                    return `${c.subject} ${c.predicate} ${c.status}`.toLowerCase().includes(q);
                  })
                  .map((c) => (
                  <tr key={c.claim_id} className="hover:bg-fill-hover text-text">
                    <th scope="row" className="px-3 py-2 border-b border-border font-medium min-w-[180px] max-w-[260px] break-words">
                      <div>{c.subject} · {c.predicate}</div>
                      <div className="text-muted">{c.claim_id.slice(0, 12)} · {c.polarity}</div>
                    </th>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      {c.has_value && typeof c.value === 'number' ? c.value.toFixed(4) : '—'}
                      {c.has_ci && typeof c.ci_low === 'number' && typeof c.ci_high === 'number' && (
                        <div className="text-muted">[{c.ci_low.toFixed(4)}, {c.ci_high.toFixed(4)}]</div>
                      )}
                    </td>
                    <td className="px-3 py-2 border-b border-border max-w-[200px] truncate text-muted" title={JSON.stringify(c.conditions)}>
                      {JSON.stringify(c.conditions)}
                    </td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      <div>
                        {c.corroboration_count >= 2
                          ? `×${c.corroboration_count} independent`
                          : '1 lineage (uncorroborated)'}
                      </div>
                      <div className="text-muted">lineage {c.lineage_hash.slice(0, 10)}…</div>
                    </td>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      <div className="flex flex-wrap items-center gap-1">
                        <Badge tone={claimTone(c.status)}>{c.status}</Badge>
                        {c.provenance_tier && (
                          <Badge tone={c.provenance_tier === 'ledger_verified' ? 'success' : 'neutral'}>
                            {c.provenance_tier}
                          </Badge>
                        )}
                      </div>
                      {c.superseded_by && <div className="text-muted mt-0.5">→ {c.superseded_by.slice(0, 8)}</div>}
                    </td>
                    <td className="px-3 py-2 border-b border-border">
                      <div className="flex flex-wrap gap-1">
                        {['proposed', 'executed', 'reproduced', 'contested'].includes(c.status) && (
                          <Button
                            size="compact"
                            variant="secondary"
                            onClick={() => {
                              setStatusMsg(null);
                              void setLabClaimStatus(c.claim_id, 'accepted', { reason: 'promoted in Lab Claims Studio', actor: 'operator' }).then((res) => {
                                if (!res.ok) setStatusMsg(`Promote refused: ${res.error}`);
                                else void load();
                              });
                            }}
                          >
                            Promote
                          </Button>
                        )}
                        {c.status !== 'retracted' && c.status !== 'superseded' && (
                          <Button
                            size="compact"
                            variant="ghost"
                            danger
                            onClick={() => {
                              setStatusMsg(null);
                              void setLabClaimStatus(c.claim_id, 'retracted', { reason: 'retracted in Lab Claims Studio', actor: 'operator' }).then((res) => {
                                if (!res.ok) setStatusMsg(`Retract refused: ${res.error}`);
                                else void load();
                              });
                            }}
                          >
                            Retract
                          </Button>
                        )}
                        <Button size="compact" variant="ghost" onClick={() => setInspectClaim(c)}>Inspect</Button>
                        {c.status !== 'retracted' && c.status !== 'superseded' && (
                          <Button size="compact" variant="ghost" onClick={() => { setSupersedeFor(c.claim_id); setSupersedeBy(''); }}>Supersede</Button>
                        )}
                      </div>
                      {supersedeFor === c.claim_id && (
                        <div className="mt-1 flex flex-wrap items-center gap-1">
                          <Field label="Superseding claim id" hideLabel value={supersedeBy} onChange={(e) => setSupersedeBy(e.target.value)} placeholder="new claim id" className="w-40" />
                          <Button size="compact" variant="secondary" onClick={() => {
                            if (!supersedeBy.trim()) { setStatusMsg('Superseding claim id is required.'); return; }
                            void setLabClaimStatus(c.claim_id, 'superseded', { reason: 'superseded in Lab Claims Studio', supersededBy: supersedeBy.trim(), actor: 'operator' }).then((res) => {
                              if (!res.ok) setStatusMsg(`Supersede refused: ${res.error}`);
                              else { setSupersedeFor(null); setSupersedeBy(''); void load(); }
                            });
                          }}>Confirm</Button>
                          <Button size="compact" variant="ghost" onClick={() => setSupersedeFor(null)}>Cancel</Button>
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {inspectClaim && (
          <div
            data-testid="lab-claim-inspector"
            className="rounded-row border border-accent-edge bg-surface p-3 space-y-2 text-caption"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="font-semibold text-text font-code">Claim {inspectClaim.claim_id}</span>
                <Badge tone={claimTone(inspectClaim.status)}>{inspectClaim.status}</Badge>
                {inspectClaim.provenance_tier && (
                  <Badge tone={inspectClaim.provenance_tier === 'ledger_verified' ? 'success' : 'neutral'}>
                    {inspectClaim.provenance_tier}
                  </Badge>
                )}
              </div>
              <Button size="compact" variant="ghost" onClick={() => setInspectClaim(null)}>Close</Button>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 font-code text-muted">
              <div>Subject/Predicate: <span className="text-text">{inspectClaim.subject} · {inspectClaim.predicate}</span></div>
              <div>Lineage: <span className="text-text">{inspectClaim.lineage_hash}</span></div>
              <div>Evidence runs: <span className="text-text">{(inspectClaim.evidence_run_ids ?? []).length > 0 ? (inspectClaim.evidence_run_ids ?? []).join(', ') : 'none'}</span></div>
              <div>Author / Recorded: <span className="text-text">{inspectClaim.author || 'operator'} · {inspectClaim.recorded_at}</span></div>
            </div>
            <pre className="max-h-60 overflow-auto rounded-chip bg-fill p-2 font-code text-caption">{JSON.stringify(inspectClaim, null, 2)}</pre>
          </div>
        )}
      </div>

      {/* Open Disputes Queue */}
      <div className="rounded-row border border-border bg-card p-3 space-y-2.5">
        <div className="text-label font-semibold text-text">Contradiction Disputes Queue ({disputes.length})</div>
        {disputes.length === 0 ? (
          <EmptyState title="No contradiction disputes">
            Record two claims on the same subject, predicate, and conditions with disjoint confidence intervals to trigger an automatic dispute.
          </EmptyState>
        ) : (
          <div className="space-y-2">
            {disputes.map((d) => (
              <div key={d.dispute_id} className="rounded-row border border-border bg-surface p-3 space-y-2" data-testid={`dispute-card-${d.dispute_id}`}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Badge tone={d.status === 'open' ? 'danger' : 'success'}>{d.status.toUpperCase()}</Badge>
                    <span className="text-label font-semibold text-text font-code">
                      {d.subject} · {d.predicate}
                    </span>
                  </div>
                  <span className="text-caption font-code text-muted">
                    {d.claim_a_id.slice(0, 10)} vs {d.claim_b_id.slice(0, 10)}
                  </span>
                </div>
                <p className="text-caption text-muted">{d.reason}</p>
                {d.discriminating_spec && (
                  <pre className="rounded-chip bg-field border border-border p-2 text-caption font-code text-muted overflow-x-auto">
                    {JSON.stringify(d.discriminating_spec, null, 2)}
                  </pre>
                )}
                {synthSpecs[d.dispute_id] && (
                  <div className="space-y-1">
                    <pre className="rounded-chip bg-info-wash/30 border border-info-edge p-2 text-caption font-code text-text overflow-x-auto">
                      {JSON.stringify(synthSpecs[d.dispute_id], null, 2)}
                    </pre>
                    <Button size="compact" variant="secondary" onClick={() => {
                      const spec = synthSpecs[d.dispute_id] as Record<string, unknown>;
                      const kind = String(spec.kind || '');
                      const domain = kind.startsWith('qec') ? 'qec' : kind === 'vqe' || kind === 'pes' ? 'experiment' : 'experiment';
                      void saveSessionMission(sessionId ?? '', {
                        mission_id: `mis_dispute_${d.dispute_id.slice(0, 10)}`,
                        session_id: sessionId,
                        objective: `Run the synthesized discriminating experiment for dispute ${d.dispute_id}`,
                        domain,
                        spec,
                        payload: spec,
                      }).then((res) => setStatusMsg('mission_id' in res ? `Mission draft created: ${res.mission_id}` : `Mission draft refused: ${res.error}`));
                    }}>Send to Mission</Button>
                  </div>
                )}
                {d.status === 'open' ? (
                  resolvingId === d.dispute_id ? (
                    <div className="grid grid-cols-1 md:grid-cols-3 gap-2 pt-2 border-t border-border">
                      <Select
                        label="Winning claim"
                        hideLabel
                        value={winningClaimId}
                        onChange={(e) => setWinningClaimId(e.target.value)}
                        options={[
                          { value: '', label: 'Select winning claim…' },
                          { value: d.claim_a_id, label: `Claim A (${d.claim_a_id.slice(0, 12)})` },
                          { value: d.claim_b_id, label: `Claim B (${d.claim_b_id.slice(0, 12)})` },
                        ]}
                      />
                      <Field
                        label="Resolution rationale"
                        hideLabel
                        placeholder="Resolution rationale"
                        value={resolutionText}
                        onChange={(e) => setResolutionText(e.target.value)}
                      />
                      <div className="flex items-center gap-1.5">
                        <Button size="compact" variant="primary" pending={busy} onClick={() => void handleResolveDispute(d)}>
                          Confirm Resolution
                        </Button>
                        <Button size="compact" variant="ghost" onClick={() => setResolvingId(null)}>
                          Cancel
                        </Button>
                      </div>
                    </div>
                  ) : (
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Button
                        size="compact"
                        variant="secondary"
                        onClick={() => {
                          setResolvingId(d.dispute_id);
                          setWinningClaimId(d.claim_b_id);
                        }}
                      >
                        Resolve Dispute
                      </Button>
                      {sessionId && (
                        <Button
                          size="compact"
                          variant="ghost"
                          disabled={busy}
                          onClick={() => void handleSynthesizeDisputeExperiment(d.dispute_id)}
                        >
                          Synthesize Discriminating Experiment
                        </Button>
                      )}
                    </div>
                  )
                ) : (
                  <div className="text-caption font-code text-success-ink">
                    Winner: {d.winning_claim_id?.slice(0, 12) ?? '—'} · {d.resolution}
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
