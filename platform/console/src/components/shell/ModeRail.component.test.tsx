import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ModeRail } from './ModeRail';

afterEach(() => vi.unstubAllGlobals());

describe('ModeRail in a real browser (H-03)', () => {
  it('exposes every primary mode and the unknown-aware needs-you badge', async () => {
    const onSelect = vi.fn();
    const screen = await render(
      <ModeRail
        active="operations"
        onSelect={onSelect}
        airGapSovereign={false}
        onOpenCampaigns={() => {}}
        needsYouCount={3}
        needsYouStatus="ready"
        onOpenNeedsYou={() => {}}
      />,
    );
    const rail = screen.getByRole('complementary', { name: 'Primary modes' });
    expect(rail).toBeTruthy();
    expect(screen.getByTestId('dock-bio')).toBeTruthy();
    expect(screen.getByTestId('dock-chemistry')).toBeTruthy();
    for (const name of ['Operations', 'Evidence', 'Agent', 'Arena', 'Chemistry']) {
      expect(screen.getByRole('button', { name })).toBeTruthy();
    }
    expect(screen.getByRole('button', { name: /Needs you.*3/i })).toBeTruthy();
  });
});
