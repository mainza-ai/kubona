'use client';

import React, { useState } from 'react';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { authLogout, registerTenantAdminKey } from '@/lib/api';
import { createRecoverableSigner, createRecoverableSignerV2, getOrCreateSigner, installRecoveryEnvelope, installRecoveryEnvelopeV2, peekSignerPubkeyHex } from '@/lib/custody';
import { signAdminActionWithSigner } from '@/lib/adminAction';
import { recoveryFilename, validateRecoveryEnvelope, validateRecoveryEnvelopeV2, type RecoveryEnvelope, type RecoveryEnvelopeV2 } from '@/lib/recovery';
import type { Lab } from '@/types';
import { useWriteSettlement } from '@/domain/use-write-settlement';
import { writeSettlementLabel } from '@/domain/write-settlement';

// Offline recovery + rotation. The live key is non-extractable; rotation
// creates a new key with a passphrase-encrypted PKCS#8 kit, registers the
// new public key with the OLD key's signature, then commits the new key.
export function KeyRecoveryPanel({ labs }: { labs: Lab[] }) {
  const [tenantState, setTenant] = useState(labs[0]?.id ?? '');
  const tenant = tenantState || labs[0]?.id || '';
  const [passphrase, setPassphrase] = useState('');
  const [confirmPass, setConfirmPass] = useState('');
  const [restorePass, setRestorePass] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [currentKey, setCurrentKey] = useState<string | null>(null);
  const settlement = useWriteSettlement();

  React.useEffect(() => {
    peekSignerPubkeyHex().then(setCurrentKey);
  }, []);

  const rotate = async () => {
    setNotice(null);
    if (!tenant) { setNotice('select the lab to rotate.'); return; }
    if (passphrase.length < 12) { setNotice('passphrase must be at least 12 characters.'); return; }
    if (passphrase !== confirmPass) { setNotice('passphrases do not match.'); return; }
    setBusy(true);
    try {
      const old = await getOrCreateSigner();
      // Prefer hybrid Ed25519+ML-DSA-65 custody (recovery v2); fall back to
      // v1 Ed25519 custody only when WebCrypto ML-DSA is unavailable.
      let next: Awaited<ReturnType<typeof createRecoverableSignerV2>> | Awaited<ReturnType<typeof createRecoverableSigner>>;
      try {
        next = await createRecoverableSignerV2(passphrase, tenant);
      } catch {
        next = await createRecoverableSigner(passphrase, tenant);
      }

      // Download the kit BEFORE the server change: if the network outcome is
      // ambiguous, the new key is still recoverable offline.
      const blob = new Blob([JSON.stringify(next.recovery, null, 2)], { type: 'application/json' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = recoveryFilename(tenant, next.signer.publicKeyHex);
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);

      await next.prepare();
      const action = await signAdminActionWithSigner({
        tenantId: tenant,
        action: 'set_admin_key',
        params: { new_admin_pubkey_hex: next.signer.publicKeyHex },
      }, old);
      const requestId = settlement.begin('rotate lab admin key');
      const out = await registerTenantAdminKey(tenant, next.signer.publicKeyHex, action);
      if (out === null) {
        settlement.unknown(requestId, 'backend unreachable — old key restored');
        await next.rollback();
        setNotice('backend unreachable — old key restored; recovery kit downloaded for the attempted key.');
        return;
      }
      if ('error' in out) {
        settlement.refused(requestId, out.error);
        await next.rollback();
        setNotice(`rotation refused: ${out.error} — old key restored; recovery kit downloaded.`);
        return;
      }
      settlement.applied(requestId, 'lab admin key rotated');
      next.activate();
      setCurrentKey(next.signer.publicKeyHex);
      setNotice('Rotated. Store the downloaded recovery kit offline; the old session was logged out.');
      setPassphrase('');
      setConfirmPass('');
      await authLogout();
    } catch (err) {
      setNotice(`rotation failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  const [pendingRestoreFile, setPendingRestoreFile] = useState<File | null>(null);
  const [confirmRotate, setConfirmRotate] = useState(false);

  const restore = async (file: File | null) => {
    if (!file) return;
    setPendingRestoreFile(null);
    setNotice(null);
    setBusy(true);
    try {
      const parsed = JSON.parse(await file.text()) as unknown;
      const version = (parsed as { version?: unknown } | null)?.version;
      const signer = version === 2
        ? await installRecoveryEnvelopeV2(validateRecoveryEnvelopeV2(parsed) as RecoveryEnvelopeV2, restorePass)
        : await installRecoveryEnvelope(validateRecoveryEnvelope(parsed) as RecoveryEnvelope, restorePass);
      setCurrentKey(signer.publicKeyHex);
      setNotice(`Restored key ${signer.publicKeyHex.slice(0, 12)}… Log in again with this browser key.`);
      setRestorePass('');
      await authLogout();
    } catch (err) {
      setNotice(`restore failed: ${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-card border border-border bg-surface p-4 space-y-2" aria-label="Admin key recovery">
      <div>
        <div className="text-label font-semibold text-text">Admin key recovery &amp; rotation</div>
        <p className="text-[12px] text-faint">The live key is non-extractable. Rotation creates a new key, signs the server change with the old key, and downloads an encrypted offline kit.</p>
        <p className="text-[12px] font-mono text-muted mt-1">Current browser key: {currentKey ? `${currentKey.slice(0, 16)}…` : 'none minted yet'}</p>
      </div>
      <div className="flex flex-wrap items-center gap-1.5">
        {labs.length > 0 ? (
          <select aria-label="Recovery lab" value={tenant} onChange={(e) => setTenant(e.target.value)} className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text font-mono">
            {labs.map((l) => <option key={l.id} value={l.id}>{l.display_name || l.id}</option>)}
          </select>
        ) : (
          <input aria-label="Recovery lab" value={tenant} onChange={(e) => setTenant(e.target.value)} placeholder="lab id (e.g. my-lab)" className="w-40 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text font-mono" />
        )}
        <input aria-label="Recovery passphrase" type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} placeholder="new passphrase (12+ chars)" className="flex-1 min-w-40 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint" />
        <input aria-label="Confirm recovery passphrase" type="password" value={confirmPass} onChange={(e) => setConfirmPass(e.target.value)} placeholder="confirm passphrase" className="w-40 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint" />
        <button type="button" onClick={() => setConfirmRotate(true)} disabled={busy || !tenant} className="px-2 py-1 rounded-control-compact bg-warning-wash border border-warning-edge text-warning-ink text-[12px] disabled:opacity-40">Rotate + download kit</button>
      </div>
      <div className="flex flex-wrap items-center gap-1.5">
        <input aria-label="Recovery restore passphrase" type="password" value={restorePass} onChange={(e) => setRestorePass(e.target.value)} placeholder="passphrase for restore" className="flex-1 min-w-40 bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint" />
        <label className="px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink text-[12px] cursor-pointer">
          Restore from kit
          <input type="file" accept="application/json,.json" aria-label="Recovery kit file" className="hidden" onChange={(e) => { const f = e.target.files?.[0] ?? null; e.target.value = ''; if (f) setPendingRestoreFile(f); }} />
        </label>
      </div>
      <ConfirmDialog
        open={pendingRestoreFile !== null}
        title="Overwrite browser admin key?"
        body={`Restoring "${pendingRestoreFile?.name ?? ''}" will replace this browser's IndexedDB Ed25519 custody key and log you out. Make sure you have a backup of any current key first.`}
        confirmLabel="Overwrite & restore"
        danger
        onConfirm={() => void restore(pendingRestoreFile)}
        onCancel={() => setPendingRestoreFile(null)}
      />
      <ConfirmDialog
        open={confirmRotate}
        title="Rotate the lab admin key?"
        body={`Rotation registers a new admin key for ${tenant || 'this lab'} and logs this browser out. The old key stops authorizing immediately; keep the downloaded recovery kit offline.`}
        requireText="rotate"
        confirmLabel="Rotate key"
        danger
        busy={busy}
        error={notice}
        onCancel={() => setConfirmRotate(false)}
        onConfirm={async () => {
          setConfirmRotate(false);
          await rotate();
        }}
      />
      {notice && <p role="status" className="text-[12px] text-label-secondary break-all">{notice}</p>}
      {writeSettlementLabel(settlement.write) && (
        <p role="status" className="text-[12px] font-mono text-muted">{writeSettlementLabel(settlement.write)}</p>
      )}
    </div>
  );
}
