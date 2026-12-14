'use client';

import { Button } from '@/components/ui/Button';
import React, { useEffect, useRef, useState } from 'react';
import { Volume2, VolumeX } from 'lucide-react';
import { AUTH_CHANGED_EVENT, AUTH_REQUIRED_EVENT } from '@/lib/api';
import { useCostProjection } from '@/domain/useCostProjection';
import { useAttention } from '@/lib/attention-context';
import type { Loop } from '@/types';
import { formatDecimal, formatUSD } from '@/lib/format-science';

function statusOf(loop: Loop): string {
  return String(loop.status || '').toLowerCase();
}

// D3-lite: one-glance operational strip (loops by status + LLM spend).
// Honest subset of the vision §7 calm check-in mode: burn-rate needs
// server-side time series and anomaly detection needs an anomaly feed —
// neither exists, so this strip shows measured counts only, never rates
// or alerts. Failed/diverged loops are called out by text, not color alone.

export function CheckInStrip({ loops, compact = false }: { loops: Loop[]; compact?: boolean }) {
  const { data: spend } = useCostProjection();
  const [readOnly, setReadOnly] = useState(false);
  // G-14: below sm the strip hides telemetry; a focus-trapped bottom sheet
  // exposes the same measured values instead of dropping them.
  const [showDetails, setShowDetails] = useState(false);
  const closeRef = useRef<HTMLButtonElement | null>(null);

  // An anonymous 401 is not an expired session. Keep the sign-in affordance
  // local to this strip instead of raising the global destructive banner.
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onRequired = () => setReadOnly(true);
    const onAuthChanged = () => setReadOnly(false);
    window.addEventListener(AUTH_REQUIRED_EVENT, onRequired);
    window.addEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
    return () => {
      window.removeEventListener(AUTH_REQUIRED_EVENT, onRequired);
      window.removeEventListener(AUTH_CHANGED_EVENT, onAuthChanged);
    };
  }, []);

  let running = 0;
  let paused = 0;
  let attention = 0;
  for (const l of loops) {
    const s = statusOf(l);
    if (s === 'running') running += 1;
    else if (s === 'paused') paused += 1;
    else if (s === 'diverged' || s === 'failed' || s === 'killed' || l.diverged) attention += 1;
  }

  // P4: director-routed alert from any surface (observatory surprise,
  // spend gates, deadlocks). Ambient stays text-only; glance and above
  // get a level-colored pill. Mute toggle rides alongside (audio engine).
  // R-10: the presence dial lives here — Hands/Eyes/Ear/Away gates what
  // the Director may surface, per plan §3.
  const { alert, muted, toggleMute, presence, setPresence } = useAttention();
  const showAlert = alert && alert.channel !== 'ambient';
  const PRESENCE: Array<{ id: 'hands' | 'eyes' | 'ear' | 'away'; label: string; hint: string }> = [
    { id: 'hands', label: 'Hands', hint: 'Direct authoring: non-critical summons suppressed' },
    { id: 'eyes', label: 'Eyes', hint: 'Spectator/director: glance and above surface' },
    { id: 'ear', label: 'Ear', hint: 'Ambient: nudge and summon chime, at reduced presence' },
    { id: 'away', label: 'Away', hint: 'Lighthouse: only Level-3 summons pass' },
  ];

  useEffect(() => {
    if (!showDetails) return;
    closeRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setShowDetails(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [showDetails]);

  const detailRows = (
    <>
      <div className="flex items-center justify-between gap-3">
        <span className="text-muted">Loops</span>
        <span>{loops.length} · {running} running · {paused} paused</span>
      </div>
      {readOnly && (
        <div className="flex items-center justify-between gap-3">
          <span className="text-muted">Access</span>
          <span>read-only (sign in through Operations → Laboratories)</span>
        </div>
      )}
      {attention > 0 && (
        <div className="flex items-center justify-between gap-3">
          <span className="text-muted">Attention</span>
          <span className="text-danger">{attention} need{attention === 1 ? 's' : ''} attention</span>
        </div>
      )}
      {spend && (
        <div className="flex items-center justify-between gap-3">
          <span className="text-muted">LLM spend</span>
          <span>
            {formatUSD(spend.spent_usd)}
            {spend.track_only ? ' · no cap' : ` / $${formatDecimal(spend.cap_usd, 0)} cap`}
            {spend.local_bypass ? ' · local $0' : ''}
            {spend.unmetered_count > 0 ? ` · ${spend.unmetered_count} blind` : ''}
          </span>
        </div>
      )}
      <div className="space-y-1">
        <span className="text-muted">Presence</span>
        <div className="flex flex-wrap gap-1">
          {PRESENCE.map((p) => (
            <Button
              key={p.id}
              type="button"
              onClick={() => setPresence(p.id)}
              title={p.hint}
              aria-pressed={presence === p.id}
              className={`k-presence px-2 py-1 rounded-chip text-[12px] font-code ${
                presence === p.id ? 'bg-accent text-on-accent font-medium' : 'text-muted hover:text-text'
              }`}
            >
              {p.label}
            </Button>
          ))}
        </div>
      </div>
    </>
  );

  return (
    <div
      role="status"
      aria-label={`Check-in: ${loops.length} loops, ${running} running${attention > 0 ? `, ${attention} need attention` : ''}${spend ? `, LLM spend ${formatUSD(spend.spent_usd)}` : ''}`}
      className={`flex min-w-0 items-center ${compact ? 'gap-2 py-0' : 'gap-3 border-b border-border bg-chrome px-3 py-1'} text-[12px] font-code text-label-secondary`}
    >
      <span className="whitespace-nowrap shrink-0">
        {loops.length} loop{loops.length === 1 ? '' : 's'} · {running} running<span className="hidden xl:inline"> · {paused} paused</span>
      </span>
      {readOnly && (
        <span className="hidden xl:inline shrink-0 text-muted" title="Read-only access: sign in through Operations → Laboratories for live loops and writes">
          · read-only
        </span>
      )}
      {attention > 0 && (
        <span className="text-danger shrink-0">· {attention} need{attention === 1 ? 's' : ''} attention</span>
      )}
      {spend && (
        <span className="hidden xl:inline shrink-0 text-muted">
          · LLM {formatUSD(spend.spent_usd)}
          {spend.track_only ? ' · no cap' : ` / $${formatDecimal(spend.cap_usd, 0)} cap`}
          {spend.local_bypass ? ' · local $0' : ''}
          {spend.unmetered_count > 0 ? (
            <span title="Unmetered blind-stream LLM calls recorded without provider token counts">
              {` · ${spend.unmetered_count} blind`}
            </span>
          ) : ''}
        </span>
      )}
      {showAlert && (
        <span
          className={`min-w-0 max-w-[200px] truncate font-medium ${
            alert.level === 'anomalous'
              ? 'text-danger animate-pulse'
              : alert.level === 'notable'
                ? 'text-warning'
                : 'text-info'
          }`}
          title={`${alert.source} · ${alert.reason}`}
        >
          · {alert.channel} {alert.level}: {alert.message.slice(0, 80)}
          {alert.duplicates > 0 ? ` (×${alert.duplicates + 1})` : ''}
        </span>
      )}
      <span className="hidden sm:flex shrink-0 items-center gap-0.5 ml-auto" title="Presence dial: your current degree of presence gates what the Director may surface">
        {PRESENCE.map((p) => (
          <Button
            key={p.id}
            type="button"
            onClick={() => setPresence(p.id)}
            title={p.hint}
            aria-pressed={presence === p.id}
            className={`k-presence px-1.5 py-0.5 rounded-chip text-caption font-code transition-colors ${
              presence === p.id
                ? 'bg-accent text-on-accent font-medium'
                : 'text-muted hover:text-text'
            }`}
          >
            {p.label}
          </Button>
        ))}
      </span>
      <span className="sm:hidden shrink-0">
        <Button
          type="button"
          onClick={() => setShowDetails(true)}
          aria-haspopup="dialog"
          className="rounded-chip border border-border px-1.5 py-0.5 text-caption text-muted hover:text-text"
        >
          Details
        </Button>
      </span>
      {showDetails && (
        <div
          className="sm:hidden fixed inset-0 z-50 flex items-end bg-overlay"
          onClick={() => setShowDetails(false)}
        >
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Check-in details"
            className="w-full rounded-t-card border-t border-border-strong bg-surface-elev p-4 space-y-2 text-[12px] font-code text-label-secondary"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-center justify-between">
              <span className="font-medium text-text">Check-in</span>
              <Button
                ref={closeRef}
                type="button"
                onClick={() => setShowDetails(false)}
                className="rounded-control-compact border border-border px-2 py-1 text-[12px] text-label-secondary hover:text-text"
              >
                Close
              </Button>
            </div>
            {detailRows}
          </div>
        </div>
      )}
      <Button
        type="button"
        onClick={toggleMute}
        title={muted ? 'Unmute ambient laboratory sound' : 'Mute ambient laboratory sound'}
        className="shrink-0 text-muted hover:text-text transition-colors flex items-center"
      >
        {muted ? <VolumeX className="w-3.5 h-3.5" /> : <Volume2 className="w-3.5 h-3.5" />}
      </Button>
    </div>
  );
}
