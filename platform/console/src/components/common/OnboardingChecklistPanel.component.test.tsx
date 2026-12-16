import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { OnboardingChecklistPanel } from './OnboardingChecklistPanel';

afterEach(() => vi.unstubAllGlobals());

describe('OnboardingChecklistPanel', () => {
  it('renders action-required and warning items with remediation', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: true, status: 200,
      json: async () => ({
        ok: true,
        launch_ready: false,
        counts: { ok: 1, warn: 1, action_required: 1 },
        lab_mode: { single_lab_declared: true, single_lab_effective: false },
        items: [
          { id: 'api_token', label: 'Operator API token', status: 'ok', detail: 'configured' },
          { id: 'backup', label: 'Encrypted backup', status: 'action_required', detail: 'recipient unset', remediation: 'Set KUBONA_BACKUP_HYBRID_RECIPIENTS.' },
          { id: 'lab_mode', label: 'Lab posture', status: 'warn', detail: 'multi-lab ledger data present', remediation: 'Archive/reset the compose volume.' },
        ],
      }),
    }));
    await render(<OnboardingChecklistPanel />);
    await expect.poll(() => document.body.textContent).toContain('1 action(s) required');
    expect(document.body.textContent).toContain('Operator API token');
    expect(document.body.textContent).toContain('Set KUBONA_BACKUP_HYBRID_RECIPIENTS.');
    expect(document.body.textContent).toContain('Archive/reset the compose volume.');
  });

  it('shows unavailable error and rechecks on click', async () => {
    let calls = 0;
    vi.stubGlobal('fetch', async () => {
      calls++;
      if (calls === 1) return { ok: false, status: 503, json: async () => ({}) };
      return { ok: true, status: 200, json: async () => ({
        ok: true, launch_ready: true, counts: { ok: 1, warn: 0, action_required: 0 },
        lab_mode: { single_lab_declared: true, single_lab_effective: true },
        items: [{ id: 'api_token', label: 'Operator API token', status: 'ok', detail: 'configured', remediation: 'ignored when ok', docs: 'ignored' }],
      }) };
    });
    await render(<OnboardingChecklistPanel />);
    await expect.poll(() => document.body.textContent).toContain('Onboarding checklist unavailable');
    await userEvent.click(document.querySelector('button') as HTMLButtonElement);
    await expect.poll(() => document.body.textContent).toContain('launch-ready');
    expect(document.body.textContent).toContain('Operator API token');
    expect(document.body.textContent).not.toContain('ignored when ok');
  });


  it('renders unknown statuses and docs links with missing counts safely', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: true, status: 200,
      json: async () => ({
        ok: true, launch_ready: false,
        items: [{ id: 'weird', label: 'Weird item', status: 'custom_state', detail: 'details', remediation: 'fix it', docs: 'docs/weird.md' }],
        lab_mode: { single_lab_declared: true, single_lab_effective: true },
      }),
    }));
    await render(<OnboardingChecklistPanel />);
    await expect.poll(() => document.body.textContent).toContain('0 action(s) required');
    expect(document.body.textContent).toContain('custom state');
    expect(document.body.textContent).toContain('fix it');
    expect(document.body.textContent).toContain('docs/weird.md');
  });
});
