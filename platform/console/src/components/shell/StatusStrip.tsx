'use client';

import React, { useEffect, useState } from 'react';
import { Volume2, VolumeX } from 'lucide-react';
import { Button } from '@/components/ui/Button';
import { BackendStatusBar } from '@/components/common/BackendStatusBar';
import { CheckInStrip } from '@/components/sovereign/CheckInStrip';
import { ApiProblemChip } from '@/components/shell/Banners';
import { dismissApiProblem, useApiProblem } from '@/domain/api-problem-state';
import { probeBloodVisualCapability } from '@/lib/blood-capability';
import type { Loop } from '@/types';

/** Vertical separator matching the shared Controls primitive's DOM/classes. */
function VerticalSeparator() {
  return <div role="separator" aria-orientation="vertical" className="k-separator k-separator-vertical" />;
}

/** One operational line: backend readiness + loops/spend/attention + opt-in Blood Acoustic SFX. */
export const StatusStrip = React.memo(function StatusStrip({
  loops,
  error,
  streamLive,
  lastEventAt,
}: {
  loops: Loop[];
  error?: string | null;
  streamLive?: boolean;
  lastEventAt?: string | null;
}) {
  const problem = useApiProblem();
  const [bloodActive, setBloodActive] = useState(false);
  const [sfxEnabled, setSfxEnabled] = useState(false);

  useEffect(() => {
    let active = true;
    void probeBloodVisualCapability().then((ok) => {
      if (active) setBloodActive(ok);
    });
    return () => {
      active = false;
    };
  }, []);

  const toggleAudioSfx = async () => {
    const next = !sfxEnabled;
    setSfxEnabled(next);
    if (next && bloodActive) {
      try {
        const { fetchBloodAudioSfx } = await import('@/lib/blood-visual');
        const cue = await fetchBloodAudioSfx('verdict_proved', 'wav');
        const url = URL.createObjectURL(cue.blob);
        const audio = new Audio(url);
        audio.volume = 0.25;
        audio.onended = () => URL.revokeObjectURL(url);
        void audio.play().catch(() => URL.revokeObjectURL(url));
      } catch {
        // Silent fail if browser autoplay blocks audio
      }
    }
  };

  return (
    <div className="flex min-h-8 min-w-0 max-w-full items-center gap-2 overflow-x-auto border-t border-border bg-chrome px-2 sm:px-3 py-1">
      <div className="min-w-0 max-w-[60vw] sm:max-w-none shrink truncate">
        <BackendStatusBar compact />
      </div>
      <VerticalSeparator />
      <div className="min-w-0 flex-1 overflow-x-auto">
        <CheckInStrip loops={loops} compact />
      </div>
      {bloodActive && (
        <>
          <VerticalSeparator />
          <span
            className="hidden sm:inline shrink-0 font-mono text-caption text-accent-ink"
            data-testid="chromosphere-kernel-badge"
          >
            Chromosphere · Blood
          </span>
          <Button
            size="compact"
            variant="ghost"
            onClick={() => void toggleAudioSfx()}
            aria-label={sfxEnabled ? 'Mute calibrated lab audio cues' : 'Enable calibrated lab audio cues'}
            title={sfxEnabled ? 'Lab Audio SFX enabled (−16 LUFS Blood pkg/audio/sfx)' : 'Enable opt-in Blood pkg/audio/sfx lab cues'}
            className="font-mono text-caption shrink-0"
            data-testid="status-strip-audio-toggle"
          >
            {sfxEnabled ? <Volume2 className="w-3 h-3 text-accent-ink" /> : <VolumeX className="w-3 h-3 text-muted" />}
            <span className="hidden md:inline">{sfxEnabled ? 'SFX On' : 'SFX'}</span>
          </Button>
        </>
      )}
      <span className="hidden 2xl:inline shrink-0 font-mono text-[12px] text-muted">
        {streamLive ? 'stream live' : 'stream idle'}
      </span>
      <span className="hidden xl:contents">
        <VerticalSeparator />
        <span className="max-w-40 shrink-0 truncate font-mono text-[12px] text-muted" title={lastEventAt ?? undefined}>
          {lastEventAt ? `last ${lastEventAt.slice(11, 19)}` : 'no events'}
        </span>
      </span>
      {problem && <ApiProblemChip problem={problem} onDismiss={() => dismissApiProblem(problem)} />}
      {error && (
        <span role="status" title={error} className="max-w-48 shrink-0 truncate font-mono text-[12px] text-warning">
          data refused
        </span>
      )}
    </div>
  );
});
