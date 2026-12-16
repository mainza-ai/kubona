'use client';

import React, { useState } from 'react';
import { authChallenge, authLogin, createLab, registerTenantAdminKey } from '@/lib/api';
import { getOrCreateSigner } from '@/lib/custody';
import { signLoginChallengeWithCustody } from '@/lib/mandates';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';

// Multi-lab bootstrap: create the lab row, then register the browser key
// as its first admin in the same operator gesture. Both writes require the
// operator token; the token is held in component state only.
export function CreateLabPanel({ onCreated }: { onCreated: () => void }) {
  const [id, setId] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [token, setToken] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [created, setCreated] = useState<string | null>(null);
  const settlement = useWriteSettlement();

  const create = async () => {
    const labId = id.trim();
    if (!labId) { setNotice('lab id is required.'); return; }
    if (!token.trim()) { setNotice('operator token is required to register the first admin.'); return; }
    setBusy(true);
    setNotice(null);
    setCreated(null);
    const requestId = settlement.begin('create lab + first admin');
    try {
      const out = await createLab(labId, displayName.trim() || labId, token);
      if (!out.ok) {
        settlement[out.unknown ? 'unknown' : 'refused'](requestId, out.error);
        setNotice(`create refused: ${out.error}`);
        return;
      }
      const signer = await getOrCreateSigner();
      const admin = await registerTenantAdminKey(labId, signer.publicKeyHex, undefined, token);
      if (admin === null) { settlement.unknown(requestId, 'lab created, admin registration transport failed'); setNotice('lab created, but admin registration transport failed. Retry with the token.'); return; }
      if ('error' in admin) { settlement.refused(requestId, admin.error); setNotice(`lab created, but admin registration refused: ${admin.error}`); return; }
      // PC-9 (P3-1 + P2-8): automatically sign this browser into the newly
      // created lab via challenge-response using the just-registered Ed25519
      // admin key so the operator doesn't need a second click and reload never
      // races an unauthenticated GET /api/tenants.
      let autoSignedIn = false;
      try {
        const ch = await authChallenge();
        if (ch && !('error' in ch) && ch.nonce) {
          const signed = await signLoginChallengeWithCustody(ch.nonce);
          const loggedIn = await authLogin(labId, signed.pubkey_hex, ch.nonce, signed.signature_hex, signed);
          if (loggedIn && !('error' in loggedIn)) {
            autoSignedIn = true;
          }
        }
      } catch {
        autoSignedIn = false;
      }
      settlement.applied(
        requestId,
        autoSignedIn ? `lab ${labId} created & signed in` : `lab ${labId} created with first admin`,
      );
      setCreated(labId);
      setId('');
      setDisplayName('');
      setToken('');
      if (autoSignedIn) {
        onCreated();
      }
    } catch (err) {
      settlement.unknown(requestId, err instanceof Error ? err.message : String(err));
      setNotice(`create failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border bg-surface p-4 space-y-2" aria-label="Create laboratory">
      <div className="text-label font-semibold text-text">Create laboratory</div>
      <p className="text-[12px] text-faint">Creates the lab and registers this browser key as its first admin. The operator token is used once and not stored.</p>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <input value={id} onChange={(e) => setId(e.target.value)} aria-label="New lab ID" placeholder="lab id (e.g. materials-lab)" className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint font-mono" />
        <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} aria-label="New lab display name" placeholder="display name" className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint" />
      </div>
      <input value={token} onChange={(e) => setToken(e.target.value)} type="password" aria-label="New lab operator token" placeholder="operator token (KUBONA_API_TOKEN)" className="w-full bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint font-mono" />
      <button type="button" onClick={() => void create()} disabled={busy || !id.trim() || !token.trim()} className="px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink text-[12px] disabled:opacity-40">
        {busy ? 'Creating…' : 'Create lab + register admin'}
      </button>
      {created && <p role="status" className="text-[12px] text-success-ink">Lab {created} created and active for this browser key.</p>}
      {notice && <p role="alert" className="text-[12px] text-warning-ink">{notice}</p>}
      {writeSettlementLabel(settlement.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(settlement.write)}</p>
      )}
    </div>
  );
}
