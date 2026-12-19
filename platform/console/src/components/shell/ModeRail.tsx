'use client';

import React, { useState } from 'react';
import { BadgeCheck, Dna, FlaskConical, Inbox, LayoutDashboard, Lock, Network, Settings, Bell } from 'lucide-react';
import { Button } from '@/components/ui/Button';

export type ShellMode = 'workbench' | 'bio' | 'chemistry' | 'evidence' | 'operations' | 'settings';

const MODES: Array<{
  id: ShellMode;
  label: string;
  description: string;
  icon: React.ComponentType<{ className?: string }>;
  testId: string;
}> = [
  { id: 'workbench', label: 'Workbench', description: 'Campaign canvas, runs, measurements', icon: LayoutDashboard, testId: 'dock-arena' },
  { id: 'bio', label: 'Bio', description: 'Structure-led biology and conjecture desk', icon: Dna, testId: 'dock-bio' },
  { id: 'chemistry', label: 'Chemistry', description: 'Canonical chemistry problems, challenger ladder, active spaces, spectra', icon: FlaskConical, testId: 'dock-chemistry' },
  { id: 'evidence', label: 'Evidence', description: 'Proofs, manuscripts, tribunal, codesign', icon: BadgeCheck, testId: 'dock-proofs' },
  { id: 'operations', label: 'Operations', description: 'Fleet, mesh, guardrails, models, labs', icon: Network, testId: 'dock-mesh' },
  { id: 'settings', label: 'Settings', description: 'Model, quantum, vault, and system settings', icon: Settings, testId: 'dock-settings' },
];

export function ModeRail({
  active,
  onSelect,
  airGapSovereign,
  onOpenGuardrails,
  onOpenCampaigns,
  needsYouCount = 0,
  needsYouOpen = false,
  needsYouStatus = 'ready',
  onOpenNeedsYou,
  notificationsCount = 0,
  notificationsOpen = false,
  onOpenNotifications,
}: {
  active: ShellMode;
  onSelect: (mode: ShellMode) => void;
  airGapSovereign: boolean;
  onOpenGuardrails?: () => void;
  onOpenCampaigns: () => void;
  /** Unread obligations waiting on the reviewer (report §3.1). */
  needsYouCount?: number;
  needsYouOpen?: boolean;
  /** Unknown is never labelled "nothing waiting". */
  needsYouStatus?: 'loading' | 'ready' | 'unavailable';
  onOpenNeedsYou?: () => void;
  notificationsCount?: number;
  notificationsOpen?: boolean;
  onOpenNotifications?: () => void;
}) {
  const [airGapOpen, setAirGapOpen] = useState(false);
  return (
    <aside aria-label="Primary modes" className="relative z-30 w-14 lg:w-16 h-full flex flex-col items-center justify-between py-5 border-r border-border bg-chrome shrink-0">
      <div className="flex flex-col items-center gap-6">
        <div title="Kubona — sovereign research console" className="flex items-center justify-center">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src="/assets/milimo_kubona_logo.png" alt="Kubona" width={40} height={34} className="h-9 w-auto object-contain" />
        </div>

        <div className="w-6 h-[1px] bg-border-strong" />

        <nav aria-label="Primary modes" className="flex flex-col items-center gap-3">
          {MODES.map((mode) => {
            const Icon = mode.icon;
            const isActive = active === mode.id;
            return (
              <button
                key={mode.id}
                type="button"
                data-testid={mode.testId}
                aria-label={mode.label}
                aria-pressed={isActive}
                aria-current={isActive ? 'page' : undefined}
                onClick={() => onSelect(mode.id)}
                title={`${mode.label} — ${mode.description}`}
                className={`group relative w-11 h-11 rounded-row flex items-center justify-center transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] hover:scale-105 focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
                  isActive
                    ? 'bg-lit text-on-lit border border-border-strong'
                    : 'text-muted hover:text-text hover:bg-fill border border-transparent hover:border-border'
                }`}
              >
                <Icon className="w-[21px] h-[21px]" />
                <span className="sr-only">{mode.label}</span>
              </button>
            );
          })}
        </nav>
      </div>

      <div className="flex flex-col items-center gap-3">
        {onOpenNeedsYou && (
          // The reviewer's inbox lives in the shell, not three levels deep:
          // the badge counts what has not been looked at yet, and the tray
          // stays until each item is decided (never merely dismissed).
          <button
            type="button"
            data-testid="dock-needs-you"
            aria-label={
              needsYouCount > 0
                ? `Needs you: ${needsYouCount} waiting`
                : needsYouStatus === 'unavailable'
                  ? 'Needs you: queue unavailable'
                  : needsYouStatus === 'loading'
                    ? 'Needs you: reading queue'
                    : 'Needs you: nothing waiting'
            }
            aria-expanded={needsYouOpen}
            aria-controls="needs-you-tray"
            title={
              needsYouCount > 0
                ? `${needsYouCount} waiting on you`
                : needsYouStatus === 'unavailable'
                  ? 'Queue unavailable — sign in or set the operator token'
                  : needsYouStatus === 'loading'
                    ? 'Reading the decision queue…'
                    : 'Nothing waiting on you'
            }
            onClick={onOpenNeedsYou}
            data-popover-trigger="needs-you"
            className={`relative w-9 h-9 rounded-control-compact flex items-center justify-center border hover:bg-fill focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
              needsYouOpen
                ? 'border-warning-edge bg-warning-wash text-warning-ink'
                : 'border-border text-muted hover:text-text'
            }`}
          >
            <Inbox className="w-[18px] h-[18px]" />
            {needsYouCount > 0 && (
              <span
                data-testid="needs-you-badge"
                className="absolute -top-1 -right-1 min-w-4 h-4 px-1 rounded-capsule bg-danger text-on-lit text-caption font-code font-bold leading-4 text-center"
              >
                {needsYouCount > 9 ? '9+' : needsYouCount}
              </span>
            )}
          </button>
        )}

        {onOpenNotifications && (
          <button
            type="button"
            data-testid="dock-notifications"
            aria-label={notificationsCount > 0 ? `Notifications: ${notificationsCount} unread` : 'Notifications: none unread'}
            aria-expanded={notificationsOpen}
            aria-controls="notification-center"
            title={notificationsCount > 0 ? `${notificationsCount} unread notification(s)` : 'No unread notifications'}
            onClick={onOpenNotifications}
            data-popover-trigger="notifications"
            className={`relative w-9 h-9 rounded-control-compact flex items-center justify-center border hover:bg-fill focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
              notificationsOpen ? 'border-info-edge bg-info-wash text-info-ink' : 'border-border text-muted hover:text-text'
            }`}
          >
            <Bell className="w-[18px] h-[18px]" />
            {notificationsCount > 0 && (
              <span className="absolute -top-1 -right-1 min-w-4 h-4 px-1 rounded-capsule bg-info text-on-lit text-caption font-code font-bold leading-4 text-center">
                {notificationsCount > 9 ? '9+' : notificationsCount}
              </span>
            )}
          </button>
        )}

        <div className="relative">
          <Button
            type="button"
            variant="ghost"
            size="compact"
            data-testid="airgap-status-trigger"
            aria-expanded={airGapOpen}
            aria-label={airGapSovereign ? 'Air-gap: sovereign, zero outbound egress' : 'Air-gap: egress open, network path live'}
            title={airGapSovereign ? 'Air-gap enclave: sovereign, 0 outbound egress (click for posture)' : 'Air-gap enclave: egress open (click for posture)'}
            onClick={() => setAirGapOpen((open) => !open)}
            className="w-9 h-9 p-0 rounded-control-compact flex items-center justify-center border cursor-pointer hover:opacity-90"
            style={
              airGapSovereign
                ? { color: 'var(--color-success)', background: 'color-mix(in oklab, var(--color-success) 14%, transparent)', borderColor: 'color-mix(in oklab, var(--color-success) 30%, transparent)' }
                : { color: 'var(--color-warning)', background: 'color-mix(in oklab, var(--color-warning) 14%, transparent)', borderColor: 'color-mix(in oklab, var(--color-warning) 30%, transparent)' }
            }
          >
            <Lock className="w-[18px] h-[18px]" />
          </Button>
          {airGapOpen && (
            <div
              role="dialog"
              aria-label="Air-gap and egress posture"
              data-testid="airgap-posture-popover"
              className="absolute left-12 bottom-0 z-50 w-64 rounded-card border border-border-strong bg-float p-3 shadow-[var(--shadow-float)] space-y-2 text-[12px]"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-code uppercase tracking-wider text-muted">Enclave Posture</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="compact"
                  onClick={() => setAirGapOpen(false)}
                  aria-label="Close enclave posture"
                >
                  ×
                </Button>
              </div>
              <p className="text-text">
                {airGapSovereign
                  ? 'Sovereign air-gap active: local LLM & zero outbound cloud egress.'
                  : 'Egress open: external provider network paths are permitted under guardrails.'}
              </p>
              {onOpenGuardrails && (
                <Button
                  type="button"
                  variant="ghost"
                  size="compact"
                  onClick={() => {
                    setAirGapOpen(false);
                    onOpenGuardrails();
                  }}
                  className="text-info-ink underline underline-offset-2 px-0"
                >
                  Open Operations → Guardrails
                </Button>
              )}
            </div>
          )}
        </div>

        <button
          type="button"
          aria-label="Campaigns"
          title="Campaigns"
          data-popover-trigger="campaigns"
          onClick={onOpenCampaigns}
          className="w-8 h-8 rounded-capsule bg-border-strong p-[1px] cursor-pointer hover:scale-105 transition-transform focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
        >
          <svg aria-hidden="true" viewBox="0 0 24 24" className="w-full h-full rounded-capsule bg-raised text-text p-1" fill="none">
            <rect x="2" y="2" width="20" height="20" rx="10" stroke="currentColor" strokeOpacity="0.25" strokeWidth="1.2" />
            <path d="M7 8v8M7 12l4-4M9.5 10.5L12 16M14 8h2.6a1.7 1.7 0 0 1 0 3.4H14V8Zm0 3.4h2.9a1.8 1.8 0 0 1 0 3.6H14v-3.6Z" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </button>
      </div>
    </aside>
  );
}
