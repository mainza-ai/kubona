'use client';

import React, { useEffect, useState } from 'react';
import { Orbit, GitBranch, Radar, Zap, Crosshair, AlertTriangle, LayoutDashboard, Box, ChevronDown } from 'lucide-react';
import { formatElapsed } from '@/lib/time';

import type { ArenaView } from '@/types';

export type { ArenaView } from '@/types';

const VIEW_MODES: Array<{
  id: ArenaView;
  label: string;
  icon: React.ComponentType<{ className?: string }>;
}> = [
  { id: 'workbench', label: 'Workbench', icon: LayoutDashboard },
  { id: 'orbital', label: 'Orbital Space', icon: Orbit },
  { id: 'proof-dag', label: 'Proof DAG', icon: GitBranch },
  { id: 'hardware-qpu', label: 'Hardware QPU', icon: Radar },
];

interface ArenaHudProps {
  targetLabel: string;
  swarmDetail: string;
  view: ArenaView;
  onViewChange: (view: ArenaView) => void;
  spendUsd: number;
  spendCapUsd: number;
  sessionElapsed?: string;
  sessionCreatedAt?: string;
  statusText?: string | null;
  onRecenter: () => void;
  showWorkbench?: boolean;
  campaignTitle?: string;
  onOpenCampaigns?: () => void;
  experimentLabOpen?: boolean;
  onOpenExperimentLab?: () => void;
  onOpenMoleculeView?: () => void;
}

function fmt(v: unknown): string {
  return typeof v === 'number' && Number.isFinite(v) ? v.toFixed(2) : '—';
}

function ElapsedClockTick({ createdAt }: { createdAt: string }) {
  const [text, setText] = useState(() => formatElapsed(createdAt));

  useEffect(() => {
    const timer = setInterval(() => setText(formatElapsed(createdAt)), 1000);
    return () => clearInterval(timer);
  }, [createdAt]);

  return <div className="font-code text-[12px] text-label-secondary">T+ {text}</div>;
}

function ElapsedClock({ createdAt, fallback = '00:00:00' }: { createdAt?: string; fallback?: string }) {
  if (!createdAt) {
    return <div className="font-code text-[12px] text-label-secondary">T+ {fallback}</div>;
  }
  return <ElapsedClockTick key={createdAt} createdAt={createdAt} />;
}

export const ArenaHud = React.memo(function ArenaHud({
  targetLabel,
  swarmDetail,
  view,
  onViewChange,
  spendUsd,
  spendCapUsd,
  sessionElapsed = '00:00:00',
  sessionCreatedAt,
  statusText,
  onRecenter,
  showWorkbench = true,
  campaignTitle,
  onOpenCampaigns,
  experimentLabOpen = false,
  onOpenExperimentLab,
  onOpenMoleculeView,
}: ArenaHudProps) {
  const spendFinite = typeof spendUsd === 'number' && Number.isFinite(spendUsd);
  const capFinite = typeof spendCapUsd === 'number' && Number.isFinite(spendCapUsd) && spendCapUsd > 0;
  const overCap = spendFinite && capFinite && (spendUsd as number) > (spendCapUsd as number);
  return (
    <header className="k-arena-hud relative z-20 shrink-0 px-2.5 py-1.5 flex flex-wrap xl:flex-nowrap items-center gap-1.5 justify-between border-b border-border bg-chrome/95">
      <div className="flex items-center gap-x-2 gap-y-1 min-w-0 max-w-full bg-surface border border-border rounded-card sm:rounded-capsule px-2.5 py-1 shadow-[var(--shadow-raised)]">
        <span className="w-2 h-2 shrink-0 rounded-capsule" style={{ background: statusText ? 'var(--color-info)' : 'var(--color-success)' }} />
        <span className="font-code text-label text-text font-medium tracking-wide truncate max-w-[8rem] xl:max-w-[10.5rem]">{targetLabel}</span>
        {onOpenCampaigns && (
          <>
            <span className="text-border-strong shrink-0">|</span>
            <button
              type="button"
              data-popover-trigger="campaigns"
              onClick={onOpenCampaigns}
              aria-label={`Switch campaign: ${campaignTitle || 'Campaigns'}`}
              title={campaignTitle ? `Campaign: ${campaignTitle}` : 'Switch campaign'}
              className="flex items-center gap-1 min-h-[24px] px-1.5 rounded-[var(--radius-inset)] text-label font-medium text-label-secondary hover:text-text hover:bg-fill-hover transition-colors focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none max-w-[7rem] xl:max-w-[8.5rem]"
            >
              <span className="truncate">{campaignTitle || 'Campaigns'}</span>
              <ChevronDown className="w-3.5 h-3.5 shrink-0" />
            </button>
          </>
        )}
        <span className="text-border-strong hidden 2xl:inline">|</span>
        {statusText ? (
          <span data-testid="hud-status" aria-live="polite" aria-atomic="true" className="font-code text-[12px] text-info truncate max-w-[8rem]">{statusText}</span>
        ) : (
          <span className="font-code text-[12px] text-muted hidden 2xl:inline">{swarmDetail}</span>
        )}
      </div>

      <div
        role="tablist"
        aria-label="Arena view mode"
        className="bg-surface border border-border rounded-card sm:rounded-capsule p-0.5 flex flex-wrap sm:flex-nowrap items-center min-w-0 max-w-full overflow-x-auto scrollbar-none shadow-[var(--shadow-raised)]"
      >
        {VIEW_MODES.filter((m) => showWorkbench || m.id !== 'workbench').map((m) => {
          const Icon = m.icon;
          const isActive = view === m.id;
          return (
            <button
              key={m.id}
              role="tab"
              aria-selected={isActive}
              data-testid={`arena-view-${m.id}`}
              onClick={() => onViewChange(m.id)}
              className={`px-2 py-1 rounded-capsule text-label font-medium flex shrink-0 items-center gap-1 whitespace-nowrap transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
                isActive ? 'bg-lit text-on-lit' : 'text-muted hover:text-text'
              }`}
            >
              <Icon className="w-3.5 h-3.5 shrink-0" />
              <span>{m.label}</span>
            </button>
          );
        })}
      </div>

      <div className="flex flex-wrap sm:flex-nowrap items-center gap-1.5 min-w-0 max-w-full shrink-0">
        <div
          className={`bg-surface border rounded-capsule px-2.5 py-1 flex items-center gap-1.5 max-w-full shadow-[var(--shadow-raised)] ${overCap ? 'border-danger' : 'border-border'}`}
          data-testid="hud-spend"
          data-breach={overCap ? 'true' : undefined}
        >
          <div className="flex items-center gap-1" title={capFinite ? `$${fmt(spendUsd)} of $${fmt(spendCapUsd)} cap` : `$${fmt(spendUsd)} (no cap)`}>
            <Zap className="w-3.5 h-3.5 shrink-0" style={{ color: overCap ? 'var(--color-danger)' : 'var(--color-warning)' }} />
            <span className="font-code text-label font-medium whitespace-nowrap" style={{ color: overCap ? 'var(--color-danger)' : 'var(--color-warning)', fontWeight: overCap ? 700 : 500 }}>
              ${fmt(spendUsd)}
            </span>
            {overCap && (
              <span className="flex items-center gap-1 font-code text-[12px] text-danger bg-soft-rose-wash border border-soft-rose-edge rounded-capsule px-1.5 py-0.5">
                <AlertTriangle className="w-3 h-3" />
                OVER CAP
              </span>
            )}
          </div>
          <span className="text-border-strong">|</span>
          <ElapsedClock createdAt={sessionCreatedAt} fallback={sessionElapsed} />
        </div>

        {onOpenExperimentLab && (
          <button
            type="button"
            onClick={onOpenExperimentLab}
            aria-expanded={experimentLabOpen}
            title="Open Experiment & Discovery Lab (⌘E)"
            aria-label="Open Experiment & Discovery Lab"
            className={`h-8 px-2.5 rounded-capsule border text-label font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-[var(--shadow-raised)] flex items-center gap-1.5 focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
              experimentLabOpen
                ? 'bg-lit text-on-lit border-lit'
                : 'bg-surface border-border hover:border-accent-edge hover:bg-fill-hover text-label-secondary hover:text-text'
            }`}
          >
            <Zap className={`w-3.5 h-3.5 shrink-0 ${experimentLabOpen ? '' : 'text-accent-ink'}`} />
            <span>Experiment &amp; Discovery Lab</span>
          </button>
        )}
        {onOpenMoleculeView && (
          <button
            type="button"
            onClick={onOpenMoleculeView}
            title="Open molecule object view"
            aria-label="Open molecule object view"
            className="w-8 h-8 rounded-capsule bg-surface border border-border hover:border-accent-edge hover:bg-fill-hover text-accent-ink hover:text-text transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-[var(--shadow-raised)] flex items-center justify-center focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
          >
            <Box className="w-4 h-4" />
          </button>
        )}
        <button
          type="button"
          aria-label="Recenter viewport"
          title="Recenter viewport (0: fit · 1: 100%)"
          onClick={onRecenter}
          className="w-8 h-8 rounded-capsule bg-surface border border-border text-label-secondary hover:text-text hover:bg-fill-hover flex items-center justify-center transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] shadow-[var(--shadow-raised)] focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
        >
          <Crosshair className="w-[17px] h-[17px]" />
        </button>
      </div>
    </header>
  );
});
