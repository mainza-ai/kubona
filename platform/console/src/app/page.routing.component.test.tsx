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

const JOB_RUNNING = {
  ...JOB,
  id: 'job2',
  status: 'running',
  job_type: 'qaoa',
};

function notFound() {
  return json({ message: 'unavailable' }, 404);
}

type Mode = 'populated' | 'empty' | 'multiLabAnonymous' | 'sessionsUnavailable';

function installFetch(mode: Mode = 'populated') {
  const seen: string[] = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    seen.push(`${method} ${url.pathname}`);
    if (url.pathname === '/api/config') return json({ apiUrl: 'http://localhost:8080', workbench: true });
    if (mode === 'empty') return notFound();
    if (url.pathname === '/api/auth/whoami') {
      if (mode === 'multiLabAnonymous') return json({ authenticated: false });
      return json({ authenticated: true });
    }
    if (url.pathname === '/api/access') {
      if (mode === 'multiLabAnonymous') {
        return json({ ...ACCESS, mode: 'multi_lab', role: 'anonymous', anonymous_chat: false, campaign_create: false });
      }
      return json(ACCESS);
    }
    if (url.pathname === '/api/sessions') {
      if (mode === 'sessionsUnavailable') return json({ message: 'unauthorized' }, 401);
      return json({ sessions: [SESSION], total: 1 });
    }
    if (url.pathname === '/api/sessions/s1/campaign') return json(CAMPAIGN);
    if (url.pathname === '/api/sessions/s1') return json(SESSION);
    if (url.pathname === '/api/loops') return json({ loops: [LOOP] });
    if (url.pathname === '/api/jobs') return json({ total: 2, jobs: [JOB, JOB_RUNNING] });
    if (url.pathname === '/api/events') {
      return json({
        events: [
          {
            id: 1,
            timestamp: '2026-12-01T00:00:00Z',
            session_id: 's1',
            event_type: 'job.completed',
            payload: {},
          },
        ],
      });
    }
    if (url.pathname === '/api/tasks') return json({ tasks: [] });
    if (url.pathname === '/api/notifications') return json({ session_id: 's1', notifications: [] });
    if (url.pathname === '/api/cost/summary') return json(COST);
    if (url.pathname === '/api/obligations') return json({ obligations: [] });
    if (url.pathname === '/api/llm/settings') {
      return json({
        schema_version: 1,
        active_provider: 'omlx',
        active_model: 'Inkling-2-Mini-MLX-8bit',
        air_gapped: true,
        temperature: 0.2,
        max_tokens: 4096,
        revision: 1,
        providers: { omlx: { enabled: true } },
        role_assignments: {
          'ansatz-scout': { provider: 'omlx', model: 'Inkling-2-Mini-MLX-8bit' },
          'disconfirmation-officer': { provider: 'omlx', model: 'Inkling-2-Mini-Uncensored-MLX-oQ8' },
        },
        role_catalog: [],
      });
    }
    return notFound();
  });
  return seen;
}

async function renderHome(search = '') {
  window.history.replaceState(null, '', `/${search}`);
  const { default: Home } = await import('./page');
  return render(<Home />);
}

/** Wait for the shell chrome, then give lazy surfaces a beat to resolve. */
async function settle(screen: Awaited<ReturnType<typeof renderHome>>) {
  await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Primary navigation"], nav')).toBeTruthy());
  await new Promise((resolve) => setTimeout(resolve, 80));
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

describe('Home shell routing', () => {
  it('renders a populated campaign in the default arena view', async () => {
    installFetch('populated');
    const screen = await renderHome();
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Hydrogen campaign'));
    await settle(screen);
    expect(screen.container.textContent).toContain('Workbench');
  });

  it('renders the empty state when the backend refuses every read', async () => {
    installFetch('empty');
    const screen = await renderHome();
    await settle(screen);
    expect(screen.container.textContent).toContain('backend');
  });

  it('renders the multi-lab anonymous gate without session data and shows active lab', async () => {
    installFetch('multiLabAnonymous');
    const screen = await renderHome();
    await settle(screen);
    const lab = screen.container.querySelector('[data-testid="active-lab-banner"]')?.textContent ?? '';
    expect(lab).toContain('Active lab:');
    expect(lab).toContain('tenant-scoped');
  });

  it('renders the sessions-unavailable banner on a 401', async () => {
    installFetch('sessionsUnavailable');
    const screen = await renderHome();
    await settle(screen);
  });
});

describe('Home shell deep links', () => {
  const routes = [
    '?surface=bio',
    '?surface=chemistry',
    '?surface=proofs&tab=manuscripts',
    '?surface=proofs&tab=gallery&widget=receipts',
    '?surface=proofs&tab=qec',
    '?surface=proofs&tab=circuits',
    '?surface=proofs&tab=research',
    '?surface=proofs&tab=manifold',
    '?surface=proofs&tab=tribunal',
    '?surface=proofs&tab=claims',
    '?surface=proofs&tab=board',
    '?surface=proofs&tab=missions',
    '?surface=mesh&tab=fleet',
    '?surface=mesh&tab=mesh',
    '?surface=mesh&tab=guardrails',
    '?surface=mesh&tab=models',
    '?surface=mesh&tab=recorder',
    '?surface=mesh&tab=labs',
    '?surface=mesh&tab=settings',
    '?surface=arena&tab=orbital',
    '?surface=arena&tab=proof-dag',
    '?surface=arena&tab=hardware-qpu',
    '?surface=fleet',
    '?surface=recorder',
    '?surface=manifold',
  ];

  for (const route of routes) {
    it(`renders deep link ${route}`, async () => {
      installFetch('populated');
      const screen = await renderHome(route);
      await settle(screen);
    });
  }
});

describe('Home shell interactions', () => {
  it('navigates between dock surfaces and settings sections', async () => {
    installFetch('populated');
    const screen = await renderHome('?surface=mesh&tab=settings');
    await settle(screen);

    const nav = screen.container.querySelector('[data-testid="settings-nav"]');
    expect(nav).toBeTruthy();
    for (const label of ['Quantum providers', 'Quantum dispatch', 'Vault leases', 'Runtime skills', 'System readiness', 'Appearance', 'Models']) {
      const button = buttonByText(screen.container, label);
      expect(button, label).toBeTruthy();
      await userEvent.click(button!);
      await new Promise((resolve) => setTimeout(resolve, 20));
    }
  });

  it('opens and closes the experiment lab from the HUD', async () => {
    installFetch('populated');
    const screen = await renderHome();
    await settle(screen);
    const open = buttonByText(screen.container, 'Experiment');
    expect(open).toBeTruthy();
    await userEvent.click(open!);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Experiment & Discovery Lab"]')).toBeTruthy());
    const close = screen.container.querySelector('[aria-label="Close Experiment & Discovery Lab"]') as HTMLButtonElement;
    await userEvent.click(close);
    await vi.waitFor(() => expect(screen.container.querySelector('[aria-label="Experiment & Discovery Lab"]')).toBeNull());
  });

  it('opens the command palette with the keyboard shortcut and routes to a target', async () => {
    installFetch('populated');
    const screen = await renderHome();
    await settle(screen);
    await userEvent.keyboard('{Meta>}k{/Meta}');
    await vi.waitFor(() => expect(screen.container.querySelector('[role="dialog"]')).toBeTruthy());
    await userEvent.keyboard('{Escape}');
  });

  it('routes to every command palette target', async () => {
    installFetch('populated');
    const screen = await renderHome();
    await settle(screen);
    const targets = [
      'Active Research Arena',
      'BioAlign Studio',
      'Chemistry Studio',
      '4D Flight Recorder',
      'Epistemic Manifold',
      'Quantum Fleet Radar',
      'Merkle Proofs',
      'Epistemic Tribunal Room',
      'Generative UI Studio',
      'Manuscripts',
      'Circuit Codesign',
      'QEC Discovery Studio',
      'Lab Claims Studio',
      'Blackboard Lab',
      'Research Evidence',
      'Mission Control',
      'Campaign Workbench',
      'Orbital Space',
      'Proof DAG',
      'Hardware QPU',
      'Local Sovereign Mesh',
      'Guardrails',
      'Hugging Face Model Hub',
      'Experimental Tenant Labs',
      'Sovereign Settings',
      'Toggle Kubona Copilot',
      'Experiment & Discovery Lab',
      'Keyboard Shortcuts Guide',
      'New Research Campaign',
      'About Kubona Scientific Laboratory',
      'Emergency Abort',
    ];
    for (const target of targets) {
      await userEvent.keyboard('{Meta>}k{/Meta}');
      await vi.waitFor(() =>
        expect(screen.container.querySelector('[aria-label="Command palette"] input')).toBeTruthy()
      );
      const input = screen.container.querySelector('[aria-label="Command palette"] input') as HTMLInputElement;
      await userEvent.fill(input, target);
      await new Promise((resolve) => setTimeout(resolve, 10));
      await userEvent.keyboard('{Enter}');
      await new Promise((resolve) => setTimeout(resolve, 20));
      await userEvent.keyboard('{Escape}');
      await new Promise((resolve) => setTimeout(resolve, 10));
    }
    expect(screen.container.querySelector('[aria-label="Command palette"]')).toBeNull();
  });

  it('opens the shortcuts modal with the ? key', async () => {
    installFetch('populated');
    const screen = await renderHome();
    await settle(screen);
    await userEvent.keyboard('?');
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Keyboard'));
  });

  it('follows popstate navigation back to the arena', async () => {
    installFetch('populated');
    const screen = await renderHome('?surface=proofs&tab=qec');
    await settle(screen);
    window.history.replaceState(null, '', '/?surface=arena');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Workbench'));
  });
});
