'use client';

import React, { useEffect, useState } from 'react';
import { Volume2, VolumeX } from 'lucide-react';
import { AUTH_REQUIRED_EVENT } from '@/lib/api';
import { useCostProjection } from '@/domain/useCostProjection';
import { useAttention } from '@/lib/attention-context';
import type { Loop } from '@/types';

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

  // An anonymous 401 is not an expired session. Keep the sign-in affordance
  // local to this strip instead of raising the global destructive banner.
  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onRequired = () => setReadOnly(true);
    window.addEventListener(AUTH_REQUIRED_EVENT, onRequired);
    return () => window.removeEventListener(AUTH_REQUIRED_EVENT, onRequired);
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

  return (
    <div
      role="status"
      aria-label={`Check-in: ${loops.length} loops, ${running} running${attention > 0 ? `, ${attention} need attention` : ''}${spend ? `, LLM spend $${spend.spent_usd.toFixed(2)}` : ''}`}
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
          · LLM ${spend.spent_usd.toFixed(2)}
          {spend.track_only ? ' · no cap' : ` / $${spend.cap_usd.toFixed(0)} cap`}
          {spend.local_bypass ? ' · local $0' : ''}
          {spend.unmetered_count > 0 ? ` · ${spend.unmetered_count} blind` : ''}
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
          <button
            key={p.id}
            type="button"
            onClick={() => setPresence(p.id)}
            title={p.hint}
            aria-pressed={presence === p.id}
            className={`px-1.5 py-0.5 rounded-chip text-[11px] font-code transition-colors ${
              presence === p.id
                ? 'bg-accent text-on-accent font-medium'
                : 'text-muted hover:text-text'
            }`}
          >
            {p.label}
          </button>
        ))}
      </span>
      <button
        type="button"
        onClick={toggleMute}
        title={muted ? 'Unmute ambient laboratory sound' : 'Mute ambient laboratory sound'}
        className="shrink-0 text-muted hover:text-text transition-colors flex items-center"
      >
        {muted ? <VolumeX className="w-3.5 h-3.5" /> : <Volume2 className="w-3.5 h-3.5" />}
      </button>
    </div>
  );
}
