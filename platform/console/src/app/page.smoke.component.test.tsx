import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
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
  id: 's1',
  title: 'Hydrogen campaign',
  tenant_id: 'default',
  status: 'active',
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:05:00Z',
  spend_limit_usd: 5,
  current_spend_usd: 1.25,
};

const ACCESS = {
  mode: 'local_private',
  role: 'local_researcher',
  single_lab: true,
  anonymous_chat: true,
  llm_local: true,
  campaign_create: true,
  auth_required: false,
};

const COST = {
  cap_usd: 5,
  spent_usd: 1.25,
  remaining_usd: 3.75,
  unmetered_count: 0,
  by_provider: { local: 0 },
  active_provider: 'local',
  local_bypass: true,
  heuristic: false,
  currency: 'USD',
  track_only: false,
};

const CAMPAIGN = {
  session_id: 's1',
  quantum_factors: { recommended_backend: 'simulator' },
  classical_anchor: {},
  trajectory: [],
  updated_at: '2026-12-01T00:05:00Z',
};

const LOOP = {
  id: 'lp1',
  session_id: 's1',
  status: 'running',
  step_count: 1,
  max_steps: 5,
};

const JOB = {
  id: 'job1',
  session_id: 's1',
  status: 'completed',
  job_type: 'vqe',
  params_json: {},
  result_json: {},
  created_at: '2026-12-01T00:00:00Z',
};

type Handler = (url: URL, init?: RequestInit) => ReturnType<typeof json> | undefined;

function makeRouter(overrides: Handler = () => undefined) {
  const seen: string[] = [];
  const router = async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    seen.push(`${(init?.method ?? 'GET').toUpperCase()} ${url.pathname}`);
    const special = overrides(url, init);
    if (special) return special;
    if (url.pathname === '/api/config') return json({ apiUrl: 'http://localhost:8080', workbench: true });
    if (url.pathname === '/api/auth/whoami') return json({ authenticated: true, authenticated_at: '2026-12-01T00:00:00Z' });
    if (url.pathname === '/api/access') return json(ACCESS);
    if (url.pathname === '/api/sessions') return json({ sessions: [SESSION], total: 1 });
    if (url.pathname === '/api/sessions/s1') return json(SESSION);
    if (url.pathname === '/api/sessions/s1/campaign') return json(CAMPAIGN);
    if (url.pathname === '/api/loops') return json({ loops: [LOOP] });
    if (url.pathname === '/api/jobs') return json({ total: 1, jobs: [JOB] });
    if (url.pathname === '/api/events') return json({ events: [] });
    if (url.pathname === '/api/tasks') return json({ tasks: [] });
    if (url.pathname === '/api/notifications') return json({ session_id: 's1', notifications: [] });
    if (url.pathname === '/api/cost/summary') return json(COST);
    if (url.pathname === '/api/obligations') return json({ obligations: [] });
    return json({ ok: true });
  };
  vi.stubGlobal('fetch', router);
  return seen;
}

async function renderHome(search = '') {
  window.history.replaceState(null, '', `/${search}`);
  const { default: Home } = await import('./page');
  return render(<Home />);
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState(null, '', '/');
});

describe('Home shell', () => {
  it('renders a populated campaign shell', async () => {
    const seen = makeRouter();
    const screen = await renderHome();
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Hydrogen campaign'));
    console.error('SEEN', [...new Set(seen)].join('\n'));
  });
});
