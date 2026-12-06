'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';
import { Checkbox, Field, Select } from '@/components/ui/Forms';
import { authWhoami, fetchAccess, hasOperatorBearer } from '@/lib/api';
import {
  fetchLabClaims,
  fetchLabDisputes,
  reconcileMemoryLessons,
  recordLabClaim,
  resolveLabDispute,
  type LabClaimRecord,
  type LabDisputeRecord,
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
  const [includeHistorical, setIncludeHistorical] = useState(false);
  const [includeProposed, setIncludeProposed] = useState(false);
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
      const [c, d] = await Promise.all([
        fetchLabClaims({
          session_id: sessionId || undefined,
          include_historical: includeHistorical,
          include_proposed: includeProposed,
        }),
        fetchLabDisputes({
          session_id: sessionId || undefined,
        }),
      ]);
      if (seq !== loadSeqRef.current) return;
      setClaims(c);
      setDisputes(d);
    } catch (err) {
      if (seq === loadSeqRef.current) {
        setErrorMsg(err instanceof Error ? err.message : 'Failed to load lab claims');
      }
    } finally {
      if (seq === loadSeqRef.current) setLoading(false);
    }
  }, [includeHistorical, includeProposed, sessionId]);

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
      if (conditionsJson.trim()) {
        try {
          const parsed = JSON.parse(conditionsJson);
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            parsedConditions = parsed as Record<string, unknown>;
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
        status: 'executed',
      });
      if (!res.ok) {
        setErrorMsg(res.error);
      } else {
        setLastRelation(res.result.relation);
        setStatusMsg(
          `Claim ${res.result.claim.claim_id.slice(0, 12)} classified as ${res.result.relation.toUpperCase()}` +
          (res.result.dispute ? ` — opened dispute ${res.result.dispute.dispute_id.slice(0, 10)}` : '.'),
        );
        await load();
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
          <Field label="Conditions (JSON)" placeholder='{"noise":"si1000","decoder":"bplsd","rounds":2}' className="md:col-span-2" value={conditionsJson} onChange={(e) => setConditionsJson(e.target.value)} />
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
                </tr>
              </thead>
              <tbody>
                {claims.map((c) => (
                  <tr key={c.claim_id} className="hover:bg-fill-hover text-text">
                    <th scope="row" className="px-3 py-2 border-b border-border font-medium whitespace-nowrap">
                      <div>{c.subject} · {c.predicate}</div>
                      <div className="text-muted">{c.claim_id.slice(0, 12)} · {c.polarity}</div>
                    </th>
                    <td className="px-3 py-2 border-b border-border whitespace-nowrap">
                      {c.has_value && typeof c.value === 'number' ? c.value.toFixed(4) : '—'}
                      {c.has_ci && typeof c.ci_low === 'number' && typeof c.ci_high === 'number' && (
                        <div className="text-muted">[{c.ci_low.toFixed(4)}, {c.ci_high.toFixed(4)}]</div>
                      )}
                    </td>
                    <td className="px-3 py-2 border-b border-border max-w-[240px] truncate text-muted" title={JSON.stringify(c.conditions)}>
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
                      <Badge tone={claimTone(c.status)}>{c.status}</Badge>
                      {c.superseded_by && <div className="text-muted mt-0.5">→ {c.superseded_by.slice(0, 8)}</div>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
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
                  <pre className="rounded-chip bg-field border border-border p-2 text-[11px] font-code text-muted overflow-x-auto">
                    {JSON.stringify(d.discriminating_spec, null, 2)}
                  </pre>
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
