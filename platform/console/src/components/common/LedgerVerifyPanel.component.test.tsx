import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { LedgerVerifyPanel } from './LedgerVerifyPanel';


describe('LedgerVerifyPanel in a real browser', () => {
  beforeEach(() => vi.clearAllMocks());
  afterEach(() => vi.unstubAllGlobals());

  it('renders the measured fault count', async () => {
    vi.stubGlobal('fetch', async () => ({ ok: true, status: 200, json: async () => ({ ok: false, fault_count: 2, faults: [] }) }));
    const screen = await render(<LedgerVerifyPanel sessionId="s1" />);
    await screen.getByRole('button', { name: /Verify ledger/ }).click();
    await expect.poll(() => document.body.textContent).toContain('2 fault');

  });

  it('renders a refusal verbatim', async () => {
    vi.stubGlobal('fetch', async () => ({ ok: true, status: 200, json: async () => ({ ok: false, error: 'bearer required' }) }));
    const screen = await render(<LedgerVerifyPanel sessionId={null} />);
    await screen.getByRole('button', { name: /Verify ledger/ }).click();
    await expect.poll(() => document.body.textContent).toContain('bearer required');
  });

  it('exercises Schema-37 read-only SQLite audit explorer success, empty, and error paths', async () => {
    let call = 0;
    vi.stubGlobal('fetch', async () => {
      call += 1;
      if (call === 1) {
        return { ok: true, status: 200, json: async () => ({ ok: true, rows: [{ id: 1, event_type: 'classical_anchor' }] }) };
      }
      if (call === 2) {
        return { ok: true, status: 200, json: async () => ({ ok: true, rows: [] }) };
      }
      return { ok: false, status: 400, json: async () => ({ ok: false, error: 'table_not_allowlisted' }) };
    });
    const screen = await render(<LedgerVerifyPanel sessionId="s1" />);
    await screen.getByRole('button', { name: 'ledger_events' }).click();
    await expect.poll(() => document.body.textContent).toContain('classical_anchor');
    await screen.getByRole('button', { name: 'qec_runs' }).click();
    await expect.poll(() => document.body.textContent).toContain('0 rows in qec_runs');
    await screen.getByRole('button', { name: 'manuscripts' }).click();
    await expect.poll(() => document.body.textContent).toContain('HTTP 400');
  });
});
