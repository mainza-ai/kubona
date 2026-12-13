import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { AirGapSwitchRow } from './AirGapControl';

// G-13: the air-gap toggle is a switch with an accessible name and state
// (axe `button-name` was violated by an icon-only button with only a title).
describe('AirGapSwitchRow accessibility', () => {
  it('exposes a named switch with its checked state', async () => {
    const screen = await render(<AirGapSwitchRow value={true} onToggle={() => {}} />);
    const sw = screen.getByRole('switch', { name: 'Sovereign air-gap mode' });
    await expect.element(sw).toBeVisible();
    expect(sw.element().getAttribute('aria-checked')).toBe('true');
  });

  it('reports unknown state as mixed and disables the switch', async () => {
    const screen = await render(<AirGapSwitchRow value={null} onToggle={() => {}} />);
    const sw = screen.getByRole('switch', { name: 'Sovereign air-gap mode' });
    expect(sw.element().getAttribute('aria-checked')).toBe('mixed');
    expect((sw.element() as HTMLButtonElement).disabled).toBe(true);
  });

  it('toggles through the handler when engaged state is off', async () => {
    const onToggle = vi.fn();
    const screen = await render(<AirGapSwitchRow value={false} onToggle={onToggle} />);
    (screen.getByRole('switch').element() as HTMLButtonElement).click();
    expect(onToggle).toHaveBeenCalledTimes(1);
  });
});
