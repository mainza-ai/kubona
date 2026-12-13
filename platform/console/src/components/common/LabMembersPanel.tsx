'use client';

import React, { useCallback, useEffect, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { addLabMember, fetchLabMembers, revokeLabMember, type LabMember, type LabMemberRole } from '@/domain/labs';
import type { Lab } from '@/types';

// F-28 / E-01: lab members and roles. The tenant row keeps one admin key;
// additional Ed25519 keys join with a bounded role. A lab session may manage
// only its own members; the operator bearer may manage any lab. This panel
// explains the difference between a cookie session and the bearer.
export function LabMembersPanel({ labs }: { labs: Lab[] }) {
  const [tenantId, setTenantId] = useState(labs[0]?.id ?? 'default');
  const [pubkey, setPubkey] = useState('');
  const [role, setRole] = useState<LabMemberRole>('researcher');
  const [members, setMembers] = useState<LabMember[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [confirmRevoke, setConfirmRevoke] = useState<LabMember | null>(null);

  const load = useCallback(async () => {
    const out = await fetchLabMembers(tenantId);
    if (!out.ok) {
      setError(out.error ?? 'member list refused');
      return;
    }
    setError(null);
    setMembers(out.members);
  }, [tenantId]);

  useEffect(() => {
    queueMicrotask(() => { void load(); });
  }, [load]);

  const add = async () => {
    setNotice(null);
    setError(null);
    const key = pubkey.trim().toLowerCase();
    if (!/^[0-9a-f]{64}$/.test(key)) {
      setError('public key must be 64 hex characters (an Ed25519 public key)');
      return;
    }
    setBusy(true);
    try {
      const out = await addLabMember(tenantId, key, role);
      if (!out.ok) {
        setError(out.error ?? 'member add refused');
        return;
      }
      setNotice(`Added ${role} ${key.slice(0, 12)}…`);
      setPubkey('');
      await load();
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (member: LabMember) => {
    setBusy(true);
    setError(null);
    try {
      const out = await revokeLabMember(tenantId, member.member_id);
      if (!out.ok) {
        setError(out.error ?? 'revoke refused');
        return;
      }
      setNotice(`Revoked ${member.role} ${member.pubkey_hex.slice(0, 12)}… — their live sessions are invalidated.`);
      await load();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border bg-surface p-4 space-y-2" aria-label="Lab members and roles">
      <div>
        <div className="text-label font-semibold text-text">Members &amp; roles</div>
        <p className="text-[12px] text-muted">
          A lab session cookie can manage only its own lab; the operator bearer can manage any lab. Viewers read but cannot write; researchers can run work but cannot change the spend ceiling.
        </p>
      </div>
      <div className="flex flex-wrap items-end gap-1.5">
        <Field label="Member lab" hideLabel value={tenantId} onChange={(e) => setTenantId(e.target.value)} className="w-36" />
        <Field label="Member public key" hideLabel value={pubkey} onChange={(e) => setPubkey(e.target.value)} placeholder="64-hex Ed25519 public key" className="flex-1 min-w-48 font-mono" />
        <select
          aria-label="Member role"
          value={role}
          onChange={(e) => setRole(e.target.value as LabMemberRole)}
          className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text"
        >
          {(['owner', 'admin', 'reviewer', 'researcher', 'viewer'] as LabMemberRole[]).map((r) => (
            <option key={r} value={r}>{r}</option>
          ))}
        </select>
        <Button size="compact" variant="primary" onClick={() => void add()} disabled={busy}>Add member</Button>
      </div>
      {members.length === 0 ? (
        <p className="text-[12px] text-muted">No member keys registered for this lab.</p>
      ) : (
        <ul className="space-y-1" aria-label="Lab member keys">
          {members.map((m) => (
            <li key={m.member_id} className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-card px-2.5 py-1.5 text-[12px] font-mono">
              <span className="truncate text-label-secondary">
                {m.pubkey_hex.slice(0, 16)}… · {m.role} · {m.status}
              </span>
              {m.status === 'active' && (
                <Button size="compact" danger onClick={() => setConfirmRevoke(m)} disabled={busy}>Revoke</Button>
              )}
            </li>
          ))}
        </ul>
      )}
      <ConfirmDialog
        open={confirmRevoke !== null}
        title="Revoke this lab member?"
        body={`Revoking ${confirmRevoke?.role ?? 'this member'} ${confirmRevoke?.pubkey_hex.slice(0, 12) ?? ''}… invalidates their live sessions and removes write access immediately.`}
        confirmLabel="Revoke member"
        danger
        busy={busy}
        error={error}
        onCancel={() => setConfirmRevoke(null)}
        onConfirm={async () => {
          const member = confirmRevoke;
          setConfirmRevoke(null);
          if (member) await revoke(member);
        }}
      />
      {notice && <p role="status" className="text-[12px] text-text">{notice}</p>}
      {error && <p role="status" className="text-[12px] text-danger-ink">{error}</p>}
    </div>
  );
}
