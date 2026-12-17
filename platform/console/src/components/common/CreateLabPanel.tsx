'use client';

import React, { useState } from 'react';
import { authChallenge, authLogin, createLab } from '@/lib/api';
import { getOrCreateSigner } from '@/lib/custody';
import { signLoginChallengeWithCustody } from '@/lib/mandates';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';

// Multi-lab bootstrap: create the lab row with this browser key bound as its
// first admin in one atomic request. No operator token or break-glass flag is
// needed; rotation of the registered key still requires admin authority.
export function CreateLabPanel({ onCreated }: { onCreated: () => void }) {
  const [id, setId] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [created, setCreated] = useState<string | null>(null);
  const settlement = useWriteSettlement();

  const create = async () => {
    const labId = id.trim();
    if (!labId) { setNotice('lab id is required.'); return; }
    setBusy(true);
    setNotice(null);
    setCreated(null);
    const requestId = settlement.begin('create lab + first admin');
    try {
      const signer = await getOrCreateSigner();
      const out = await createLab(labId, displayName.trim() || labId, signer.publicKeyHex);
      if (!out.ok) {
        settlement[out.unknown ? 'unknown' : 'refused'](requestId, out.error);
        setNotice(`create refused: ${out.error}`);
        return;
      }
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
      <p className="text-[12px] text-faint">Creates the lab and registers this browser key as its first admin in one atomic request. No operator token is required.</p>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
        <input value={id} onChange={(e) => setId(e.target.value)} aria-label="New lab ID" placeholder="lab id (e.g. materials-lab)" className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint font-mono" />
        <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} aria-label="New lab display name" placeholder="display name" className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint" />
      </div>
      <button type="button" onClick={() => void create()} disabled={busy || !id.trim()} className="px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink text-[12px] disabled:opacity-40">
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
