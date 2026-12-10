'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { fetchVaultLeases, hasOperatorBearer, issueVaultLease, revokeVaultLease, type VaultLease } from '@/lib/api';
import { useAuthPhase, useMultiLabAuthRequired } from '@/domain/auth-state';

// Short-lived provider-secret lease UI. No secret value is ever returned by
// the server; the lease is an ID + HMAC receipt persisted in the ledger.
export function VaultLeasePanel({ sessionId }: { sessionId?: string }) {
  const [scope, setScope] = useState('provider:session_token');
  const [ttl, setTtl] = useState('60');
  const [lease, setLease] = useState<VaultLease | null>(null);
  const [leases, setLeases] = useState<VaultLease[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const authPhase = useAuthPhase();
  const multiLabRequired = useMultiLabAuthRequired();
  const authBlocked = multiLabRequired && authPhase !== 'authenticated' && !hasOperatorBearer();

  const loadLeases = useCallback(async () => {
    if (authBlocked) {
      setLeases([]);
      return;
    }
    const list = await fetchVaultLeases(sessionId);
    setLeases(list);
  }, [authBlocked, sessionId]);

  useEffect(() => {
    const timer = setTimeout(() => { void loadLeases(); }, 0);
    return () => clearTimeout(timer);
  }, [loadLeases]);

  const issue = async () => {
    setBusy(true);
    setNotice(null);
    try {
      const n = Number(ttl);
      if (!Number.isInteger(n) || n < 1) { setNotice('ttl must be a positive integer.'); return; }
      const out = await issueVaultLease(scope.trim(), n, sessionId);
      if (!out.ok) { setNotice(`lease refused: ${out.error}`); return; }
      setLease(out.lease);
      setNotice('Lease receipt issued (HMAC rail — secret values are never exposed).');
      await loadLeases();
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (targetId?: string) => {
    const id = targetId ?? lease?.lease_id;
    if (!id) return;
    setBusy(true);
    setNotice(null);
    try {
      const out = await revokeVaultLease(id);
      if (!out.ok) { setNotice(`revoke refused: ${out.error}`); return; }
      if (lease?.lease_id === id) setLease(null);
      setNotice(`Lease ${id.slice(0, 12)} revoked.`);
      await loadLeases();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border-strong bg-surface p-4 space-y-2" aria-label="Vault leases">
      <div className="flex items-center justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Vault secret leases</div>
          <p className="text-[12px] text-muted">Short-lived HMAC lease receipts for the governed secret rail. No secret value is stored or shown here.</p>
        </div>
        <button type="button" onClick={() => void loadLeases()} className="px-2 py-1 rounded-control-compact bg-tile border border-border text-[12px] text-label-secondary hover:bg-fill-hover">Refresh</button>
      </div>
      <div className="flex flex-wrap gap-1.5">
        <input aria-label="Lease scope" value={scope} onChange={(e) => setScope(e.target.value)} className="flex-1 min-w-40 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] font-mono text-text" />
        <input aria-label="Lease TTL seconds" value={ttl} onChange={(e) => setTtl(e.target.value)} inputMode="numeric" className="w-20 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] font-mono text-text" />
        <button type="button" onClick={() => void issue()} disabled={busy} className="px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink text-[12px] disabled:opacity-40">Issue lease</button>
      </div>
      {lease && (
        <div className="rounded-row bg-card border border-border p-2 text-[12px] font-mono text-text space-y-0.5">
          <div>id {lease.lease_id}</div>
          <div>scope {lease.scope} · ttl {lease.ttl_seconds}s · expires {lease.expires_at}</div>
          <div className="text-muted break-all">sig {lease.lease_signature.slice(0, 24)}…</div>
          <button type="button" onClick={() => void revoke(lease.lease_id)} disabled={busy} className="mt-1 px-2 py-1 rounded-chip bg-danger-wash border border-danger-edge text-danger-ink disabled:opacity-40">Revoke lease</button>
        </div>
      )}
      {leases.length > 0 && (
        <ul className="space-y-1 pt-1" aria-label="Recorded vault leases">
          {leases.slice(0, 10).map((item) => {
            const isValid = (item as VaultLease & { valid?: boolean }).valid ?? true;
            return (
              <li key={item.lease_id} className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-card px-2.5 py-1.5 text-[12px] font-mono">
                <span className="truncate text-label-secondary">
                  {item.scope} · {item.lease_id.slice(0, 10)} · {isValid ? 'active' : 'expired/revoked'}
                </span>
                {isValid && (
                  <button type="button" onClick={() => void revoke(item.lease_id)} disabled={busy} className="px-2 py-0.5 rounded-chip bg-danger-wash border border-danger-edge text-danger-ink text-[11px] disabled:opacity-40">
                    Revoke
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {notice && <p role="status" className="text-[12px] text-text">{notice}</p>}
    </div>
  );
}
