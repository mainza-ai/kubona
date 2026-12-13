import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { BlackboardLabView } from './BlackboardLabView';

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

const ACCESS = {
  mode: 'local_private', role: 'local_researcher', single_lab: true, anonymous_chat: true,
  llm_local: true, campaign_create: true, auth_required: false,
};

const MESSAGES = [
  {
    message_id: 'msg_proposal_1', session_id: 's1', campaign_id: 's1', type: 'proposal',
    author: 'proposer-a', author_role: 'proposer', reason: 'Compare protocols', trace_id: 'trace-1234567890',
    body: { hypothesis: 'Givens lowers error' }, created_at: '2026-12-01T00:00:00Z',
  },
  {
    message_id: 'msg_review_1', session_id: 's1', campaign_id: 's1', type: 'review',
    author: 'reviewer-b', author_role: 'reviewer', blinded_first_pass: true,
    evidence_artifact_ids: ['art-1', 'art-2'], created_at: '2026-12-01T00:01:00Z',
  },
  {
    message_id: 'msg_objection_1', session_id: 's1', type: 'objection', author: 'officer',
    reason: 'Insufficient grounding', created_at: '2026-12-01T00:02:00Z',
  },
  {
    message_id: 'msg_verdict_1', session_id: 's1', type: 'verdict', author: 'reviewer-b',
    reason: 'Approved', created_at: '2026-12-01T00:03:00Z',
  },
];

const TASKS = [
  {
    task_id: 'task_queued_1', campaign_id: 's1', session_id: 's1', task_type: 'qec_schedule_rank',
    payload: { source: 'console' }, status: 'queued', attempt_count: 0, max_attempts: 3,
    priority: 10, created_at: '2026-12-01T00:00:00Z',
  },
  {
    task_id: 'task_leased_1', campaign_id: 's1', session_id: 's1', task_type: 'qec_schedule_rank',
    payload: {}, result: { ok: true }, status: 'leased', lease_owner: 'worker-1',
    attempt_count: 1, max_attempts: 3, priority: 5, created_at: '2026-12-01T00:00:00Z',
  },
  {
    task_id: 'task_done_1', campaign_id: 's1', session_id: 's1', task_type: 'qec_schedule_rank',
    payload: {}, status: 'completed', attempt_count: 1, max_attempts: 3,
    priority: 1, created_at: '2026-12-01T00:00:00Z',
  },
];

const QEC_RUNS = [
  {
    run_id: 'run-1', code_canonical_hash: 'hash-1', code_family: 'css', n: 18, k: 4, d_proved: 3,
    noise_model: 'si1000', decoder: 'exact_milp', p_physical: 0.003, rounds: 2, basis: 'z',
    scientific_outcome: 'ok',
  },
  {
    run_id: 'run-2', code_canonical_hash: 'hash-2', code_family: 'css', n: 18, k: 4, d_proved: 3,
    noise_model: 'si1000', decoder: 'bplsd', p_physical: 0, rounds: 0, basis: 'x',
    scientific_outcome: 'ok',
  },
  {
    run_id: 'run-3', code_canonical_hash: 'hash-3', n: 0, k: 0, scientific_outcome: 'degenerate_k0',
  },
];

function installFetch(options: {
  access?: typeof ACCESS;
  whoami?: { authenticated: boolean };
  messages?: typeof MESSAGES;
  tasks?: typeof TASKS;
  runs?: typeof QEC_RUNS;
  postError?: boolean;
} = {}) {
  const calls: Array<{ method: string; path: string; url: URL; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, url, body });
    if (url.pathname === '/api/access') return ok(options.access ?? ACCESS);
    if (url.pathname === '/api/auth/whoami') return ok(options.whoami ?? { authenticated: true });
    if (url.pathname === '/api/lab/board' && method === 'GET') return ok({ messages: options.messages ?? MESSAGES });
    if (url.pathname === '/api/lab/board' && method === 'POST') {
      if (options.postError) return bad(422, { message: 'objection requires evidence_artifact_ids' });
      return ok({
        message: {
          message_id: 'msg_posted_1234567890', type: String(body?.type ?? 'proposal'),
          author: 'proposer-a', trace_id: 'trace-posted-999', created_at: '2026-12-01T00:00:00Z',
        },
      });
    }
    if (url.pathname === '/api/lab/tasks' && method === 'GET') return ok({ tasks: options.tasks ?? TASKS });
    if (url.pathname === '/api/lab/tasks' && method === 'POST') {
      return ok({ task: { ...TASKS[0], task_id: 'task_enqueued_1' } });
    }
    if (url.pathname === '/api/lab/tasks/lease') {
      return ok({ ok: true, task: { ...TASKS[1], task_id: String(body?.task_id ?? 'task_leased_1') } });
    }
    if (url.pathname === '/api/lab/cycle') {
      return ok({ report: { cycle_id: 'cycle-1', proposals: 2, verdicts: 1 } });
    }
    if (url.pathname === '/api/qec/runs') return ok({ runs: options.runs ?? QEC_RUNS });
    return bad(404, { message: 'unavailable' });
  });
  return calls;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

function fieldByLabel(container: HTMLElement, label: string): HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null {
  const match = Array.from(container.querySelectorAll('label')).find((element) =>
    (element.textContent ?? '').trim().toLowerCase() === label.toLowerCase()
  );
  if (!match) return null;
  const id = match.getAttribute('for');
  return id ? (container.querySelector(`#${CSS.escape(id)}`) as HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement | null) : null;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('BlackboardLabView populated and filtered stream', () => {
  it('renders the envelope stream, task queue and type filters', async () => {
    installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Blackboard Stream (4)');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('PROPOSAL');
    expect(text).toContain('BLINDED PASS');
    expect(text).toContain('grounded artifacts: art-1, art-2');
    expect(text).toContain('Reason: Insufficient grounding');
    expect(text).toContain('Leased Lab Task Queue (3)');
    expect(text).toContain('worker-1');
    expect(text).toContain('1 / 3');
    expect(text).toContain('Approve proposal');
  });

  it('filters the stream by envelope type and refreshes', async () => {
    const calls = installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Blackboard Stream (4)');
    await userEvent.click(screen.container.querySelector('[role="tab"][aria-selected="false"]') as HTMLButtonElement);
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(calls.some((c) => c.url.pathname === '/api/lab/board' && c.url.searchParams.get('type') !== null)).toBe(true);
    await userEvent.click(buttonByText(screen.container, 'Refresh')!);
    await new Promise((resolve) => setTimeout(resolve, 10));
  });

  it('shows the multi-lab sign-in gate when the operator is not authenticated', async () => {
    installFetch({ access: { ...ACCESS, mode: 'multi_lab' }, whoami: { authenticated: false } });
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.querySelector('[data-testid="board-auth-notice"]')).toBeTruthy();
    expect(screen.container.textContent).toContain('Sign in to a Lab');
  });

  it('renders empty states for an empty blackboard and queue', async () => {
    installFetch({ messages: [], tasks: [] });
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No blackboard envelopes yet');
    expect(screen.container.textContent).toContain('No queued lab tasks');
  });
});

describe('BlackboardLabView composer', () => {
  it('rejects an invalid JSON body and posts a valid envelope', async () => {
    const calls = installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Post Typed Blackboard Envelope');
    const body = fieldByLabel(screen.container, 'Body (JSON)') as HTMLTextAreaElement;
    await userEvent.fill(body, '[]');
    await userEvent.click(buttonByText(screen.container, 'Post Envelope')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Envelope body must be a JSON object');
    await userEvent.fill(body, '{"note":"ok"}');
    await userEvent.click(buttonByText(screen.container, 'Post Envelope')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Posted proposal envelope');
    const posted = calls.find((c) => c.method === 'POST' && c.path === '/api/lab/board');
    expect(posted?.body).toMatchObject({ type: 'proposal', author: 'proposer-a', body: { domain: 'general', note: 'ok' } });
  });

  it('shows the blinded checkbox for a review envelope and a refusal error', async () => {
    installFetch({ postError: true });
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Envelope Type');
    await userEvent.selectOptions(fieldByLabel(screen.container, 'Envelope Type') as HTMLSelectElement, 'review');
    const checkbox = screen.container.querySelector('input[type="checkbox"]') as HTMLInputElement;
    expect(checkbox).toBeTruthy();
    await userEvent.click(checkbox);
    await userEvent.click(buttonByText(screen.container, 'Post Envelope')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('evidence_artifact_ids');
  });
});

describe('BlackboardLabView grounding and cycles', () => {
  it('asks for grounding evidence and records a verdict', async () => {
    const calls = installFetch({ runs: [] });
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Approve proposal');
    await userEvent.click(buttonByText(screen.container, 'Approve proposal')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Confirm Verdict');
    const confirm = buttonByText(screen.container, 'Confirm Verdict')!;
    expect(confirm.disabled).toBe(true);
    const evidence = screen.container.querySelector('input[placeholder*="grounding run_id"]') as HTMLInputElement;
    await userEvent.fill(evidence, 'run-42');
    await userEvent.click(buttonByText(screen.container, 'Confirm Verdict')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Recorded grounded approval verdict');
    expect(calls.some((c) => c.method === 'POST' && c.body?.type === 'verdict')).toBe(true);
  });

  it('prefills the latest settled QEC run as grounding evidence', async () => {
    installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Approve proposal');
    await userEvent.click(buttonByText(screen.container, 'Approve proposal')!);
    await expect.poll(() => {
      const evidence = screen.container.querySelector('input[placeholder*="grounding run_id"]') as HTMLInputElement | null;
      return evidence?.value === 'run-1';
    }).toBe(true);
    await userEvent.click(buttonByText(screen.container, 'Cancel')!);
  });

  it('runs a QEC coordinator cycle from two recorded runs', async () => {
    const calls = installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run Blinded Coordinator Cycle');
    await userEvent.click(buttonByText(screen.container, 'Run Blinded Coordinator Cycle')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('coordinator cycle completed');
    expect(screen.container.querySelector('[data-testid="lab-cycle-report"]')).toBeTruthy();
    const cycle = calls.find((c) => c.path === '/api/lab/cycle');
    expect((cycle?.body?.proposals as unknown[]).length).toBe(2);
  });

  it('refuses a QEC cycle with fewer than two canonical runs', async () => {
    installFetch({ runs: [{ run_id: 'run-1', code_canonical_hash: 'hash-1', code_family: 'bb', n: 18, k: 4, d_proved: 6, noise_model: 'si1000', decoder: 'bplsd', p_physical: 0.003, rounds: 2, basis: 'z', scientific_outcome: 'not-assessed' }] });
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Run Blinded Coordinator Cycle');
    await userEvent.click(buttonByText(screen.container, 'Run Blinded Coordinator Cycle')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Need at least 2 recorded QEC runs');
  });

  it('runs the chemistry proposal path', async () => {
    const calls = installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    await expect.poll(() => screen.container.querySelector('[aria-label="Cycle proposal domain"]')).toBeTruthy();
    await userEvent.selectOptions(screen.container.querySelector('[aria-label="Cycle proposal domain"]') as HTMLSelectElement, 'chemistry');
    await userEvent.click(buttonByText(screen.container, 'Run Blinded Coordinator Cycle')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Chemistry proposal ran through');
    const cycle = calls.find((c) => c.path === '/api/lab/cycle');
    expect((cycle?.body?.proposals as Array<Record<string, unknown>>)[0]?.spec).toMatchObject({ molecule: 'H2' });
  });

  it('enqueues a leased task and drives lease, heartbeat and completion', async () => {
    const calls = installFetch();
    const screen = await render(<BlackboardLabView sessionId="s1" />);
    const openWorkerControls = async () => {
      const summaries = Array.from(screen.container.querySelectorAll('summary')).filter((s) => (s.textContent ?? '').includes('Worker controls'));
      for (const summary of summaries) {
        const details = summary.parentElement as HTMLDetailsElement | null;
        if (details && !details.open) await userEvent.click(summary as HTMLElement);
      }
    };
    await expect.poll(() => screen.container.textContent ?? '').toContain('Enqueue Task');
    await userEvent.click(buttonByText(screen.container, 'Enqueue Task')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Enqueued leased task');
    await openWorkerControls();
    const lease = buttonByText(screen.container, 'Lease');
    expect(lease).toBeTruthy();
    await userEvent.click(lease!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Task lease succeeded');
    await openWorkerControls();
    await userEvent.click(buttonByText(screen.container, 'Heartbeat')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Task heartbeat succeeded');
    await openWorkerControls();
    await userEvent.click(buttonByText(screen.container, 'Complete')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Task complete succeeded');
    expect(calls.some((c) => c.body?.action === 'complete' && c.body?.status === 'completed')).toBe(true);
  });
});
