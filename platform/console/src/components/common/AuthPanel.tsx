'use client';

import React, { useEffect, useRef, useState } from 'react';
import {
  AUTH_CHANGED_EVENT,
  authChallenge,
  authLogin,
  authLogout,
  authRevoke,
  authSessions,
  authWhoami,
  UNAUTH_EVENT,
  type AuthServerSession,
} from '@/lib/api';
import type { Lab } from '@/types';
import { signLoginChallengeWithCustody } from '@/lib/mandates';
import { getOrCreateSigner, peekSignerPubkeyHex } from '@/lib/custody';
import ConfirmDialog from '@/components/common/ConfirmDialog';
import { Button } from '@/components/ui/Button';

// Relative session-expiry readout: a raw ISO timestamp tells the operator
// nothing at a glance. Thresholds: seconds (<60s), minutes (<60m), hours
// (<48h), days beyond — prefixed "expires in" while live, "expired … ago"
// once past. Unparseable input falls back to the raw value.
export function formatExpiry(expiresAt: string, nowMs: number = Date.now()): string {
  const t = new Date(expiresAt).getTime();
  if (!Number.isFinite(t)) return `until ${expiresAt}`;
  const diff = t - nowMs;
  const abs = Math.abs(diff);
  const secs = Math.round(abs / 1000);
  let mag: string;
  if (secs < 60) {
    mag = `${secs}s`;
  } else {
    const mins = Math.round(secs / 60);
    if (mins < 60) {
      mag = `${mins}m`;
    } else {
      const hours = Math.round(mins / 60);
      mag = hours < 48 ? `${hours}h` : `${Math.round(hours / 24)}d`;
    }
  }
  return diff >= 0 ? `expires in ${mag}` : `expired ${mag} ago`;
}

// Session auth (A3/A4): challenge-response login bound to a lab admin key.
// The browser key (same in-memory keypair the mandate flows use) signs the
// server's nonce; the daemon verifies it against the lab's REGISTERED
// admin key and sets an httpOnly cookie. No passwords, no IdP — the lab
// admin key IS the identity (Q-13). Bootstrap a keyless lab below first
// (LabOpsPanel), then log in with it here.
export function AuthPanel({ labs }: { labs: Lab[] }) {
  const [selectedTenantId, setSelectedTenantId] = useState<string>('');
  // Multi-lab stores refuse anonymous tenant listing (server-side, to avoid
  // leaking the estate). A fresh browser therefore has no <select> options
  // but still knows the lab id it is authorised for: let the operator type
  // it. Without this fallback the login button is permanently disabled.
  const [manualTenantId, setManualTenantId] = useState<string>('');
  const [whoami, setWhoami] = useState<{ authenticated: boolean; tenant_id?: string; pubkey_fp?: string } | null>(null);
  const [sessions, setSessions] = useState<AuthServerSession[] | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [browserKey, setBrowserKey] = useState<string | null>(null);
  const [copiedKey, setCopiedKey] = useState(false);
  const labSelectRef = useRef<HTMLSelectElement | null>(null);
  const selfActionRef = useRef(false);
  const [focusLabSelect, setFocusLabSelect] = useState(false);
  // Sticky expiry hint: UNAUTH_EVENT is emitted only when an authenticated
  // session is lost. An anonymous 401 arrives as AUTH_REQUIRED_EVENT and
  // must not make this panel say "expired".
  const [sawUnauthorized, setSawUnauthorized] = useState(false);
  // Wave-3: revoke stages a typed ConfirmDialog (session short-id) instead
  // of a native confirm(). The network + refresh flow is unchanged.
  const [revokeDraft, setRevokeDraft] = useState<string | null>(null);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof UNAUTH_EVENT !== 'string') return;
    const onUnauth = () => setSawUnauthorized(true);
    window.addEventListener(UNAUTH_EVENT, onUnauth);
    return () => window.removeEventListener(UNAUTH_EVENT, onUnauth);
  }, []);

  // After a Switch-lab logout the selector (which only renders logged out)
  // appears — move focus to it so the next lab is one keypress away.
  useEffect(() => {
    if (focusLabSelect && !whoami?.authenticated && labSelectRef.current) {
      labSelectRef.current.focus();
      setFocusLabSelect(false);
    }
  }, [focusLabSelect, whoami]);

  const tenantId =
    selectedTenantId || (labs.find((l) => l.id === 'default') || labs[0])?.id || manualTenantId.trim();

  const refresh = async () => {
    const me = await authWhoami();
    setBrowserKey(await peekSignerPubkeyHex());
    setWhoami(me);
    if (me?.authenticated) {
      const list = await authSessions();
      setSessions(Array.isArray(list) ? list : null);
    } else {
      setSessions(null);
    }
  };

  useEffect(() => {
    let active = true;
    const sync = () => {
      authWhoami()
        .then(async (me) => {
          if (!active) return;
          setBrowserKey(await peekSignerPubkeyHex());
          setWhoami(me);
          if (me?.authenticated) {
            setSawUnauthorized(false);
            const list = await authSessions();
            if (!active) return;
            setSessions(Array.isArray(list) ? list : null);
          } else {
            setSessions(null);
          }
        })
        .catch(() => {
          if (!active) return;
          setSessions(null);
        });
    };
    sync();
    const onAuthChanged = () => {
      if (selfActionRef.current) return;
      sync();
    };
    if (typeof window !== 'undefined' && typeof AUTH_CHANGED_EVENT === 'string') {
      window.addEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
    }
    return () => {
      active = false;
      if (typeof window !== 'undefined' && typeof AUTH_CHANGED_EVENT === 'string') {
        window.removeEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
      }
    };
  }, []);

  const run = async (kind: string, fn: () => Promise<unknown>) => {
    selfActionRef.current = true;
    setBusy(kind);
    setNotice(null);
    try {
      await fn();
    } catch (e) {
      setNotice(`failed: ${e instanceof Error ? e.message : String(e)}`);
    } finally {
      selfActionRef.current = false;
      setBusy(null);
    }
  };

  const login = () =>
    run('login', async () => {
      if (!tenantId) {
        setNotice('pick a lab first.');
        return;
      }
      // getOrCreateSigner mints (or reloads the durable non-extractable
      // key) only on this explicit operator action — never a render effect.
      const ch = await authChallenge();
      if (ch === null) {
        setNotice('backend unreachable — nothing sent.');
        return;
      }
      if ('error' in ch) {
        setNotice(`challenge refused: ${ch.error}`);
        return;
      }
      const signed = await signLoginChallengeWithCustody(ch.nonce);
      setBrowserKey(signed.pubkey_hex);
      const res = await authLogin(tenantId, signed.pubkey_hex, ch.nonce, signed.signature_hex, signed);
      if (res === null) {
        setNotice('backend unreachable — nothing changed.');
      } else if ('error' in res) {
        setNotice(`login refused: ${res.error}`);
      }
      await refresh();
    });

  const logout = () =>
    run('logout', async () => {
      await authLogout();
      await refresh();
    });

  // Switch lab: log out (no silent tenant stickiness — the explicit
  // selection is cleared so the fallback default applies), then focus the
  // lab selector that appears once logged out. Without this the selector
  // is undiscoverable: it only renders in the logged-out branch.
  const switchLab = () =>
    run('logout', async () => {
      await authLogout();
      setSelectedTenantId('');
      await refresh();
      setFocusLabSelect(true);
    });

  const revoke = (id: string) =>
    run(`revoke:${id}`, async () => {
      const res = await authRevoke(id);
      if (res === null) {
        setNotice('backend unreachable — nothing changed.');
      } else if ('error' in res) {
        setNotice(`revoke refused: ${res.error}`);
      }
      await refresh();
    });

  // Expired (not merely anonymous): a recent 401 or an observed
  // unauthorized event since mount means the cookie died — the login
  // button becomes the "expired" CTA instead of the first-run label.
  // Anonymous is not expired. Only a UNAUTH_EVENT after a real authenticated
  // session flips this to the expired CTA; a recent 401 while anonymous is a
  // sign-in prompt, not evidence that a session died.
  const sessionExpired = !whoami?.authenticated && sawUnauthorized;

  return (
    <div className="rounded-card border border-border bg-surface p-4 space-y-3" aria-label="Operator session">
      <div className="flex items-center justify-between">
        <span className="text-label font-semibold text-text">Lab session</span>
        {whoami?.authenticated ? (
          <span
            className="text-[12px] font-mono px-2 py-0.5 rounded-capsule bg-success-wash text-success-ink border border-success-edge"
            title={browserKey ? `Pubkey: ${browserKey} · Fingerprint: ${whoami.pubkey_fp ?? ''}` : undefined}
          >
            {whoami.tenant_id} · {(browserKey ?? whoami.pubkey_fp ?? '').slice(0, 12)}…
          </span>
        ) : (
          <span className="text-[12px] font-mono px-2 py-0.5 rounded-capsule bg-fill text-muted border border-border">
            not signed in
          </span>
        )}
      </div>

      {!whoami?.authenticated && (
        <div className="space-y-1.5">
          <div className="flex flex-wrap items-center gap-1.5">
            {labs.length > 0 ? (
              <select
                ref={labSelectRef}
                value={tenantId}
                onChange={(e) => setSelectedTenantId(e.target.value)}
                aria-label="Login lab"
                className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text"
              >
                {labs.map((l) => (
                  <option key={l.id} value={l.id}>
                    {l.display_name || l.id}
                  </option>
                ))}
              </select>
            ) : (
              <input
                value={manualTenantId}
                onChange={(e) => { setManualTenantId(e.target.value); setSelectedTenantId(''); }}
                aria-label="Lab ID"
                placeholder="Enter your lab ID"
                autoComplete="off"
                spellCheck={false}
                className="bg-field border border-border rounded-control-compact px-2 py-1 text-[12px] text-text placeholder:text-faint font-mono"
              />
            )}
            <button
            type="button"
            disabled={busy !== null || !tenantId}
            onClick={() => void login()}
            className="px-2 py-1 rounded-control-compact bg-info-wash border border-info-edge text-info-ink hover:opacity-90 text-[12px] disabled:opacity-40"
            >
              {busy === 'login'
                ? 'Challenging…'
                : sessionExpired
                  ? 'Session expired — sign in again'
                  : 'Sign in with browser key'}
            </button>
          </div>
          {labs.length === 0 && (
            <p className="text-[12px] text-faint">
              This is a multi-lab deployment. Enter the lab ID you administer; only its registered browser key can sign in.
            </p>
          )}
          {browserKey ? (
            <div className="flex flex-wrap items-center gap-2 text-caption font-mono text-muted">
              <span>Browser Ed25519 public key:</span>
              <code data-testid="browser-pubkey-hex" className="select-all rounded-chip bg-field border border-border px-1.5 py-0.5 text-text break-all">
                {browserKey}
              </code>
              <Button
                type="button"
                size="compact"
                variant="ghost"
                onClick={() => {
                  void navigator.clipboard?.writeText(browserKey);
                  setCopiedKey(true);
                  setTimeout(() => setCopiedKey(false), 1800);
                }}
              >
                {copiedKey ? 'Copied' : 'Copy key'}
              </Button>
            </div>
          ) : (
            <div className="flex flex-wrap items-center gap-2 text-[12px] text-faint">
              <span>A browser key will be created for this browser when you sign in.</span>
              <Button
                type="button"
                size="compact"
                variant="ghost"
                disabled={busy !== null}
                onClick={() => void (async () => {
                  setBusy('keygen');
                  try {
                    const signer = await getOrCreateSigner();
                    setBrowserKey(signer.publicKeyHex);
                  } finally {
                    setBusy(null);
                  }
                })()}
              >
                Generate browser key
              </Button>
            </div>
          )}
        </div>
      )}

      {whoami?.authenticated && (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              disabled={busy !== null}
              onClick={() => void logout()}
              className="px-2 py-1 rounded-control-compact bg-fill hover:bg-fill-hover border border-border text-[12px] text-label-secondary disabled:opacity-40"
            >
              Log out (revokes this session)
            </button>
            <button
              type="button"
              disabled={busy !== null}
              onClick={() => void switchLab()}
              title="Log out and pick a different lab — no silent tenant stickiness"
              className="px-2 py-1 rounded-control-compact bg-fill hover:bg-fill-hover border border-border text-[12px] text-label-secondary disabled:opacity-40"
            >
              Switch lab
            </button>
          </div>
          <div>
            <div className="text-[12px] text-muted mb-1">Live sessions in this lab (revoke to kill):</div>
            {sessions !== null && sessions.length === 0 && (
              <p className="text-[12px] text-faint">No live sessions listed — try Refresh.</p>
            )}
            <div className="space-y-1">
              {(sessions ?? []).map((s) => (
                <div
                  key={s.id}
                  className="flex items-center justify-between gap-2 px-2 py-1 rounded-control-compact bg-card border border-border text-[12px] font-mono"
                >
                  <span className="text-label-secondary truncate" title={`${s.id} · key ${s.pubkey_fp} · ${s.expires_at}`}>
                    {s.id.slice(0, 8)}… · key {s.pubkey_fp.slice(0, 12)}… · {formatExpiry(s.expires_at)}
                  </span>
                  <button
                    type="button"
                    disabled={busy !== null}
                    onClick={() => setRevokeDraft(s.id)}
                    aria-label={`Revoke session ${s.id}`}
                    className="px-2 py-0.5 rounded-control-compact bg-danger-wash border border-danger-edge text-danger-ink hover:opacity-90 disabled:opacity-40 shrink-0"
                  >
                    Revoke
                  </button>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {notice && (
        <p className="text-[12px] text-warning-ink" role="alert">
          {notice}
        </p>
      )}
      {revokeDraft != null && (
        <ConfirmDialog
          open
          title={`Revoke session ${revokeDraft.slice(0, 8)}…?`}
          body={
            <span>
              Session <code className="rounded-chip bg-fill px-1 font-mono">{revokeDraft.slice(0, 8)}…</code> stops
              working immediately. Other sessions are unaffected.
            </span>
          }
          requireText={revokeDraft.slice(0, 8)}
          confirmLabel="Revoke session"
          danger
          busy={busy !== null}
          onConfirm={() => {
            const id = revokeDraft;
            setRevokeDraft(null);
            void revoke(id);
          }}
          onCancel={() => {
            if (busy !== null) return;
            setRevokeDraft(null);
          }}
        />
      )}
    </div>
  );
}
