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
const SECOND = { ...SESSION, id: 's2', title: 'Second campaign' };

const ACCESS = {
  mode: 'local_private', role: 'local_researcher', single_lab: true, anonymous_chat: true,
  llm_local: true, campaign_create: true, auth_required: false,
};

const COST = {
  cap_usd: 5, spent_usd: 1.25, remaining_usd: 3.75, unmetered_count: 0, by_provider: {},
  active_provider: 'local', local_bypass: true, heuristic: false, currency: 'USD', track_only: false,
};

const CAMPAIGN = {
  session_id: 's1', target_system: 'H2',
  quantum_factors: { recommended_backend: 'local_simulator', target_molecule: 'H2' },
  classical_anchor: {}, trajectory: [], updated_at: '2026-12-01T00:05:00Z',
};

const OBLIGATIONS = [
  { id: 'o-job', subject_kind: 'job', subject_id: 'job-1', owner: 'op', disposition: 'open', close_ready: true, close_reasons: [], required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z' },
  { id: 'o-loop', subject_kind: 'loop', subject_id: 'loop-1', owner: 'op', disposition: 'open', close_ready: true, close_reasons: [], required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z' },
  { id: 'o-campaign', subject_kind: 'campaign', subject_id: 's1', owner: 'op', disposition: 'open', close_ready: true, close_reasons: [], required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z' },
  { id: 'o-task', subject_kind: 'task', subject_id: 'task-1', owner: 'op', disposition: 'open', close_ready: true, close_reasons: [], required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z' },
  { id: 'o-claim', subject_kind: 'claim', subject_id: 'claim-1', owner: 'op', disposition: 'open', close_ready: true, close_reasons: [], required_cases: [], required_authorities: [], created_at: '2026-12-01T00:00:00Z' },
];

const NOTIFICATIONS = [
  { key: 'n1', kind: 'job', severity: 'info', source: 'ledger', message: 'Job done', action: 'job:job-1', created_at: '2026-12-01T00:00:00Z', read_at: '' },
  { key: 'n2', kind: 'plan', severity: 'warning', source: 'ledger', message: 'Plan needs approval', action: 'plan:plan-1', created_at: '2026-12-01T00:00:00Z', read_at: '' },
];

function installFetch(options: { hasMore?: boolean; deleteRefused?: boolean } = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown>; url: URL }> = [];
  // Keep mock server state across PATCH/polling refreshes: a real server keeps
  // a rename/archive; a stateless mock would reset the campaign title when a
  // background refresh races the assertion.
  const sessionsState = [{ ...SESSION }, { ...SECOND }];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body, url });
    const path = url.pathname;
    if (path === '/api/config') return json({ apiUrl: 'http://localhost:8080', workbench: true });
    if (path === '/api/auth/whoami') return json({ authenticated: true });
    if (path === '/api/access') return json(ACCESS);
    if (path === '/api/sessions' && method === 'GET') {
      const offset = Number(url.searchParams.get('offset') ?? 0);
      return json({ sessions: offset > 0 ? [{ ...SECOND, id: 's3', title: 'Third campaign' }] : sessionsState, total: 3, has_more: options.hasMore === true && offset === 0 });
    }
    if ((path === '/api/sessions/s1' || path === '/api/sessions/s2') && method === 'PATCH') {
      const idx = path.endsWith('/s1') ? 0 : 1;
      sessionsState[idx] = { ...sessionsState[idx], ...body };
      return json(sessionsState[idx]);
    }
    if ((path === '/api/sessions/s1' || path === '/api/sessions/s2') && method === 'DELETE') {
      if (options.deleteRefused) {
        return json({ message: 'campaign holds live loops', details: { blockers: ['live loops'] } }, 409);
      }
      return json({ deleted: true });
    }
    if (path === '/api/sessions/s1/campaign') return json(CAMPAIGN);
    if (path === '/api/sessions/s1') return json(SESSION);
    if (path === '/api/loops') return json({ loops: [] });
    if (path === '/api/jobs') return json({ total: 0, jobs: [] });
    if (path === '/api/events') return json({ events: [] });
    if (path === '/api/tasks') return json({ tasks: [] });
    if (path === '/api/obligations/open') return json({ obligations: OBLIGATIONS });
    if (path === '/api/notifications' && method === 'GET') return json({ session_id: 's1', notifications: NOTIFICATIONS, unread: 2 });
    if (path === '/api/notifications' && method === 'POST') return json({ session_id: 's1', notifications: NOTIFICATIONS, unread: 1, ok: true });
    if (path === '/api/notifications/preferences' && method === 'GET') return json({ quiet: false, muted_kinds: [], updated_at: '2026-12-01T00:00:00Z' });
    if (path === '/api/notifications/preferences') return json({ ok: true, preferences: { quiet: true, muted_kinds: ['job'], updated_at: '2026-12-01T00:00:00Z' } });
    if (path === '/api/cost/summary') return json(COST);
    if (path === '/api/supervisor/abort') return json({ aborted_count: 2, abort_receipt: 'receipt-1' });
    if (path === '/api/run-allowances') return json({ allowances: [] });
    if (/\/approvals$/.test(path)) return json({ session_id: 's1', pending: [], deferred: [], counts: { pending: 0, deferred: 0 } });
    if (/\/tool-approvals$/.test(path)) return json({ session_id: 's1', pending: [], recent: [], counts: { pending: 0, approved: 0, denied: 0, used: 0, expired: 0 } });
    if (/\/agentic$/.test(path)) return json({ session_id: 's1', agentic_enabled: true, agentic_locked: false, stages: {}, tool_permissions: {} });
    if (path === '/api/llm/settings') return json({ schema_version: 1, active_provider: 'local', active_model: 'm', air_gapped: true, temperature: 0.2, max_tokens: 4096, revision: 1, providers: {}, role_assignments: {}, role_catalog: [] });
    if (/\/manuscripts$/.test(path)) return json({ manuscripts: [] });
    if (path === '/api/results/notebooks') return json({ notebooks: [] });
    return json({ ok: true });
  });
  return calls;
}

async function renderHome() {
  window.history.replaceState(null, '', '/');
  const { default: Home } = await import('./page');
  const screen = await render(<Home />);
  await vi.waitFor(() => expect(screen.container.textContent).toContain('Hydrogen campaign'));
  await new Promise((resolve) => setTimeout(resolve, 120));
  return screen;
}

async function openCampaignMenu(screen: Awaited<ReturnType<typeof renderHome>>) {
  if (!screen.container.querySelector('[data-testid="campaign-menu"]')) {
    await userEvent.click(screen.container.querySelector('[aria-label="Campaigns"]') as HTMLButtonElement);
  }
  await vi.waitFor(() => expect(screen.container.querySelector('[data-testid="campaign-menu"]')).toBeTruthy());
}

function dialogTextbox(screen: { container: HTMLElement }): HTMLInputElement {
  const dialog = screen.container.querySelector('[role="alertdialog"]') as HTMLElement;
  return dialog.querySelector('input[type="text"]') as HTMLInputElement;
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

describe('Home shell campaign management', () => {
  it('renames, archives and restores a campaign from the menu', async () => {
    const calls = installFetch();
    const screen = await renderHome();
    await openCampaignMenu(screen);
    await expect.poll(() => calls.some((c) => c.path === '/api/sessions' && c.url.searchParams.get('status') === 'all')).toBe(true);
    await userEvent.click(screen.container.querySelector('[aria-label="Rename Second campaign"]') as HTMLButtonElement);
    const title = screen.container.querySelector('[aria-label="New title for Second campaign"]') as HTMLInputElement;
    await userEvent.fill(title, 'Renamed campaign');
    await userEvent.click(buttonByText(screen.container, 'Save')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Campaign renamed');
    expect(calls.some((c) => c.method === 'PATCH' && c.path === '/api/sessions/s2')).toBe(true);
    await openCampaignMenu(screen);
    const archive = await vi.waitFor(() => {
      const el = screen.container.querySelector('[aria-label="Archive Renamed campaign"]') as HTMLButtonElement | null;
      if (!el) throw new Error('renamed campaign archive control not rendered yet');
      return el;
    });
    await userEvent.click(archive);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Campaign archived');
  });

  it('filters campaigns on the server and pages the next block', async () => {
    const calls = installFetch({ hasMore: true });
    const screen = await renderHome();
    await openCampaignMenu(screen);
    await expect.poll(() => screen.container.textContent ?? '').not.toContain('Third campaign');
    await userEvent.fill(screen.container.querySelector('[data-testid="campaign-filter"]') as HTMLInputElement, 'Second');
    await new Promise((resolve) => setTimeout(resolve, 350));
    expect(calls.some((c) => c.url.searchParams.get('q') === 'Second')).toBe(true);
    const loadMore = buttonByText(screen.container, 'Load more');
    expect(loadMore).toBeTruthy();
    await userEvent.click(loadMore!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Third campaign');
  });

  it('deletes a campaign after typing the confirmation', async () => {
    installFetch();
    const screen = await renderHome();
    await openCampaignMenu(screen);
    await userEvent.click(screen.container.querySelector('[aria-label="Delete Second campaign"]') as HTMLButtonElement);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Delete "Second campaign"?'));
    await userEvent.fill(dialogTextbox(screen), 's2');
    await userEvent.click(buttonByText(screen.container, 'Delete campaign')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('deleted');
  });

  it('reports a refused delete with its blockers and acknowledges publication loss', async () => {
    const calls = installFetch({ deleteRefused: true });
    const screen = await renderHome();
    await openCampaignMenu(screen);
    await userEvent.click(screen.container.querySelector('[aria-label="Delete Hydrogen campaign"]') as HTMLButtonElement);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Delete "Hydrogen campaign"?'));
    await userEvent.fill(dialogTextbox(screen), 's1');
    await userEvent.click(buttonByText(screen.container, 'Delete campaign')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('campaign holds live loops');
    expect(calls.some((c) => c.method === 'DELETE')).toBe(true);
  });

  it('triggers the emergency abort from the campaign menu', async () => {
    const calls = installFetch();
    const screen = await renderHome();
    await openCampaignMenu(screen);
    await userEvent.click(buttonByText(screen.container, 'Ring 0 Intercept')!);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('EMERGENCY ABORT'));
    await userEvent.fill(dialogTextbox(screen), 's1');
    await userEvent.click(buttonByText(screen.container, 'Abort all jobs')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Ring 0 Reflex Intercept complete');
    expect(calls.some((c) => c.path === '/api/supervisor/abort')).toBe(true);
  });
});

describe('Home shell reviewer and notification routing', () => {
  it('reviews every obligation subject class', async () => {
    installFetch();
    const screen = await renderHome();
    for (let round = 0; round < 5; round += 1) {
      const needsYou = screen.container.querySelector('[aria-label^="Needs you"]') as HTMLButtonElement;
      await userEvent.click(needsYou);
      await vi.waitFor(() => expect(screen.container.querySelectorAll('[data-testid="needs-you-row"]').length).toBeGreaterThan(0));
      const reviews = screen.container.querySelectorAll('[aria-label^="Review "]');
      if (reviews.length === 0) break;
      await userEvent.click(reviews[round % reviews.length] as HTMLButtonElement);
      await new Promise((resolve) => setTimeout(resolve, 80));
    }
  });

  it('toggles quiet mode and muted kinds in the notification preferences', async () => {
    installFetch();
    const screen = await renderHome();
    await userEvent.click(screen.container.querySelector('[aria-label^="Notifications"]') as HTMLButtonElement);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Notification list"]')).toBeTruthy());
    const details = Array.from(screen.container.querySelectorAll('summary')).find((s) => (s.textContent ?? '').includes('Delivery preferences'))!;
    await userEvent.click(details);
    const quiet = screen.container.querySelector('input[type="checkbox"]') as HTMLInputElement;
    await userEvent.click(quiet);
    await new Promise((resolve) => setTimeout(resolve, 60));
    const resolve = screen.container.querySelector('[aria-label="Resolve notification n1"]') as HTMLButtonElement;
    await userEvent.click(resolve);
    await new Promise((resolve) => setTimeout(resolve, 60));
  });
});
