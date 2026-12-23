'use client';

import React, { useState } from 'react';
import { ChevronDown, Pencil, Sparkles } from 'lucide-react';
import { updateSession } from '@/domain/session';
import { publishInvalidation } from '@/lib/invalidation';
import { Button } from '@/components/ui/Button';
import { Field } from '@/components/ui/Forms';
import type { CampaignState, Session } from '@/types';

export const CampaignHeader = React.memo(function CampaignHeader({
  campaign,
  session,
  statusText,
  mode,
  labId,
  onOpenCampaigns,
  onOpenInspector,
  inspectorOpen,
}: {
  campaign: CampaignState | null;
  session: Session | null;
  statusText?: string | null;
  mode?: 'local_private' | 'multi_lab';
  labId?: string;
  onOpenCampaigns: () => void;
  onOpenInspector?: () => void;
  inspectorOpen?: boolean;
}) {
  const [editing, setEditing] = useState(false);
  const [titleDraft, setTitleDraft] = useState('');
  const [capDraft, setCapDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  const title = session?.title || 'No campaign selected';
  const rawTarget = campaign?.target_system || campaign?.quantum_factors?.target_molecule || 'no target';
  const target = rawTarget.trim().toLowerCase() === title.trim().toLowerCase()
    ? (campaign?.quantum_factors?.target_molecule || 'Multi-Domain')
    : rawTarget;
  const spend = typeof session?.current_spend_usd === 'number' ? session.current_spend_usd : 0;
  const cap = typeof session?.spend_limit_usd === 'number' ? session.spend_limit_usd : null;

  const openEdit = () => {
    if (!session) return;
    setTitleDraft(session.title || '');
    setCapDraft(String(session.spend_limit_usd ?? 100));
    setErr(null);
    setEditing((v) => !v);
  };

  React.useEffect(() => {
    if (!editing) return;
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        ev.preventDefault();
        setEditing(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [editing]);

  const saveEdit = async () => {
    if (!session) return;
    const trimmed = titleDraft.trim();
    if (trimmed.length < 3) {
      setErr('Title must be at least 3 characters.');
      return;
    }
    const nextCap = Number(capDraft);
    if (!Number.isFinite(nextCap) || nextCap < 0) {
      setErr('Spend cap must be >= 0.');
      return;
    }
    setBusy(true);
    setErr(null);
    const res = await updateSession(session.id, { title: trimmed, spend_limit_usd: nextCap });
    setBusy(false);
    if (!res.ok) {
      setErr(res.error);
      return;
    }
    setEditing(false);
    publishInvalidation(new Set(['campaign', 'cost']));
  };

  const toggleArchive = async () => {
    if (!session) return;
    setBusy(true);
    setErr(null);
    const nextStatus = session.status === 'archived' ? 'active' : 'archived';
    const res = await updateSession(session.id, { status: nextStatus });
    setBusy(false);
    if (!res.ok) {
      setErr(res.error);
      return;
    }
    setEditing(false);
    publishInvalidation(new Set(['campaign']));
  };

  return (
    <header className="k-campaign-header relative" data-testid="campaign-header">
      <button type="button" className="k-campaign-name" data-popover-trigger="campaigns" onClick={onOpenCampaigns}>
        <span className="k-campaign-title">{title}</span>
        <ChevronDown aria-hidden="true" size={14} />
      </button>
      {session && (
        <button
          type="button"
          onClick={openEdit}
          aria-label="Edit campaign title, cap, or archive"
          title="Rename campaign, update spend cap, or archive"
          className="inline-flex items-center justify-center rounded-control-compact p-1 text-muted hover:text-text hover:bg-fill-hover"
        >
          <Pencil aria-hidden="true" size={13} />
        </button>
      )}
      <span className="k-campaign-meta">{target}</span>
      {mode && (
        <span
          className={`k-campaign-meta ${mode === 'local_private' ? 'text-success-ink' : 'text-warning-ink'}`}
          title={mode === 'local_private' ? 'Single-lab local deployment.' : 'Multi-lab deployment: sign in to use lab-scoped chat.'}
        >
          {mode === 'local_private' ? 'Local private' : 'Multi-lab'}
        </span>
      )}
      {mode === 'multi_lab' && (
        <span className="k-campaign-meta font-code" data-testid="active-lab-indicator" title="Active lab tenant for the selected campaign; reads and writes stay tenant-scoped.">
          lab {labId || 'unassigned'}
        </span>
      )}
      <span className="k-campaign-meta">{statusText || 'idle'}</span>
      <span className="k-campaign-spend">
        ${spend.toFixed(2)}{cap != null ? ` / $${cap.toFixed(2)}` : ''}
      </span>
      <button type="button" className="k-campaign-account" data-popover-trigger="campaigns" onClick={onOpenCampaigns}>Campaigns</button>
      {onOpenInspector && !inspectorOpen && (
        <Button
          size="compact"
          variant="secondary"
          onClick={onOpenInspector}
          title="Open Inspector (⌘J)"
          className="inline-flex items-center gap-1.5 rounded-capsule border-accent-edge bg-surface px-2.5 py-1 text-caption font-semibold text-label-secondary hover:bg-fill-hover hover:text-text shrink-0"
        >
          <Sparkles className="w-3.5 h-3.5 text-accent-ink" aria-hidden="true" />
          <span>Inspector</span>
        </Button>
      )}
      {editing && session && (
        <div
          role="dialog"
          aria-label="Edit campaign settings"
          className="absolute left-3 top-full mt-1.5 z-40 w-80 rounded-card border border-border-strong bg-surface p-3 shadow-xl space-y-2"
        >
          <div className="text-label font-semibold text-text">Edit campaign</div>
          <Field
            label="Campaign title"
            hideLabel
            type="text"
            value={titleDraft}
            onChange={(e) => setTitleDraft(e.target.value)}
          />
          <Field
            label="Campaign spend cap USD"
            type="number"
            min={0}
            step="1"
            value={capDraft}
            onChange={(e) => setCapDraft(e.target.value)}
          />
          {err && <p role="alert" className="text-[12px] text-danger-ink">{err}</p>}
          <div className="flex items-center justify-between gap-2 pt-1">
            <Button
              size="compact"
              variant="secondary"
              disabled={busy}
              onClick={() => void toggleArchive()}
            >
              {session.status === 'archived' ? 'Unarchive' : 'Archive'}
            </Button>
            <div className="flex items-center gap-1.5">
              <Button size="compact" variant="ghost" onClick={() => setEditing(false)}>Cancel</Button>
              <Button size="compact" variant="primary" disabled={busy} onClick={() => void saveEdit()}>
                {busy ? 'Saving…' : 'Save'}
              </Button>
            </div>
          </div>
        </div>
      )}
    </header>
  );
});
