'use client';

import React, { useState, useEffect, useMemo } from 'react';
import { FlaskConical, ChevronDown, ChevronUp, AlertTriangle } from 'lucide-react';
import { Lab, Session } from '@/types';
import { fetchLabs, fetchSessions, authWhoami, fetchAccess, hasOperatorBearer, wasRecentAuthFailure, AUTH_CHANGED_EVENT } from '@/lib/api';
import { fmtMoney } from '@/lib/guards';
import { LabOpsPanel } from '@/components/common/LabOpsPanel';
import { AuthPanel } from '@/components/common/AuthPanel';
import { CreateLabPanel } from '@/components/common/CreateLabPanel';
import { TenantGrantPanel } from '@/components/common/TenantGrantPanel';
import { LabMembersPanel } from '@/components/common/LabMembersPanel';
import { KeyRecoveryPanel } from '@/components/common/KeyRecoveryPanel';
import { SessionRefundPanel } from '@/components/common/SessionRefundPanel';

function pct(spent: number, ceiling: number): number | null {
  if (!Number.isFinite(spent) || !Number.isFinite(ceiling) || !(ceiling > 0)) return null;
  return Math.min(100, Math.round((spent / ceiling) * 100));
}

export function LabsView() {
  const [labs, setLabs] = useState<Lab[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [open, setOpen] = useState<Record<string, boolean>>({});
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Auth signal for the empty state: an empty lab list after a 401 (or
  // with no authenticated session) is a refusal, not a genuine empty.
  // The wrapper returns [] for both, so this separate signal decides.
  const [authed, setAuthed] = useState<boolean | null>(null);

  // Refetch labs (U1-b: server owns tenant state — every accepted
  // ceiling/status/refund/admin-key mutation re-reads it).
  const reload = async () => {
    const l = await fetchLabs();
    setLabs(l);
  };

  useEffect(() => {
    let live = true;
    (async () => {
      try {
        // E2E-14: Check deployment mode first when /api/access is available so
        // signed-out multi-lab loads do not fire avoidable 401 calls to
        // /api/tenants and /api/sessions. When /api/access is absent or single-lab,
        // keep the immediate fetch behavior (including when whoami is slow).
        const access = await fetchAccess().catch(() => null);
        if (!live) return;
        if (access?.mode === 'multi_lab' && !hasOperatorBearer()) {
          const me = await authWhoami().catch(() => null);
          if (!live) return;
          const isAuthed = me?.authenticated === true;
          setAuthed(isAuthed);
          if (!isAuthed) {
            setLabs([]);
            setSessions([]);
            setLoaded(true);
            return;
          }
          const [l, s] = await Promise.all([fetchLabs(), fetchSessions()]);
          if (!live) return;
          setLabs(l);
          setSessions(s);
          setLoaded(true);
          return;
        }
        const [l, s] = await Promise.all([fetchLabs(), fetchSessions()]);
        if (!live) return;
        setLabs(l);
        setSessions(s);
        setLoaded(true);
        const me = await authWhoami().catch(() => null);
        if (!live) return;
        const isAuthed = me?.authenticated === true;
        setAuthed(isAuthed);
      } catch (e) {
        if (!live) return;
        setError(e instanceof Error ? e.message : String(e));
        setLoaded(true);
      }
    })();
    return () => {
      live = false;
    };
  }, []);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof AUTH_CHANGED_EVENT !== 'string') return;
    const onAuthChanged = () => {
      authWhoami()
        .then((me) => setAuthed(me?.authenticated === true))
        .catch(() => setAuthed(false));
      void reload();
    };
    window.addEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
    return () => window.removeEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
  }, []);

  const byLab = useMemo(() => {
    const m: Record<string, Session[]> = {};
    for (const s of sessions) {
      const key = s.tenant_id || 'default';
      (m[key] ??= []).push(s);
    }
    return m;
  }, [sessions]);

  if (!loaded) {
    // Wave-3: honest first-load skeleton for the lab list (gated on the
    // existing loaded flag — refused-vs-empty logic below is untouched).
    return (
      <div className="space-y-2.5">
        <div className="text-muted text-body-strong">Loading laboratories…</div>
        <div data-testid="labs-skeleton" className="space-y-2" aria-hidden="true">
          <div className="h-16 rounded-card bg-tile border border-border animate-pulse" />
          <div className="h-16 rounded-card bg-tile border border-border animate-pulse" />
          <div className="h-16 rounded-card bg-tile border border-border animate-pulse" />
        </div>
      </div>
    );
  }
  if (error) {
    return (
      <div className="p-3 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-label">
        Laboratories unavailable — nothing loaded ({error.slice(0, 200)}).
      </div>
    );
  }
  if (labs.length === 0) {
    // Refused (401 / no session) reads as a login prompt anchored to the
    // Operator session panel — never as a fake "no laboratories" empty.
    // wasRecentAuthFailure covers a 401 that raced this render; the
    // whoami result covers a steady logged-out state.
    if (wasRecentAuthFailure() || authed === false) {
      return (
        <div className="space-y-3">
          <div className="p-3 rounded-row bg-warning-wash border border-warning-edge text-warning-ink text-label">
            Sign in to manage laboratories. Research campaigns are under Campaigns.{' '}
            <a href="#operator-session" className="underline hover:opacity-80">
              Sign in below
            </a>
            .
          </div>
          <div id="operator-session">
            <AuthPanel labs={[]} />
          </div>
          <CreateLabPanel onCreated={reload} />
        </div>
      );
    }
    return (
      <div className="space-y-3">
        <div className="text-muted text-body-strong">No laboratories registered.</div>
        <CreateLabPanel onCreated={reload} />
      </div>
    );
  }

  if (labs.length > 0 && authed !== true) {
    const keylessLabs = labs.filter((lab) => !(lab.admin_pubkey_hex || '').trim());
    return (
      <div className="space-y-3">
        <p className="text-[12px] text-muted">
          Laboratories are administered by a lab admin. Sign in to manage this lab; research campaigns remain under Campaigns.
        </p>
        <AuthPanel labs={labs} />
        {keylessLabs.length > 0 && (
          <div className="space-y-2 rounded-card border border-warning-edge bg-surface p-3" data-testid="labs-bootstrap-panel">
            <p className="text-label font-semibold text-text">
              First-run lab bootstrap — register an admin key to enable sign-in
            </p>
            {keylessLabs.map((lab) => (
              <div key={lab.id} className="space-y-1">
                <div className="text-label text-muted font-mono">{lab.display_name || lab.id}</div>
                <LabOpsPanel lab={lab} onChanged={reload} />
              </div>
            ))}
          </div>
        )}
        <CreateLabPanel onCreated={reload} />
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <p className="text-[12px] text-muted">
        Laboratories are for multi-lab administration. Research campaigns live under Campaigns.
      </p>
      <AuthPanel labs={labs} />
      <details className="rounded-card border border-border bg-surface p-3">
        <summary className="cursor-pointer text-label font-semibold text-text">Advanced lab administration</summary>
        <div className="mt-3 space-y-3">
          <CreateLabPanel onCreated={reload} />
          <LabMembersPanel labs={labs} />
          <TenantGrantPanel labs={labs} />
          <KeyRecoveryPanel labs={labs} />
          <SessionRefundPanel labs={labs} sessions={sessions} />
        </div>
      </details>
      {labs.map((lab) => {
        const spent = typeof lab.spent_usd === 'number' && Number.isFinite(lab.spent_usd) ? lab.spent_usd : null;
        const ceiling = typeof lab.spend_ceiling_usd === 'number' && Number.isFinite(lab.spend_ceiling_usd) ? lab.spend_ceiling_usd : null;
        const unbounded = ceiling == null || !(ceiling > 0);
        const used = !unbounded && spent != null && ceiling != null ? pct(spent, ceiling) : null;
        const hot = used != null && used >= 90;
        const labSessions = byLab[lab.id] || [];
        const expanded = !!open[lab.id];
        return (
          <div
            key={lab.id}
            className="rounded-card bg-surface border border-border p-4"
          >
            <button
              className="w-full flex items-center justify-between text-left"
              onClick={() => setOpen((o) => ({ ...o, [lab.id]: !o[lab.id] }))}
              aria-expanded={expanded}
            >
              <span className="flex items-center space-x-2">
                <FlaskConical className="w-4 h-4 text-info-ink" />
                <span className="text-text font-medium text-body-strong">
                  {lab.display_name || lab.id}
                </span>
                <span className="text-[12px] font-mono px-1.5 py-0.5 rounded-chip border bg-tile text-label-secondary border-border">
                  {lab.autonomy_level}
                </span>
                {lab.status !== 'active' && (
                  <span className="text-[12px] font-mono px-1.5 py-0.5 rounded-chip border bg-warning-wash text-warning-ink border-warning-edge">
                    {lab.status}
                  </span>
                )}
                {unbounded && (
                  <span className="text-[12px] font-mono px-1.5 py-0.5 rounded-chip border bg-danger-wash text-danger-ink border-danger-edge">
                    NO-CEILING · UNBOUNDED
                  </span>
                )}
              </span>
              <span className="flex items-center space-x-2 text-label text-label-secondary">
                {unbounded ? (
                  <span>{spent != null ? fmtMoney(spent) : '—'} / UNBOUNDED (no ceiling)</span>
                ) : (
                  <span>{`${spent != null ? fmtMoney(spent) : '—'} / ${ceiling != null ? fmtMoney(ceiling) : '—'} (${used ?? '—'}%)`}</span>
                )}
                {hot && <AlertTriangle className="w-3.5 h-3.5 text-warning-ink" />}
                {expanded ? (
                  <ChevronUp className="w-4 h-4" />
                ) : (
                  <ChevronDown className="w-4 h-4" />
                )}
              </span>
            </button>
            <div
              className="mt-2 h-1.5 rounded-capsule bg-tile"
              role="progressbar"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={unbounded ? 100 : (used ?? 0)}
              aria-valuetext={unbounded ? 'unbounded (no ceiling)' : `${used ?? '—'}% of ceiling`}
              aria-label={`Spend for ${lab.display_name || lab.id}`}
            >
              {unbounded ? (
                <div className="h-1.5 rounded-capsule bg-danger" style={{ width: '100%' }} title="No ceiling — unbounded spend alarm" />
              ) : (
                <div
                  className={`h-1.5 rounded-capsule ${hot ? 'bg-warning' : 'bg-accent'}`}
                  style={{ width: `${used ?? 0}%` }}
                />
              )}
            </div>
            {expanded && (
              <div className="mt-3 space-y-1.5">
                {/* U1-b: operator writes (ceiling/suspend/refund/admin) —
                    bearer + admin envelope, refusals verbatim. */}
                <LabOpsPanel lab={lab} onChanged={reload} />
                {labSessions.length === 0 && (
                  <div className="text-label text-muted">No sessions in this lab.</div>
                )}
                {labSessions.map((s) => (
                  <div
                    key={s.id}
                    className="flex items-center justify-between text-label px-2 py-1.5 rounded-control-compact bg-tile border border-border"
                  >
                    <span className="text-label-secondary">{s.title || s.id}</span>
                    <span className="text-muted font-mono">
                      {`${typeof s.current_spend_usd === 'number' && Number.isFinite(s.current_spend_usd) ? fmtMoney(s.current_spend_usd) : '—'} / ${typeof s.spend_limit_usd === 'number' && Number.isFinite(s.spend_limit_usd) ? fmtMoney(s.spend_limit_usd) : '—'} · ${s.status}`}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
