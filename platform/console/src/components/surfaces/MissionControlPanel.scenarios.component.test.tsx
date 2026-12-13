import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { MissionControlPanel } from './MissionControlPanel';

function json(payload: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: status === 200 ? 'OK' : 'Error',
    json: async () => payload,
    text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

function mission(id: string, status: string, over: Record<string, unknown> = {}) {
  return {
    mission_id: id, session_id: 's1', objective: `Objective for ${id}`, domain: 'experiment',
    status, novelty_class: 'reproduction', evidence_basis: 'none',
    measured_spend_usd: null, budget_committed_usd: 0, spend_basis: 'unstarted',
    oversight: { approvals_granted: 0, approvals_required: 0, human_minutes: 0 },
    steps: [], checkpoints: [], ...over,
  };
}

const MISSIONS = [
  mission('mis_draft', 'draft'),
  mission('mis_running', 'running', {
    steps: [{ step_id: 'stp_1', step_index: 1, kind: 'experiment', status: 'completed', reason: '', summary: 'measured H2' }],
    checkpoints: [{ checkpoint_id: 'cp_1', mission_id: 'mis_running', step_index: 1, branch_label: 'main', created_at: '2026-12-01T00:00:00Z' }],
    oversight: { approvals_granted: 1, approvals_required: 1, human_minutes: 0.2 },
  }),
  mission('mis_paused', 'paused', {
    checkpoints: [{ checkpoint_id: 'cp_2', mission_id: 'mis_paused', step_index: 2, branch_label: 'main', created_at: '2026-12-01T00:00:00Z' }],
    steps: [{ step_id: 'stp_2', step_index: 1, kind: 'experiment', status: 'completed' }],
  }),
  mission('mis_blocked', 'blocked', { blocker: 'approval required', risk_level: 'high' }),
  mission('mis_waiting', 'waiting_approval'),
  mission('mis_completed', 'completed', { steps: [{ step_id: 'stp_3', step_index: 1, kind: 'experiment', status: 'completed' }] }),
  mission('mis_aborted', 'aborted', { evidence_basis: 'in_process' }),
  mission('mis_failed', 'failed', { steps: [{ step_id: 'stp_4', step_index: 1, kind: 'experiment', status: 'failed', reason: 'boom' }] }),
];

function installFetch(options: { stepError?: string } = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    const path = url.pathname;
    if (path === '/api/sessions/s1/missions' && method === 'GET') return json({ session_id: 's1', missions: MISSIONS });
    if (path === '/api/sessions/s1/missions' && method === 'POST') return json({ ok: true, mission_id: 'mis_new', status: 'draft' });
    if (/\/missions\/[^/]+\/clone$/.test(path)) return json({ ok: true, mission_id: 'mis_clone', status: 'draft' });
    if (/\/missions\/[^/]+\/report$/.test(path)) {
      return json({
        mission_id: 'mis_completed', status: 'completed',
        report: { signed: true, verification_status: 'measured', evidence_basis: 'ledger_jobs', sha256: 'a'.repeat(64) },
        steps: [{ step_id: 'stp_3', step_index: 1, kind: 'experiment', status: 'completed' }],
        checkpoints: [],
        bundle: { mission_id: 'mis_completed', report: { signed: true } },
      });
    }
    if (/\/missions\/[^/]+\/[a-z]+$/.test(path) && method === 'POST') {
      const action = path.split('/').pop();
      if (options.stepError && action === 'step') return json({ message: options.stepError }, 409);
      return json({ ok: true, mission_id: 'mis_x', status: 'running', action });
    }
    return json({ ok: true });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function articleFor(container: HTMLElement, id: string): HTMLElement | null {
  return Array.from(container.querySelectorAll('article')).find((a) => (a.textContent ?? '').includes(id)) ?? null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('MissionControlPanel status actions', () => {
  it('drives start, approve, resume, step, run, checkpoint and pause across statuses', async () => {
    const calls = installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('mis_draft');
    const draft = articleFor(screen.container, 'mis_draft')!;
    await userEvent.click(buttonByText(draft, 'Start')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('start applied');
    const waiting = articleFor(screen.container, 'mis_waiting')!;
    await userEvent.click(buttonByText(waiting, 'Approve')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('approve applied');
    const paused = articleFor(screen.container, 'mis_paused')!;
    await userEvent.click(buttonByText(paused, 'Resume')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('resume applied');
    const running = articleFor(screen.container, 'mis_running')!;
    await userEvent.click(buttonByText(running, 'Run Step')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('step applied');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_running')!, 'Run 3 Steps')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('run applied');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_running')!, 'Checkpoint')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('checkpoint applied');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_running')!, 'Pause')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('pause applied');
    expect(calls.some((c) => c.path.endsWith('/mis_running/checkpoint') && c.body?.branch_label === 'cp-2')).toBe(true);
  });

  it('completes and stops missions where allowed', async () => {
    installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('mis_running');
    const running = () => articleFor(screen.container, 'mis_running')!;
    await userEvent.click(buttonByText(running(), 'Complete')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('complete applied');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_running')!, 'Stop')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('stop applied');
    const blocked = articleFor(screen.container, 'mis_blocked')!;
    expect(buttonByText(blocked, 'Resume')).toBeTruthy();
    expect(buttonByText(blocked, 'Stop')).toBeTruthy();
  });

  it('clones terminal missions and opens their report', async () => {
    installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('mis_completed');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_completed')!, 'Clone mission')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Cloned mis_completed');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_aborted')!, 'Retry as new mission')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Cloned mis_aborted');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_completed')!, 'Report')!);
    await expect.poll(() => screen.container.querySelector('[aria-label="Mission report"]')).toBeTruthy();
    expect(screen.container.textContent).toContain('Mission report · mis_completed');
    await userEvent.click(buttonByText(screen.container, 'Close')!);
  });

  it('warns on approval refusals and shows the approval-needed banner', async () => {
    installFetch({ stepError: 'mission requires explicit approval before execution' });
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('mis_running');
    await userEvent.click(buttonByText(articleFor(screen.container, 'mis_running')!, 'Run Step')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('explicit approval');
    expect(screen.container.textContent).toContain('Approve mission mis_running for execution');
    await userEvent.click(buttonByText(screen.container, 'Approve mission mis_running')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('approve applied');
  });

  it('registers a draft and validates the objective', async () => {
    const calls = installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Register Autonomous Mission');
    const objective = screen.container.querySelector('input[placeholder^="e.g. Benchmark Weight-5"]') as HTMLInputElement;
    await userEvent.fill(objective, 'Verify H2 (accuracy');
    await expect.poll(() => screen.container.textContent ?? '').toContain('unbalanced parentheses');
    await userEvent.fill(objective, 'Verify H2 accuracy');
    await userEvent.click(buttonByText(screen.container, 'Save Mission Draft')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('mis_new');
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sessions/s1/missions')).toBe(true);
  });

  it('renders the no-session state', async () => {
    installFetch();
    const screen = await render(<MissionControlPanel sessionId="" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Select a campaign to view its missions');
  });
});
