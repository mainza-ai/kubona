'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { fetchTenantGrants, issueTenantGrant, revokeTenantGrant, type TenantGrantRow } from '@/lib/api';
import { signGrant, signGrantRevoke } from '@/lib/grants';
import type { Lab } from '@/types';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';
import { Button } from '@/components/ui/Button';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { Field, Select } from '@/components/ui/Forms';

// Cross-lab read grants. The browser key must be the SOURCE lab's current
// admin; the server verifies the canonical signature, so a session alone
// cannot mint one. Persisted grants are listed from GET /api/tenant-grants.
export function TenantGrantPanel({ labs }: { labs: Lab[] }) {
  const [sourceState, setSource] = useState(labs[0]?.id ?? '');
  const source = sourceState || labs[0]?.id || '';
  const [target, setTarget] = useState('');
  const [scope, setScope] = useState('read');
  const [hours, setHours] = useState('24');
  const [grantId, setGrantId] = useState('');
  const [reason, setReason] = useState('operator revoke');
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirmRevoke, setConfirmRevoke] = useState<{ source: string; id: string } | null>(null);
  const [grants, setGrants] = useState<TenantGrantRow[]>([]);
  const settlement = useWriteSettlement();

  const loadGrants = useCallback(async () => {
    try {
      const list = await fetchTenantGrants();
      setGrants(list);
    } catch (err) {
      setNotice(`grant list unavailable: ${err instanceof Error ? err.message : String(err)}`);
    }
  }, []);

  useEffect(() => {
    const timer = setTimeout(() => { void loadGrants(); }, 0);
    return () => clearTimeout(timer);
  }, [loadGrants]);

  const issue = async () => {
    setBusy(true);
    setNotice(null);
    let requestId: string | null = null;
    try {
      const h = Number(hours);
      if (!source.trim() || !target.trim() || !scope.trim() || !Number.isFinite(h) || h <= 0) {
        setNotice('source, target, scope, and a positive expiry are required.'); return;
      }
      const expiry = new Date(Date.now() + h * 3600_000).toISOString().replace(/\.\d{3}Z$/, 'Z');
      requestId = settlement.begin('issue grant');
      const sig = await signGrant(source.trim(), target.trim(), [scope.trim()], expiry);
      const out = await issueTenantGrant({
        source_tenant: source.trim(), target_tenant: target.trim(),
        scopes: [scope.trim()], expiry, ...sig,
      });
      if (!out.ok) { settlement[out.unknown ? 'unknown' : 'refused'](requestId!, out.error || 'not confirmed'); setNotice(`grant refused: ${out.error}`); return; }
      const id = String(out.grant.grant_id ?? '');
      settlement.applied(requestId, `grant ${id.slice(0, 12)} issued`);
      setGrantId(id);
      setNotice(`Grant issued: ${id}`);
      await loadGrants();
    } catch (err) {
      if (requestId) settlement.unknown(requestId, err instanceof Error ? err.message : String(err));
      setNotice(`grant failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (overrideSource?: string, overrideGrantId?: string) => {
    setBusy(true);
    setNotice(null);
    let requestId: string | null = null;
    try {
      const src = (overrideSource ?? source).trim();
      const gid = (overrideGrantId ?? grantId).trim();
      if (!src || !gid || !reason.trim()) {
        setNotice('source, grant id, and reason are required.'); return;
      }
      requestId = settlement.begin('revoke grant');
      const sig = await signGrantRevoke(gid, reason.trim());
      const out = await revokeTenantGrant({
        source_tenant: src, grant_id: gid, reason: reason.trim(), ...sig,
      });
      if (!out.ok) { settlement[out.unknown ? 'unknown' : 'refused'](requestId!, out.error || 'not confirmed'); setNotice(`revoke refused: ${out.error}`); return; }
      settlement.applied(requestId, `grant ${gid.slice(0, 12)} revoked`);
      setNotice(`Grant ${gid} revoked.`);
      await loadGrants();
    } catch (err) {
      if (requestId) settlement.unknown(requestId, err instanceof Error ? err.message : String(err));
      setNotice(`revoke failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border-strong bg-surface p-4 space-y-2" aria-label="Tenant grants">
      <div className="flex items-center justify-between gap-2">
        <div>
          <div className="text-label font-semibold text-text">Cross-lab grants</div>
          <p className="text-[12px] text-muted">Signed by the source lab admin; grants are read-scope and expire. No wildcard scopes.</p>
        </div>
        <Button size="compact" onClick={() => void loadGrants()}>Refresh</Button>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-1.5">
        <Select
          label="Grant source lab"
          hideLabel
          value={source}
          onChange={(e) => setSource(e.target.value)}
          options={labs.length === 0 ? [{ value: '', label: 'no labs' }] : labs.map((l) => ({ value: l.id, label: l.display_name || l.id }))}
        />
        <Field label="Grant target lab" hideLabel value={target} onChange={(e) => setTarget(e.target.value)} placeholder="target lab id" />
        <Field label="Grant expiry hours" hideLabel value={hours} onChange={(e) => setHours(e.target.value)} inputMode="numeric" />
      </div>
      <div className="flex gap-1.5 items-center">
        <Field label="Grant scope" hideLabel value={scope} onChange={(e) => setScope(e.target.value)} className="flex-1" />
        <Button size="compact" variant="primary" onClick={() => void issue()} disabled={busy}>Issue grant</Button>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-[1fr_1fr_auto] gap-1.5 items-center">
        <Field label="Grant ID" hideLabel value={grantId} onChange={(e) => setGrantId(e.target.value)} placeholder="grant id" />
        <Field label="Grant revoke reason" hideLabel value={reason} onChange={(e) => setReason(e.target.value)} placeholder="revoke reason" />
        <Button size="compact" danger onClick={() => {
          const gid = grantId.trim();
          if (!gid) { setNotice('grant id is required.'); return; }
          setConfirmRevoke({ source: source.trim(), id: gid });
        }} disabled={busy}>Revoke grant</Button>
      </div>
      {grants.length > 0 && (
        <ul className="space-y-1 pt-1" aria-label="Recorded cross-lab grants">
          {grants.map((g) => (
            <li key={g.grant_id} className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-card px-2.5 py-1.5 text-[12px] font-mono">
              <span className="truncate text-label-secondary">
                {g.source_tenant} → {g.target_tenant} · {(g.scopes ?? []).join(',')} · {g.revoked ? 'revoked' : `exp ${String(g.expiry).slice(0, 16)}`} · {g.grant_id.slice(0, 10)}
              </span>
              {!g.revoked && (
                <Button
                  size="compact"
                  danger
                  disabled={busy}
                  onClick={() => setConfirmRevoke({ source: g.source_tenant, id: g.grant_id })}
                >
                  Revoke
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <ConfirmDialog
        open={confirmRevoke !== null}
        title="Revoke this cross-lab grant?"
        body={`Revocation is safety-reducing: ${confirmRevoke?.source ?? 'the source lab'} immediately stops authorizing ${confirmRevoke?.id ?? 'this grant'} for the target lab.`}
        confirmLabel="Confirm revoke"
        danger
        busy={busy}
        error={notice}
        onCancel={() => setConfirmRevoke(null)}
        onConfirm={async () => {
          const target = confirmRevoke;
          setConfirmRevoke(null);
          if (target) await revoke(target.source, target.id);
        }}
      />
      {notice && <p role="status" className="text-[12px] text-text break-all">{notice}</p>}
      {writeSettlementLabel(settlement.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(settlement.write)}</p>
      )}
    </div>
  );
}
