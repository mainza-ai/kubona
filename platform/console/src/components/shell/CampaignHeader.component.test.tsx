import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { CampaignHeader } from './CampaignHeader';

afterEach(() => vi.unstubAllGlobals());

describe('CampaignHeader in a real browser', () => {
  it('renders $0.00 spend cap accurately and supports edit validation, Escape close, save, and archive', async () => {
    const calls: Array<{ method: string; body: Record<string, unknown> }> = [];
    vi.stubGlobal('fetch', async (_url: string, init?: RequestInit) => {
      const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {};
      calls.push({ method: init?.method ?? 'GET', body });
      return {
        ok: true,
        status: 200,
        json: async () => ({ id: 's1', title: body.title ?? 'Zero Cap', status: body.status ?? 'active', spend_limit_usd: body.spend_limit_usd ?? 0 }),
      };
    });

    const onOpenCampaigns = vi.fn();
    const screen = await render(
      <CampaignHeader
        campaign={null}
        session={{
          id: 's1',
          title: 'Zero Cap',
          created_at: '',
          updated_at: '',
          status: 'active',
          current_spend_usd: 0,
          spend_limit_usd: 0,
        } as never}
        statusText="ready"
        mode="multi_lab"
        labId="lab-alpha"
        onOpenCampaigns={onOpenCampaigns}
      />,
    );

    expect(document.body.textContent).toContain('$0.00 / $0.00');
    expect(document.body.textContent).toContain('Multi-lab');
    expect(document.querySelector('[data-testid="active-lab-indicator"]')?.textContent).toContain('lab lab-alpha');

    // Open edit popover, verify validation, Escape dismisses it.
    await screen.getByRole('button', { name: 'Edit campaign title, cap, or archive' }).click();
    await screen.getByLabelText('Campaign title').fill('ab');
    await screen.getByRole('button', { name: 'Save' }).click();
    await expect.poll(() => document.body.textContent).toContain('Title must be at least 3 characters.');

    await screen.getByLabelText('Campaign title').fill('Valid Title');
    await screen.getByLabelText('Campaign spend cap USD').fill('-5');
    await screen.getByRole('button', { name: 'Save' }).click();
    await expect.poll(() => document.body.textContent).toContain('Spend cap must be >= 0.');

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await expect.poll(() => document.querySelector('[role="dialog"]')).toBeNull();

    // Reopen and save valid edit, then archive.
    await screen.getByRole('button', { name: 'Edit campaign title, cap, or archive' }).click();
    await screen.getByLabelText('Campaign title').fill('Updated Campaign');
    await screen.getByLabelText('Campaign spend cap USD').fill('0');
    await screen.getByRole('button', { name: 'Save' }).click();
    await expect.poll(() => calls.length).toBe(1);
    expect(calls[0].body.spend_limit_usd).toBe(0);

    await screen.getByRole('button', { name: 'Edit campaign title, cap, or archive' }).click();
    await screen.getByRole('button', { name: 'Archive' }).click();
    await expect.poll(() => calls.length).toBe(2);
    expect(calls[1].body.status).toBe('archived');
  });
});
