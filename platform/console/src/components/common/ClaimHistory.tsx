'use client';

import React, { useEffect, useState } from 'react';
import { History, MessageSquare, RefreshCw } from 'lucide-react';
import { appendLedgerEvent, fetchClaimProvenance, fetchClaimReviews, fetchClaimsPage, reviewClaim, sendChatMessage, type ClaimRecord, type ClaimReview } from '@/lib/api';
import type { ClaimProvenance } from '@/types';

function evidenceJob(record: ClaimRecord): string | null {
  try {
    const evidence = JSON.parse(record.evidence_json || '{}') as { job_id?: unknown };
    return typeof evidence.job_id === 'string' ? evidence.job_id : null;
  } catch {
    return null;
  }
}

export function ClaimHistory({ sessionId }: { sessionId: string | null }) {
  const [claims, setClaims] = useState<{
    sessionId: string;
    rows: ClaimRecord[];
    nextOffset: number;
    hasMore: boolean;
  } | null>(null);
  const [error, setError] = useState<{ sessionId: string; message: string } | null>(null);
  const [reviewing, setReviewing] = useState<string | null>(null);
  const [reviewed, setReviewed] = useState<Record<string, 'requested' | 'failed'>>({});
  const [reviews, setReviews] = useState<Record<string, ClaimReview[]>>({});
  const [reason, setReason] = useState('');
  const [nonce, setNonce] = useState(0);
  const [loadingMore, setLoadingMore] = useState(false);
  const [provenance, setProvenance] = useState<Record<string, ClaimProvenance | null>>({});
  const [openProvenance, setOpenProvenance] = useState<string | null>(null);

  const loadReviews = (sid: string, rowsToLoad: ClaimRecord[]) => {
    const slice = rowsToLoad.slice(0, 8);
    void Promise.all(slice.map(async (claim) => [claim.id, (await fetchClaimReviews(sid, claim.id)) ?? []] as const))
      .then((pairs) => { setReviews((prev) => ({ ...prev, ...Object.fromEntries(pairs) })); });
  };

  useEffect(() => {
    let cancelled = false;
    if (!sessionId) return () => { cancelled = true; };
    void fetchClaimsPage(sessionId, 50, 0).then((page) => {
      if (cancelled) return;
      if (page === null) setError({ sessionId, message: 'claim history unavailable' });
      else {
        setError(null);
        setClaims({ sessionId, rows: page.claims, nextOffset: page.next_offset, hasMore: page.has_more });
        loadReviews(sessionId, page.claims);
      }
    });
    return () => { cancelled = true; };
  }, [sessionId, nonce]);

  const rows = !sessionId ? [] : claims?.sessionId === sessionId ? claims.rows : null;
  const errorMessage = error?.sessionId === sessionId ? error.message : null;
  const hasMore = !sessionId ? false : claims?.sessionId === sessionId ? claims.hasMore : false;

  const loadOlder = async () => {
    if (!sessionId || !claims || claims.sessionId !== sessionId || loadingMore) return;
    setLoadingMore(true);
    try {
      const page = await fetchClaimsPage(sessionId, 50, claims.nextOffset);
      if (!page) { setError({ sessionId, message: 'older claim history unavailable' }); return; }
      setClaims((prev) => {
        if (!prev || prev.sessionId !== sessionId) return prev;
        const seen = new Set(prev.rows.map((row) => row.id));
        const merged = [...prev.rows, ...page.claims.filter((row) => !seen.has(row.id))];
        return { ...prev, rows: merged, nextOffset: page.next_offset, hasMore: page.has_more };
      });
      loadReviews(sessionId, page.claims);
      setError(null);
    } finally {
      setLoadingMore(false);
    }
  };

  const toggleProvenance = async (record: ClaimRecord) => {
    if (!sessionId) return;
    if (openProvenance === record.id) {
      setOpenProvenance(null);
      return;
    }
    setOpenProvenance(record.id);
    if (Object.prototype.hasOwnProperty.call(provenance, record.id)) return;
    const next = await fetchClaimProvenance(sessionId, record.id);
    setProvenance((prev) => ({ ...prev, [record.id]: next }));
  };

  const requestReview = async (record: ClaimRecord) => {
    if (!sessionId) return;
    setReviewing(record.id);
    try {
      const sealed = await appendLedgerEvent(sessionId, 'peer_review', {
        claim_id: record.id,
        verdict: record.verdict,
        action: 'review_requested',
        statement: record.statement,
      });
      const result = await sendChatMessage(
        sessionId,
        `[Claim review request ${record.id}] Re-verify this recorded verdict against its evidence: ${record.statement}`,
      );
      const sealedOk = Boolean(sealed && (sealed as { ok?: boolean }).ok !== false);
      setReviewed((prev) => ({ ...prev, [record.id]: sealedOk && result ? 'requested' : 'failed' }));
    } catch {
      setReviewed((prev) => ({ ...prev, [record.id]: 'failed' }));
    } finally {
      setReviewing(null);
    }
  };

  const decide = async (record: ClaimRecord, decision: ClaimReview['decision']) => {
    if (!sessionId) return;
    if (!reason.trim()) { setError({ sessionId, message: 'a review reason is required' }); return; }
    setReviewing(record.id);
    try {
      const review = await reviewClaim(sessionId, record.id, decision, reason);
      if (!review) { setError({ sessionId, message: 'claim review was refused or failed' }); return; }
      setReviews((prev) => ({ ...prev, [record.id]: [review, ...(prev[record.id] ?? [])] }));
      setReason('');
      setError(null);
    } catch {
      setError({ sessionId, message: 'claim review request failed; no decision was applied' });
    } finally {
      setReviewing(null);
    }
  };

  return (
    <section className="rounded-card border border-border bg-surface p-4 space-y-3" aria-label="Claim history">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <History className="w-4 h-4 text-accent" />
          <h3 className="text-body-strong font-semibold text-text">Claim history</h3>
        </div>
        <button
          type="button"
          onClick={() => setNonce((n) => n + 1)}
          className="inline-flex items-center gap-1 rounded-control-compact border border-border px-2 py-1 text-caption text-muted hover:text-text"
          aria-label="Refresh claim history"
        >
          <RefreshCw className="w-3 h-3" /> Refresh
        </button>
      </div>
      <p className="text-caption text-muted">
        Reviews are advisory: they are recorded and listed, but do not change the claim&apos;s recorded verdict.
      </p>
      <label className="block text-caption text-muted">
        Review reason (required for a decision)
        <input
          aria-label="Claim review reason"
          value={reason}
          onChange={(event) => setReason(event.target.value)}
          className="mt-1 w-full rounded-control-compact border border-border bg-field px-2 py-1 text-[12px] text-text placeholder:text-faint"
          placeholder="Why this decision is justified"
        />
      </label>
      {errorMessage && <p role="alert" className="text-[12px] text-warning">{errorMessage}</p>}
      {rows === null && !errorMessage && <p className="text-[12px] text-muted">Loading claims…</p>}
      {rows !== null && rows.length === 0 && (
        <p className="text-[12px] text-muted">No evaluated claims recorded for this session.</p>
      )}
      {rows !== null && rows.length > 0 && (
        <ol className="space-y-2">
          {rows.map((claim) => {
            const job = evidenceJob(claim);
            const review = reviewed[claim.id];
            return (
              <li key={claim.id} className="rounded-row border border-border bg-card p-3 space-y-1">
                <div className="flex flex-wrap items-center gap-2 text-caption">
                  <span className="font-code text-accent">{claim.id}</span>
                  <span className="rounded-capsule border border-border px-2 py-0.5 text-muted">{claim.turn_kind}</span>
                  <span className="rounded-capsule border border-border px-2 py-0.5 text-text">{claim.verdict}</span>
                  {job && <span className="font-code text-muted">job {job.slice(0, 8)}</span>}
                  <button
                    type="button"
                    onClick={() => void toggleProvenance(claim)}
                    aria-expanded={openProvenance === claim.id}
                    className="rounded-control-compact border border-border px-2 py-0.5 text-muted hover:text-text"
                  >
                    {openProvenance === claim.id ? 'Hide provenance' : 'Provenance'}
                  </button>
                  <span className="ml-auto text-faint">{claim.created_at}</span>
                </div>
                <p className="text-[12px] leading-relaxed text-text">{claim.statement}</p>
                {openProvenance === claim.id && (
                  <div className="rounded-row border border-border bg-surface px-2 py-1.5 text-caption text-muted" data-testid={`claim-provenance-${claim.id}`}>
                    {!Object.prototype.hasOwnProperty.call(provenance, claim.id) ? (
                      <span>Loading provenance…</span>
                    ) : provenance[claim.id] === null ? (
                      <span>Provenance unavailable — no evidence read was confirmed.</span>
                    ) : (
                      <>
                        <div className="flex flex-wrap items-center gap-2">
                          <span className={provenance[claim.id]!.summary.complete ? 'text-success' : 'text-warning'}>
                            {provenance[claim.id]!.summary.complete ? 'Complete' : 'Incomplete'}
                          </span>
                          <span>{`measured ${provenance[claim.id]!.summary.measured}`}</span>
                          <span>{`general knowledge ${provenance[claim.id]!.summary.general_knowledge ? 'yes' : 'no'}`}</span>
                        </div>
                        {provenance[claim.id]!.evidence.length === 0 ? (
                          <p className="mt-1">No evidence rows linked.</p>
                        ) : (
                          <ul className="mt-1 space-y-0.5">
                            {provenance[claim.id]!.evidence.map((row) => (
                              <li key={`${row.kind}-${row.created_at}-${row.job_id ?? row.source_ref ?? ''}`} className="font-code">
                                {row.kind}
                                {row.job_id ? ` · job ${row.job_id.slice(0, 8)}` : ''}
                                {row.source_ref ? ` · ${row.source_ref}` : ''}
                                {row.result_sha256 ? ` · ${row.result_sha256.slice(0, 18)}…` : ''}
                              </li>
                            ))}
                          </ul>
                        )}
                      </>
                    )}
                  </div>
                )}
                <div className="flex items-center gap-3 text-caption text-muted">
                  <span>α {claim.alpha < 0 ? 'not evaluated' : claim.alpha.toFixed(2)}</span>
                  <span>β {claim.beta < 0 ? 'not evaluated' : claim.beta.toFixed(2)}</span>
                  <span>γ {claim.gamma < 0 ? 'not evaluated' : claim.gamma.toFixed(2)}</span>
                  {reviews[claim.id]?.[0] && (
                    <span className="rounded-capsule border border-border px-2 py-0.5 text-text">
                      review: {reviews[claim.id][0].decision}
                    </span>
                  )}
                  {(['accepted', 'contested', 'reopened'] as const).map((decision) => (
                    <button
                      key={decision}
                      type="button"
                      disabled={reviewing === claim.id || !sessionId}
                      onClick={() => void decide(claim, decision)}
                      className="rounded-control-compact border border-border px-2 py-1 text-muted hover:text-text disabled:opacity-40"
                    >
                      {decision}
                    </button>
                  ))}
                  <button
                    type="button"
                    disabled={reviewing === claim.id || !sessionId}
                    onClick={() => void requestReview(claim)}
                    className="ml-auto inline-flex items-center gap-1 rounded-control-compact border border-border px-2 py-1 text-text disabled:opacity-40"
                  >
                    <MessageSquare className="w-3 h-3" />
                    {reviewing === claim.id ? 'Sending…' : review === 'requested' ? 'Review requested' : review === 'failed' ? 'Review failed' : 'Request review'}
                  </button>
                </div>
              </li>
            );
          })}
        </ol>
      )}
      {hasMore && (
        <button
          type="button"
          disabled={loadingMore}
          onClick={() => void loadOlder()}
          className="w-full rounded-control-compact border border-border px-2 py-1 text-caption text-muted hover:text-text disabled:opacity-40"
        >
          {loadingMore ? 'Loading older claims…' : 'Load older claims'}
        </button>
      )}
    </section>
  );
}
