import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { OversightGovernancePanel } from './OversightGovernancePanel';

function ok(payload: unknown) {
  return {
    ok: true, status: 200, statusText: 'OK',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

function bad(status: number, payload: unknown) {
  return {
    ok: false, status, statusText: 'Error',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

const POLICY = {
  stages: { hypothesize: 'suggest', plan: 'approve', execute: 'approve', collapse: 'act' },
  max_act_budget_usd: 2.5,
  agentic_enabled: false,
  agentic_locked: true,
  updated_at: '2026-12-01T00:00:00Z',
};

const HISTORY = {
  session_id: 's1',
  entries: [
    { event_id: 12, event_type: 'autonomy_policy_updated', timestamp: '2026-12-01T00:00:00Z' },
    { event_id: 11, event_type: 'autonomy_halted', timestamp: '2026-11-30T00:00:00Z' },
    { event_id: 0, event_type: 'campaign_created', timestamp: '2026-11-29T00:00:00Z', rollbackable: false },
  ],
};

const RECEIPTS = {
  session_id: 's1',
  receipts: [
    { id: 'r-1', event_type: 'job_cancelled', timestamp: '2026-12-01T00:00:00Z', summary: 'Cancelled job 7', undoable: true },
    { id: 'r-2', event_type: 'policy_changed', timestamp: '2026-12-01T00:00:00Z', undoable: false, reason: 'policy is append-only' },
  ],
};

function installFetch(options: {
  policy?: typeof POLICY;
  history?: typeof HISTORY;
  receipts?: typeof RECEIPTS;
  telemetry?: Record<string, unknown> | null;
  updateResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  haltResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  rollbackResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
  undoResult?: ReturnType<typeof ok> | ReturnType<typeof bad>;
} = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (url.pathname === '/api/sessions/s1/autonomy' && method === 'GET') {
      return ok({ session_id: 's1', policy: options.policy ?? POLICY, source: 'session' });
    }
    if (url.pathname === '/api/sessions/s1/autonomy' && method === 'PUT') {
      return options.updateResult ?? ok({ policy: { ...POLICY, agentic_locked: false }, source: 'session' });
    }
    if (url.pathname === '/api/sessions/s1/autonomy/history') return ok(options.history ?? HISTORY);
    if (url.pathname === '/api/sessions/s1/autonomy/halt') {
      return options.haltResult ?? ok({ policy: { ...POLICY, stages: { hypothesize: 'suggest' } }, cancelled_jobs: 2, paused_loops: 1 });
    }
    if (url.pathname === '/api/sessions/s1/autonomy/rollback') {
      return options.rollbackResult ?? ok({ policy: POLICY, source_event_id: 12 });
    }
    if (url.pathname === '/api/sessions/s1/receipts') return ok(options.receipts ?? RECEIPTS);
    if (/^\/api\/sessions\/s1\/receipts\/[^/]+\/undo$/.test(url.pathname)) {
      return options.undoResult ?? ok({ ok: true, target_id: 'job-7', action: 'resubmit_job' });
    }
    if (url.pathname === '/api/ops/science') {
      return ok(options.telemetry !== undefined ? options.telemetry : { active_missions: 2, loops: { running: 3 }, last_run: '2026-12-01T00:00:00Z' });
    }
    return bad(404, { message: 'unavailable' });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function fieldByLabel(container: HTMLElement, label: string): HTMLInputElement | HTMLSelectElement | null {
  const match = Array.from(container.querySelectorAll('label')).find((element) =>
    (element.textContent ?? '').trim().toLowerCase() === label.toLowerCase()
  );
  if (!match) return null;
  const id = match.getAttribute('for');
  return id ? (container.querySelector(`#${CSS.escape(id)}`) as HTMLInputElement | HTMLSelectElement | null) : null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('OversightGovernancePanel', () => {
  it('renders the loaded policy, history, receipts and science telemetry', async () => {
    installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('operator locked');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Policy history (3)');
    expect(text).toContain('Action receipts & undo (2)');
    expect(text).toContain('Cancelled job 7');
    expect(text).toContain('policy is append-only');
    expect(text).toContain('Science Ops Telemetry');
    expect(text).toContain('active missions');
    expect(text).toContain('running');
    expect(text).toContain('3');
  });

  it('renders nothing without a session', async () => {
    installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="" />);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.container.textContent ?? '').toBe('');
  });

  it('rejects a non-finite act budget and saves a valid policy', async () => {
    const calls = installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Save stage policy');
    await userEvent.fill(fieldByLabel(screen.container, 'Act cap ($)')!, '-1');
    await userEvent.click(buttonByText(screen.container, 'Save stage policy')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Max act budget must be a finite number >= 0');
    await userEvent.fill(fieldByLabel(screen.container, 'Act cap ($)')!, '1.5');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'hypothesize') as HTMLSelectElement, 'act');
    await userEvent.click(buttonByText(screen.container, 'Save stage policy')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Autonomy policy saved');
    const put = calls.find((c) => c.method === 'PUT');
    expect(put?.body).toMatchObject({ max_act_budget_usd: 1.5, stages: { hypothesize: 'act' } });
  });

  it('clears the operator lock through the explicit unlock action', async () => {
    const calls = installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Clear operator lock');
    await userEvent.click(buttonByText(screen.container, 'Clear operator lock')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Operator lock cleared and policy updated');
    const put = calls.find((c) => c.method === 'PUT');
    expect(put?.body).toMatchObject({ agentic_locked: false, agentic_enabled: true });
  });

  it('reports a refused policy save', async () => {
    installFetch({ updateResult: bad(409, { message: 'policy is frozen' }) });
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Save stage policy');
    await userEvent.click(buttonByText(screen.container, 'Save stage policy')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('policy is frozen');
  });

  it('halts through the confirm dialog and reports cancelled counts', async () => {
    const calls = installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Operator halt');
    await userEvent.click(buttonByText(screen.container, 'Operator halt')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Trigger operator halt?');
    await userEvent.click(buttonByText(screen.container, 'Confirm halt')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('2 jobs cancelled, 1 loops paused');
    expect(calls.some((c) => c.path.endsWith('/autonomy/halt') && c.body?.reason === 'operator halt')).toBe(true);
  });

  it('rolls a policy back to a history event and undoes a receipt', async () => {
    const calls = installFetch();
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Policy history');
    const details = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Policy history'))!;
    await userEvent.click(details);
    await userEvent.click(buttonByText(screen.container, 'Rollback')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Rolled back autonomy policy to event #12');
    const receipts = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Action receipts'))!;
    await userEvent.click(receipts);
    await userEvent.click(buttonByText(screen.container, 'Undo')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Undid receipt r-1');
    expect(calls.some((c) => c.path.endsWith('/rollback') && c.body?.event_id === 12)).toBe(true);
  });

  it('reports refused rollback, halt and undo actions', async () => {
    installFetch({
      haltResult: bad(409, { message: 'halt refused' }),
      rollbackResult: bad(409, { message: 'rollback refused' }),
      undoResult: bad(409, { message: 'undo refused' }),
    });
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Operator halt');
    await userEvent.click(buttonByText(screen.container, 'Operator halt')!);
    await userEvent.click(buttonByText(screen.container, 'Confirm halt')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('halt refused');
    const history = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Policy history'))!;
    await userEvent.click(history);
    await userEvent.click(buttonByText(screen.container, 'Rollback')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('rollback refused');
    const receipts = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Action receipts'))!;
    await userEvent.click(receipts);
    await userEvent.click(buttonByText(screen.container, 'Undo')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('undo refused');
  });

  it('renders empty receipts and no telemetry when the backend returns nothing', async () => {
    installFetch({ receipts: { session_id: 's1', receipts: [] }, telemetry: null, history: { session_id: 's1', entries: [] } });
    const screen = await render(<OversightGovernancePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No receipts recorded yet');
    expect(screen.container.textContent).not.toContain('Policy history');
    expect(screen.container.textContent).not.toContain('Science Ops Telemetry');
  });
});
