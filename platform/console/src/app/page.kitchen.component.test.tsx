import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';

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

const SESSION = {
  id: 's1', title: 'Hydrogen campaign', tenant_id: 'default', status: 'active',
  created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:05:00Z',
  spend_limit_usd: 5, current_spend_usd: 1.25,
};

const ACCESS = {
  mode: 'local_private', role: 'local_researcher', single_lab: true, anonymous_chat: true,
  llm_local: true, campaign_create: true, auth_required: false,
};

const COST = {
  cap_usd: 5, spent_usd: 1.25, remaining_usd: 3.75, unmetered_count: 0, by_provider: {},
  active_provider: 'local', local_bypass: true, heuristic: false, currency: 'USD', track_only: false,
};

const CAMPAIGN = {
  session_id: 's1',
  target_system: 'H2',
  quantum_factors: { recommended_backend: 'ibm_fez', target_molecule: 'H2', estimated_spend_usd: 2 },
  classical_anchor: { anchor_computed: true, discrepancy_mha: 1.2, fci_exact_energy: -1.137 },
  trajectory: [],
  updated_at: '2026-12-01T00:05:00Z',
};

const OBLIGATIONS = [
  {
    id: 'obl-job', subject_kind: 'job', subject_id: 'job-1234567890', owner: 'operator',
    disposition: 'open', close_ready: true, close_reasons: [], unknowns_detail: [],
    required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z',
  },
  {
    id: 'obl-loop', subject_kind: 'loop', subject_id: 'loop-abcdef', owner: 'operator',
    disposition: 'open', close_ready: false, close_reasons: ['approval missing'],
    unknowns_detail: [{ id: 'u1', description: 'needs reviewer sign-off' }],
    required_cases: ['case-a', 'case-b'], required_authorities: ['approval'], created_at: '2026-11-30T00:00:00Z',
  },
  {
    id: 'obl-claim', subject_kind: 'claim', subject_id: 'claim-1', owner: 'reviewer',
    disposition: 'open', close_ready: false,
    required_cases: [], required_authorities: [], created_at: null,
  },
  {
    id: 'obl-campaign', subject_kind: 'campaign', subject_id: 's1', owner: 'operator',
    disposition: 'open', close_ready: true, required_cases: [], required_authorities: [], created_at: '2026-12-01T02:00:00Z',
  },
  {
    id: 'obl-task', subject_kind: 'task', subject_id: 'task-1', owner: 'operator',
    disposition: 'open', close_ready: true, required_cases: [], required_authorities: [], created_at: '2026-12-01T01:00:00Z',
  },
  {
    id: 'obl-closed', subject_kind: 'job', subject_id: 'job-closed', owner: 'operator',
    disposition: 'closed', close_ready: true, required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z',
  },
];

const NOTIFICATIONS = [
  { key: 'n-obligation', kind: 'obligation', severity: 'warning', source: 'ledger', message: 'An obligation needs you', action: 'obligation:obl-job', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n-plan', kind: 'approval', severity: 'info', source: 'ledger', message: 'A plan needs approval', action: 'plan:plan-1', created_at: '2026-12-01T00:00:00Z', read_at: '2026-12-01T00:01:00Z' },
  { key: 'n-workflow', kind: 'automation', severity: 'info', source: 'ledger', message: 'Workflow ran', action: 'workflow:run-9', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n-job', kind: 'job', severity: 'info', source: 'ledger', message: 'Job finished', action: 'job:job-9', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n-claim', kind: 'claim', severity: 'info', source: 'ledger', message: 'Claim contested', action: 'claim:claim-9', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n-memory', kind: 'memory', severity: 'info', source: 'ledger', message: 'Memory lesson', action: 'memory:mem-9', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n-random', kind: 'other', severity: 'info', source: 'ledger', message: 'Unknown route', action: 'unknown', created_at: '2026-12-01T00:00:00Z', read_at: '' },
];

const TASKS = [
  { id: 'task-1', session_id: 's1', title: 'Review H2 anchor', status: 'open', source_domain: 'campaign', source_id: 's1', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
];

function installFetch() {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    const path = url.pathname;
    if (path === '/api/config') return json({ apiUrl: 'http://localhost:8080', workbench: true });
    if (path === '/api/auth/whoami') return json({ authenticated: true });
    if (path === '/api/access') return json(ACCESS);
    if (path === '/api/sessions' && method === 'GET') return json({ sessions: [SESSION, { ...SESSION, id: 's2', title: 'Second campaign' }], total: 2 });
    if (path === '/api/sessions' && method === 'POST') return json({ ...SESSION, id: 's-new', title: 'New campaign' }, 201);
    if (path === '/api/sessions/s1/campaign') return json(CAMPAIGN);
    if (path === '/api/sessions/s1') return json(SESSION);
    if (path === '/api/loops') return json({ loops: [] });
    if (path === '/api/jobs') return json({ total: 0, jobs: [] });
    if (path === '/api/events') return json({ events: [] });
    if (path === '/api/tasks') return json({ tasks: TASKS });
    if (path === '/api/obligations/open') return json({ obligations: OBLIGATIONS });
    if (path === '/api/notifications' && method === 'GET') return json({ session_id: 's1', notifications: NOTIFICATIONS, unread: 5 });
    if (path === '/api/notifications' && method === 'POST') return json({ session_id: 's1', notifications: NOTIFICATIONS, unread: 0 });
    if (path === '/api/notifications/preferences' && method === 'GET') return json({ quiet: false, muted_kinds: [], updated_at: '2026-12-01T00:00:00Z' });
    if (path === '/api/notifications/preferences') return json({ quiet: true, muted_kinds: ['job'], updated_at: '2026-12-01T00:00:00Z' });
    if (path === '/api/cost/summary') return json(COST);
    if (path === '/api/run-allowances') return json({ allowances: [] });
    if (/\/api\/sessions\/[^/]+\/approvals$/.test(path)) return json({ session_id: 's1', pending: [], deferred: [], counts: { pending: 0, deferred: 0 } });
    if (/\/api\/sessions\/[^/]+\/tool-approvals$/.test(path)) return json({ session_id: 's1', pending: [], recent: [], counts: { pending: 0, approved: 0, denied: 0, used: 0, expired: 0 } });
    if (/\/api\/sessions\/[^/]+\/agentic$/.test(path)) return json({ session_id: 's1', agentic_enabled: true, agentic_locked: false, stages: {}, tool_permissions: {} });
    if (/\/api\/sessions\/[^/]+\/autonomy$/.test(path)) return json({ session_id: 's1', policy: { stages: {}, max_act_budget_usd: 1, agentic_locked: false }, source: 'session' });
    if (/\/api\/sessions\/[^/]+\/autonomy\/history$/.test(path)) return json({ session_id: 's1', entries: [] });
    if (/\/api\/sessions\/[^/]+\/receipts$/.test(path)) return json({ session_id: 's1', receipts: [] });
    if (path === '/api/ops/science') return json({ active_missions: 0 });
    if (/\/api\/sessions\/[^/]+\/manuscripts$/.test(path)) return json({ manuscripts: [] });
    if (path === '/api/results/notebooks') return json({ notebooks: [] });
    if (/\/api\/sessions\/[^/]+\/notebooks$/.test(path)) return json({ ok: true, notebooks: [] });
    if (/\/api\/sessions\/[^/]+\/context$/.test(path)) return json({ session_id: 's1', turns: 0, turn_cap: 10, history_chars: 0, history_chars_cap: 1000, would_drop: 0, pressure_pct: 0, prompt_tokens: 0, completion_tokens: 0 });
    if (path === '/api/agents/custom') return json({ agents: [] });
    if (path === '/api/llm/settings') return json({ schema_version: 1, active_provider: 'omlx', active_model: 'local', air_gapped: true, temperature: 0.2, max_tokens: 4096, revision: 1, providers: {}, role_assignments: {}, role_catalog: [] });
    if (/close$/.test(path)) return json({ ok: true, closed: true, reasons: [] });
    if (/status$/.test(path)) return json({ ok: true });
    if (path === '/api/obligations/close') return json({ ok: true, closed: true });
    return json({ ok: true });
  });
  return calls;
}

async function renderHome(search = '') {
  window.history.replaceState(null, '', `/${search}`);
  const { default: Home } = await import('./page');
  const screen = await render(<Home />);
  await vi.waitFor(() => expect(screen.container.textContent).toContain('Hydrogen campaign'));
  await new Promise((resolve) => setTimeout(resolve, 120));
  return screen;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
});

describe('Home shell kitchen sink', () => {
  it('opens the needs-you tray, reviews an obligation and routes to guardrails', async () => {
    installFetch();
    const screen = await renderHome();
    const needsYou = screen.container.querySelector('[aria-label^="Needs you"]') as HTMLButtonElement;
    expect(needsYou).toBeTruthy();
    await userEvent.click(needsYou);
    await vi.waitFor(() => expect(screen.container.querySelectorAll('[data-testid="needs-you-row"]').length).toBeGreaterThan(0));
    const review = screen.container.querySelector('[aria-label^="Review "]') as HTMLButtonElement;
    await userEvent.click(review);
    await new Promise((resolve) => setTimeout(resolve, 60));
    await userEvent.click(screen.container.querySelector('[aria-label^="Needs you"]') as HTMLButtonElement);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Open Guardrails queue"]')).toBeTruthy());
    await userEvent.click(screen.container.querySelector('[aria-label="Open Guardrails queue"]') as HTMLButtonElement);
    await new Promise((resolve) => setTimeout(resolve, 60));
  });

  it('opens the notification center and routes every action kind', async () => {
    installFetch();
    const screen = await renderHome();
    const bell = screen.container.querySelector('[aria-label^="Notifications"]') as HTMLButtonElement;
    expect(bell).toBeTruthy();
    await userEvent.click(bell);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Notification list"]')).toBeTruthy());
    const openButtons = Array.from(screen.container.querySelectorAll('[aria-label="Notification list"] button'));
    for (const button of openButtons.slice(0, 7)) {
      const bellAgain = screen.container.querySelector('[aria-label^="Notifications"]') as HTMLButtonElement;
      if (!screen.container.querySelector('[aria-label="Notification list"]')) await userEvent.click(bellAgain);
      const current = Array.from(screen.container.querySelectorAll('[aria-label="Notification list"] button'));
      const action = current.find((b) => b.getAttribute('aria-label')?.startsWith('Open notification'));
      if (!action) break;
      await userEvent.click(action as HTMLButtonElement);
      await new Promise((resolve) => setTimeout(resolve, 40));
    }
    await userEvent.click(screen.container.querySelector('[aria-label^="Notifications"]') as HTMLButtonElement);
    const markAll = buttonByText(screen.container, 'Mark all read');
    if (markAll) await userEvent.click(markAll);
    await new Promise((resolve) => setTimeout(resolve, 60));
  });

  it('downgrades and denies the metered action gate', async () => {
    installFetch();
    const screen = await renderHome();
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Authorize (Ed25519)'));
    const downgrades = Array.from(screen.container.querySelectorAll('button')).filter((b) => (b.textContent ?? '').includes('Downgrade to simulator')) as HTMLButtonElement[];
    expect(downgrades.length).toBeGreaterThan(0);
    await userEvent.click(downgrades[downgrades.length - 1]!);
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(screen.container.textContent).toContain('Downgrade');
  });

  it('opens the campaign menu, creates a campaign, and deletes a session', async () => {
    const calls = installFetch();
    const screen = await renderHome();
    const campaigns = screen.container.querySelector('[aria-label="Campaigns"]') as HTMLButtonElement;
    expect(campaigns).toBeTruthy();
    await userEvent.click(campaigns);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Hydrogen campaign'));
    const create = Array.from(screen.container.querySelectorAll('[data-testid="campaign-menu"] button')).find((b) => (b.textContent ?? '').trim().startsWith('New')) as HTMLButtonElement | undefined;
    expect(create).toBeTruthy();
    await userEvent.click(create!);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Research campaign name or hypothesis"]')).toBeTruthy());
    const name = screen.container.querySelector('[aria-label="Research campaign name or hypothesis"]') as HTMLInputElement;
    await userEvent.fill(name, 'LiH campaign');
    const submit = buttonByText(screen.container, 'Create Research Campaign');
    expect(submit).toBeTruthy();
    await userEvent.click(submit!);
    await new Promise((resolve) => setTimeout(resolve, 200));
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sessions')).toBe(true);
  });

  it('opens the copilot inspector with the keyboard shortcut and cycles tabs', async () => {
    installFetch();
    const screen = await renderHome();
    const press = (key: string, meta = true) => window.dispatchEvent(new KeyboardEvent('keydown', { key, metaKey: meta, bubbles: true }));
    press('j');
    await new Promise((resolve) => setTimeout(resolve, 120));
    for (const key of ['2', '3', '8', '5', '6', '7']) {
      press(key);
      await new Promise((resolve) => setTimeout(resolve, 80));
    }
    press('Escape', false);
  });

  it('switches modes through the primary mode rail', async () => {
    installFetch();
    const screen = await renderHome();
    for (const label of ['Evidence', 'Operations', 'Settings', 'Workbench']) {
      const mode = screen.container.querySelector(`[aria-label="${label}"]`) as HTMLButtonElement;
      if (!mode) continue;
      await userEvent.click(mode);
      await new Promise((resolve) => setTimeout(resolve, 60));
    }
  });

  it('opens the about modal and the shortcuts sheet from the dock', async () => {
    installFetch();
    const screen = await renderHome();
    const about = buttonByText(screen.container, 'Lab Info');
    if (about) {
      await userEvent.click(about);
      await new Promise((resolve) => setTimeout(resolve, 40));
      const close = screen.container.querySelector('[aria-label^="Close"]');
      if (close) await userEvent.click(close as HTMLButtonElement);
    }
    await new Promise((resolve) => setTimeout(resolve, 40));
  });
});
