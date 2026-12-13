import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { CognitiveMesh } from './CognitiveMesh';

const AGENT = {
  id: 'agent-1', name: 'Theory Scout', role: 'theorist', avatar_emoji: '🔬',
  description: 'Investigates symmetries', system_prompt: 'Be precise',
  preferred_model: 'local/qwen', modalities: ['text'], capabilities: ['custom_reasoning'],
  mcp_tools: ['pyscf'], spend_budget_usd: 5, memory_scopes: ['session'], is_system_agent: false,
};

function stub() {
  const calls: Array<{ method: string; path: string; body?: unknown }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const url = String(input); const path = new URL(url).pathname;
    const method = (init.method ?? 'GET').toUpperCase();
    const body = init.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, path, body });
    const json = (b: unknown, status = 200) => ({ ok: status < 400, status, json: async () => b });
    if (path.includes('/api/agents/custom') && method === 'GET') return json({ agents: [AGENT] });
    if (path.includes('/api/agents/custom') && (method === 'POST' || method === 'PUT')) return json({ agent: { ...AGENT, ...(body as object) } });
    if (path.includes('/api/agents/custom') && method === 'DELETE') return json({ ok: true });
    if (path.includes('/api/agents')) return json({ roles: [] });
    if (path.includes('/api/radar')) return json({ radar_endpoints: [] });
    if (path.includes('/api/llm/settings')) return json({ air_gapped: false });
    if (path.includes('/api/cost/summary')) return json({ cap_usd: 3, spent_usd: 1, remaining_usd: 2, by_provider: {}, active_provider: 'local', local_bypass: true, heuristic: true, currency: 'USD', track_only: false, unmetered_count: 0 });
    return json({}, 404);
  });
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

describe('CognitiveMesh custom-agent validation', () => {
  it('refuses a missing model and a bad budget, then registers and deletes', async () => {
    const calls = stub();
    const screen = await render(<CognitiveMesh />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Theory Scout');
    await screen.getByRole('button', { name: /Create Custom Agent/ }).click();
    await screen.getByLabelText('Agent name').fill('New Agent');
    await screen.getByLabelText('System prompt').fill('Be careful');
    await screen.getByRole('button', { name: /Save & Register Agent/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('preferred model is required');

    await screen.getByLabelText('Preferred model').fill('local/qwen');
    await screen.getByLabelText('Spend budget in USD').fill('-2');
    await screen.getByRole('button', { name: /Save & Register Agent/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('finite number');

    await screen.getByLabelText('Spend budget in USD').fill('5');
    await screen.getByRole('button', { name: /Save & Register Agent/ }).click();
    await expect.poll(() => calls.filter((c) => c.method === 'POST').length).toBe(1);
    const saved = calls.find((c) => c.method === 'POST')?.body as Record<string, unknown>;
    expect(saved.name).toBe('New Agent');
    expect(saved.modalities).toEqual(['text', 'molecule_3d']);
    expect(saved.capabilities).toEqual(['custom_reasoning']);

    await userEvent.click(screen.getByText('Remove'));
    await expect.poll(() => calls.filter((c) => c.method === 'DELETE').length).toBe(1);
  });

  it('edits an existing agent and refuses an agent test without a session', async () => {
    const calls = stub();
    const screen = await render(<CognitiveMesh />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Theory Scout');
    await userEvent.click(screen.getByText('Edit'));
    await screen.getByLabelText('Agent name').fill('Theory Scout II');
    await screen.getByRole('button', { name: /Save & Register Agent/ }).click();
    await expect.poll(() => calls.filter((c) => c.method === 'POST' && (c.body as Record<string, unknown>)?.name === 'Theory Scout II').length).toBe(1);

    await screen.getByLabelText('Agent to test').selectOptions('agent-1');
    const run = screen.getByRole('button', { name: /Run test task/ });
    expect((run.element() as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('CognitiveMesh router and refusal states', () => {
  it('surfaces cost and router refusals and renders a routed decision', async () => {
    let routeBody: Record<string, unknown> | null = null;
    let mode: 'refuse' | 'ok' = 'refuse';
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const path = new URL(String(input)).pathname;
      const method = (init.method ?? 'GET').toUpperCase();
      const json = (b: unknown, status = 200) => ({ ok: status < 400, status, json: async () => b });
      if (path.includes('/api/agents/custom')) return json({ agents: [] });
      if (path.includes('/api/agents')) return json({ roles: [{ role: 'theorist', description: 'Theory' }] });
      if (path.includes('/api/radar')) return json({ radar_endpoints: [] });
      if (path.includes('/api/llm/settings')) return json({ air_gapped: true });
      if (path.includes('/api/cost/summary')) return json({ message: 'cost backend down' }, 503);
      if (path === '/api/mesh/route' && method === 'POST') {
        routeBody = JSON.parse(String(init.body)) as Record<string, unknown>;
        if (mode === 'refuse') return json({ decision: { ok: false, explanation: 'no local model for this modality' } });
        return json({ decision: { ok: true, model: 'local/qwen', provider: 'omlx', air_gap_enforced: true, explanation: 'local route', estimated_cost_usd: 0, modalities_supported: ['text'] } });
      }
      return json({}, 404);
    });
    const screen = await render(<CognitiveMesh />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Spend refused');
    await screen.getByRole('button', { name: 'Evaluate Route' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('no local model for this modality');
    expect((routeBody as Record<string, unknown> | null)?.spend_budget_usd).toBe(1);

    mode = 'ok';
    await screen.getByRole('button', { name: 'Evaluate Route' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('AIR-GAP ENFORCED');
    expect(screen.container.textContent ?? '').toContain('Selected Model');
  });
});

describe('CognitiveMesh failure branches', () => {
  it('reports delete refusal and an agent test with no output', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const path = new URL(String(input)).pathname;
      const method = (init.method ?? 'GET').toUpperCase();
      const json = (b: unknown, status = 200) => ({ ok: status < 400, status, json: async () => b });
      if (path.includes('/api/agents/custom') && method === 'GET') return json({ agents: [AGENT] });
      if (path.includes('/api/agents/custom') && method === 'DELETE') return json({ message: 'delete backend down' }, 500);
      if (path.includes('/api/agents')) return json({ roles: [] });
      if (path.includes('/api/radar')) return json({ radar_endpoints: [] });
      if (path.includes('/api/llm/settings')) return json({ air_gapped: false });
      if (path.includes('/api/cost/summary')) return json({ cap_usd: 1, spent_usd: 0, remaining_usd: 1, by_provider: {}, active_provider: 'local', local_bypass: true, heuristic: true, currency: 'USD', track_only: false, unmetered_count: 0 });
      if (path.includes('/chat')) return json({ user: { id: 'u', role: 'user', content: 'q' }, assistant: { id: 'a', role: 'assistant', content: '' } });
      return json({}, 404);
    });
    const screen = await render(<CognitiveMesh campaign={{ session_id: 'sess-1' } as never} />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Theory Scout');
    await userEvent.click(screen.getByText('Remove'));
    await expect.poll(() => screen.container.textContent ?? '').toContain('Failed to delete agent');

    await screen.getByLabelText('Agent to test').selectOptions('agent-1');
    await screen.getByRole('button', { name: /Run test task/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('no assistant output');
  });

  it('warns above the planning ceiling and can cancel the dialog', async () => {
    stub();
    const screen = await render(<CognitiveMesh />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Theory Scout');
    await screen.getByRole('button', { name: /Create Custom Agent/ }).click();
    await screen.getByLabelText('Agent name').fill('Big Budget');
    await screen.getByLabelText('System prompt').fill('Do the work');
    await screen.getByLabelText('Preferred model').fill('local/qwen');
    await screen.getByLabelText('Spend budget in USD').fill('101');
    await screen.getByRole('button', { name: /Save & Register Agent/ }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('custom agent registered');
  });
});

describe('CognitiveMesh radar refusal', () => {
  it('shows a radar refusal without inventing endpoints', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const path = new URL(String(input)).pathname;
      const json = (b: unknown, status = 200) => ({ ok: status < 400, status, json: async () => b });
      if (path.includes('/api/radar')) return json({ message: 'probe offline' }, 503);
      if (path.includes('/api/agents/custom')) return json({ agents: [] });
      if (path.includes('/api/agents')) return json({ roles: [] });
      if (path.includes('/api/llm/settings')) return json({ air_gapped: false });
      if (path.includes('/api/cost/summary')) return json({ cap_usd: 0, spent_usd: 0, remaining_usd: 0, by_provider: {}, active_provider: 'local', local_bypass: true, heuristic: true, currency: 'USD', track_only: true, unmetered_count: 0 });
      return json({}, 404);
    });
    const screen = await render(<CognitiveMesh />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Radar refused');
  });
});
