import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { LabMembersPanel } from './LabMembersPanel';

const key = 'a'.repeat(64);
const member = {
  member_id: 'mem-1', tenant_id: 'lab-a', pubkey_hex: key, role: 'researcher',
  status: 'active' as const, invited_by: 'op', created_at: '2026-12-13T00:00:00Z',
};

function installFetch() {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  let members: typeof member[] = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const parsed = new URL(String(url));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: parsed.pathname, body });
    if (parsed.pathname === '/api/lab-members' && method === 'GET') {
      return { ok: true, status: 200, json: async () => ({ members }) };
    }
    if (parsed.pathname === '/api/lab-members' && method === 'POST') {
      members = [member];
      return { ok: true, status: 201, json: async () => ({ member }) };
    }
    if (parsed.pathname === '/api/lab-members' && method === 'DELETE') {
      members = [];
      return { ok: true, status: 200, json: async () => ({ ok: true }) };
    }
    return { ok: false, status: 404, json: async () => ({ message: 'unexpected' }) };
  });
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

describe('LabMembersPanel in a real browser', () => {
  it('adds a researcher key and revokes it through the dialog', async () => {
    const calls = installFetch();
    const screen = await render(<LabMembersPanel labs={[{ id: 'lab-a', display_name: 'Lab A' } as never]} />);
    await expect.poll(() => calls.filter((c) => c.method === 'GET').length).toBeGreaterThanOrEqual(1);
    await expect.element(screen.getByText(/No member keys/)).toBeVisible();

    await screen.getByLabelText('Member public key').fill(key);
    await screen.getByLabelText('Member role').selectOptions('researcher');
    await screen.getByRole('button', { name: 'Add member' }).click();
    await expect.poll(() => calls.find((c) => c.method === 'POST')?.body?.role).toBe('researcher');
    await expect.element(screen.getByText(/aaaaaaaaaaaaaaaa… · researcher · active/)).toBeVisible();

    await screen.getByRole('button', { name: 'Revoke' }).click();
    const confirm = screen.getByRole('button', { name: 'Revoke member' });
    await expect.poll(() => (confirm.element() as HTMLButtonElement).disabled).toBe(false);
    await confirm.click();
    await expect.poll(() => calls.filter((c) => c.method === 'DELETE').length).toBe(1);
    await expect.element(screen.getByText(/No member keys/)).toBeVisible();
  });
});
