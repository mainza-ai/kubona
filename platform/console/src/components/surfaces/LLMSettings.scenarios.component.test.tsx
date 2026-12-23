import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { LLMSettings } from './LLMSettings';
import { setAuthPhase } from '@/domain/auth-state';
import { hasOperatorBearer, setRuntimeOperatorBearer } from '@/lib/api';

const ROLES = [
  'copilot', 'codesign', 'ansatz-scout', 'disconfirmation-officer', 'device-auditor',
  'epistemic-scribe', 'coder', 'critic', 'supervisor',
];

const SETTINGS = {
  active_provider: 'omlx',
  active_model: 'local-model',
  air_gapped: true,
  temperature: 0.2,
  max_tokens: 4096,
  disable_dsml_fallback: false,
  revision: 3,
  providers: {
    omlx: { type: 'omlx', name: 'oMLX', base_url: 'http://127.0.0.1:8787/v1', default_model: 'local-model', enabled: true, is_local: true, timeout_sec: 30 },
    nvidia: { type: 'nvidia', name: 'NVIDIA NIM', base_url: 'https://integrate.api.nvidia.com/v1', default_model: 'fleet-model', enabled: true, is_local: false, timeout_sec: 120, has_key: true, secret_source: 'sealed_db' },
  },
  role_assignments: Object.fromEntries(ROLES.map((role) => [role, {
    role,
    provider: role === 'copilot' ? 'nvidia' : 'omlx',
    model: role === 'copilot' ? 'fleet-model' : 'local-model',
    fallback: role === 'copilot' ? [{ provider: 'omlx', model: 'local-model' }] : [],
    temperature: role === 'copilot' ? 0.3 : 0.2,
  }])),
  role_catalog: [],
};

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

function installFetch(
  onSave?: () => ReturnType<typeof json>,
  writeAllowed: boolean | ((bearer: string | null) => boolean) = true,
  extras?: { evalStart?: Record<string, unknown>; evalGet?: Record<string, unknown>; capabilities?: Record<string, unknown> },
) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown>; auth?: string }> = [];
  let evalCancelled = false;
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    const authorization = new Headers(init?.headers ?? {}).get('Authorization') || '';
    const bearer = authorization.startsWith('Bearer ') ? authorization.slice(7) : null;
    calls.push({ method, path: url.pathname, body, auth: authorization });
    if (url.pathname === '/api/access') {
      const allowed = typeof writeAllowed === 'function' ? writeAllowed(bearer) : writeAllowed;
      return json({
        mode: 'multi_lab', role: 'operator', single_lab: false, single_lab_declared: true,
        single_lab_mismatch: false, anonymous_chat: false, llm_local: false,
        llm_active_provider: 'nvidia', llm_active_local: false, cloud_llm_enabled: true,
        campaign_create: false, auth_required: true, settings_write_allowed: allowed,
      });
    }
    if (url.pathname === '/api/llm/settings' && method === 'GET') return json(SETTINGS);
    if (url.pathname === '/api/llm/settings' && method === 'POST') return onSave ? onSave() : json({ ...SETTINGS, revision: 4 });
    if (url.pathname === '/api/llm/models') {
      return json({ models: [{ id: url.searchParams.get('provider') === 'nvidia' ? 'fleet-model' : 'local-model', provider: url.searchParams.get('provider') ?? 'omlx', priced: true, max_output_tokens: 8192 }] });
    }
    if (url.pathname === '/api/cost/summary') {
      return json({ spent_usd: 0, cap_usd: 0, remaining_usd: 0, active_provider: 'omlx', currency: 'USD', unlimited: true, local_bypass: true, unmetered_count: 0, by_provider: {}, by_model: {} });
    }
    if (url.pathname === '/api/evals/llm/bootstrap') {
      const running = {
        run_id: 'evalboot_1', role: 'copilot', provider: 'omlx', model: 'local-model', status: 'running',
        total: 10, completed: 0, completed_fixtures: [], current_fixture: 'fixture-a', calls: 0, spent_usd: 0,
        max_tokens: 512, timeout_s: 120, budget_usd: 0, reasoning_effort: '', structured_output: false,
        started_at: '2026-12-23T00:00:00Z', finished_at: '', error: '', resumable: true,
      };
      const run = { ...running, ...(extras?.evalStart ?? {}) } as Record<string, unknown>;
      if (method === 'POST') return json({ ok: true, run });
      if (method === 'DELETE') {
        evalCancelled = true;
        return json({ ok: true, active: false, run: { ...run, status: 'cancelling', error: 'cancelled by operator' } });
      }
      if (evalCancelled) {
        return json({ ok: true, active: false, run: { ...run, status: 'cancelled', error: 'cancelled by operator', resumable: true } });
      }
      return json({ ok: true, active: false, run: extras?.evalGet ?? {
        ...run, status: 'completed', completed: 10, completed_fixtures: ['fixture-a'], current_fixture: '',
        calls: 10, finished_at: '2026-12-23T00:00:05Z', resumable: false,
        report: { role: 'copilot', provider: 'omlx', model: 'local-model', fixtures_sha256: 'abcdef1234567890', evaluated_at: '2026-12-23T00:00:05Z', total: 10, unscored: 2, brier: 0.12, ece: 0.04, labels: ['supported', 'refuted', 'unverified'] },
      } });
    }
    if (url.pathname === '/api/capabilities') {
      return json(extras?.capabilities ?? {
        catalog_digest: 'digest', harnesses: [], budget: {}, flags: {},
        dependency_graph: {
          schema: 'kubona.dependency-readiness/v1', generated_at: '2026-12-23T00:00:00Z',
          probe_policy: 'server-local only',
          nodes: [
            { id: 'bridge', kind: 'transport', available: true, status: 'available', detail: 'bridge connected', remediation: '' },
            { id: 'literature', kind: 'sidecar', available: false, status: 'unavailable', detail: 'disabled', remediation: 'Enable sidecar' },
          ],
          capabilities: [
            { id: 'guided_experiments', label: 'Guided experiment execution', available: true, status: 'available', requires: ['bridge'], missing: [], remediation: [] },
            { id: 'literature_search', label: 'Literature grounding/search', available: false, status: 'unavailable', requires: ['literature'], missing: ['literature'], remediation: ['Enable sidecar'] },
          ],
        },
      });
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

afterEach(() => {
  setRuntimeOperatorBearer(null);
  vi.unstubAllGlobals();
});

describe('LLMSettings role configuration sweep', () => {
  it('configures sampling, fallbacks and saves for every runtime role', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch();
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Interactive Assistant');
    for (const role of ROLES) {
      const toggle = screen.container.querySelector(`[aria-label="Configure ${role} sampling and fallbacks"]`) as HTMLButtonElement;
      if (toggle) await userEvent.click(toggle);
      await new Promise((resolve) => setTimeout(resolve, 20));
      const provider = screen.container.querySelector(`[aria-label="${role} provider"]`) as HTMLSelectElement | null;
      if (provider instanceof HTMLSelectElement && provider.options.length > 0) await userEvent.selectOptions(provider, provider.options[provider.options.length - 1].value);
      const model = screen.container.querySelector(`[aria-label="${role} model"]`) as HTMLSelectElement | null;
      if (model instanceof HTMLSelectElement && model.options.length > 0) await userEvent.selectOptions(model, model.options[model.options.length - 1].value);
      for (const aria of [`${role} temperature`, `${role} top_p`, `${role} seed`, `${role} max tokens`]) {
        const input = screen.container.querySelector(`[aria-label="${aria}"]`) as HTMLInputElement | null;
        if (input) await userEvent.fill(input, '0.5');
      }
      const effort = screen.container.querySelector(`[aria-label="${role} reasoning effort"]`) as HTMLSelectElement | null;
      if (effort instanceof HTMLSelectElement && effort.options.length > 0) await userEvent.selectOptions(effort, effort.options[effort.options.length - 1].value);
      const add = buttonByText(screen.container, 'Add fallback');
      if (add) {
        await userEvent.click(add);
        await new Promise((resolve) => setTimeout(resolve, 20));
        const fbProvider = screen.container.querySelector(`[aria-label="${role} fallback 2 provider"]`) as HTMLSelectElement | null;
        if (fbProvider instanceof HTMLSelectElement && fbProvider.options.length > 0) await userEvent.selectOptions(fbProvider, fbProvider.options[fbProvider.options.length - 1].value);
        const up = screen.container.querySelector(`[aria-label="Move ${role} fallback 2 up"]`) as HTMLButtonElement | null;
        if (up) await userEvent.click(up);
        const down = screen.container.querySelector(`[aria-label="Move ${role} fallback 1 down"]`) as HTMLButtonElement | null;
        if (down) await userEvent.click(down);
        const remove = screen.container.querySelector(`[aria-label="${role} fallback 2 remove"], [aria-label="Remove ${role} fallback 2"], [aria-label="Remove ${role} fallback 1"]`) as HTMLButtonElement | null;
        if (remove) await userEvent.click(remove);
      }
    }
    await userEvent.click(buttonByText(screen.container, 'Save Settings')!);
    await expect.poll(() => screen.container.textContent ?? '').toMatch(/persisted successfully|refused|changed since/);
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/llm/settings')).toBe(true);
  }, 60000);

  it('toggles the DSML kill switch and saves the acknowledged state', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch();
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('DSML fallback');
    await userEvent.click(buttonByText(screen.container, 'DSML fallback')!);
    await userEvent.click(buttonByText(screen.container, 'Save Settings')!);
    await expect.poll(() => calls.some((c) => c.method === 'POST')).toBe(true);
  });

  it('reports a save refusal verbatim', async () => {
    setAuthPhase('authenticated');
    installFetch(() => json({ message: 'settings changed since this page was loaded' }, 409));
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Save Settings');
    await userEvent.click(buttonByText(screen.container, 'Save Settings')!);
    await expect.poll(() => screen.container.textContent ?? '').toMatch(/refused|changed since/);
  });

  it('keeps multi-lab lab sessions read-only with truthful remediation and disabled Save', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch(undefined, false);
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('LLM settings are read-only in this session');
    const save = buttonByText(screen.container, 'Save Settings') as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/llm/settings')).toBe(false);
  });

  it('warns when another tab is editing global LLM settings', async () => {
    setAuthPhase('authenticated');
    installFetch();
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Sovereign Intelligence Configuration');
    const other = new BroadcastChannel('kubona-llm-settings-edit');
    other.postMessage({ type: 'editing', tabId: 'other-tab' });
    await expect.poll(() => screen.container.querySelector('[data-testid="llm-peer-editing"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Another tab is editing LLM settings');
    other.close();
  });

  it('accepts a verified operator bearer in memory only, sends it on writes, and clears on unmount', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch(undefined, (bearer) => bearer === 'op-memory-token');
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('LLM settings are read-only in this session');
    const input = screen.getByLabelText('Operator bearer').element() as HTMLInputElement;
    await userEvent.fill(input, 'op-memory-token');
    await userEvent.click(screen.getByRole('button', { name: 'Use operator bearer' }).element() as HTMLButtonElement);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Operator bearer active in memory');
    expect(calls.some((c) => c.method === 'GET' && c.path === '/api/access' && c.auth === 'Bearer op-memory-token')).toBe(true);
    expect(hasOperatorBearer()).toBe(true);
    for (let i = 0; i < window.localStorage.length; i += 1) {
      const key = window.localStorage.key(i);
      expect(key ? window.localStorage.getItem(key) ?? '' : '').not.toContain('op-memory-token');
    }
    for (let i = 0; i < window.sessionStorage.length; i += 1) {
      const key = window.sessionStorage.key(i);
      expect(key ? window.sessionStorage.getItem(key) ?? '' : '').not.toContain('op-memory-token');
    }
    const save = buttonByText(screen.container, 'Save Settings') as HTMLButtonElement;
    expect(save.disabled).toBe(false);
    await userEvent.click(save);
    await expect.poll(() => calls.some((c) => c.method === 'POST' && c.path === '/api/llm/settings' && c.auth === 'Bearer op-memory-token'), { timeout: 5000 }).toBe(true);
    await expect.poll(() => screen.container.textContent ?? '').toMatch(/persisted successfully/i);
    await screen.unmount();
    expect(hasOperatorBearer()).toBe(false);
  });

  it('refuses an operator bearer the backend does not accept and keeps Save disabled', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch(undefined, () => false);
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('LLM settings are read-only in this session');
    const input = screen.getByLabelText('Operator bearer').element() as HTMLInputElement;
    await userEvent.fill(input, 'wrong-token');
    await userEvent.click(screen.getByRole('button', { name: 'Use operator bearer' }).element() as HTMLButtonElement);
    await expect.poll(() => screen.container.querySelector('[data-testid="operator-bearer-error"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Operator bearer refused');
    expect(hasOperatorBearer()).toBe(false);
    const save = buttonByText(screen.container, 'Save Settings') as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    await screen.unmount();
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/llm/settings')).toBe(false);
  });

  it('shows provider max output guidance and applies the provider max token cap', async () => {
    setAuthPhase('authenticated');
    installFetch();
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Provider max output: 8192 tokens');
    expect(screen.container.querySelector('[data-testid="llm-max-tokens-guidance"]')?.textContent ?? '').toContain('active max_tokens cap: 4096 tokens');
    await userEvent.click(buttonByText(screen.container, 'Use provider max (8192)')!);
    expect((screen.container.querySelector('#llm-max-tokens') as HTMLInputElement).value).toBe('8192');
  });

  it('starts a confirmed bounded eval and polls progress to a persisted report', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch(undefined, true, {
      evalGet: {
        run_id: 'evalboot_1', role: 'copilot', provider: 'omlx', model: 'local-model', status: 'completed',
        total: 10, completed: 10, completed_fixtures: ['fixture-a'], current_fixture: '', calls: 10, spent_usd: 0.000001,
        max_tokens: 512, timeout_s: 120, budget_usd: 0, started_at: '2026-12-23T00:00:00Z', finished_at: '2026-12-23T00:00:05Z',
        error: '', resumable: false,
        report: { role: 'copilot', provider: 'omlx', model: 'local-model', fixtures_sha256: 'abcdef1234567890', evaluated_at: '2026-12-23T00:00:05Z', total: 10, unscored: 2, brier: 0.12, ece: 0.04, labels: ['supported', 'refuted', 'unverified'] },
      },
    });
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Bounded decision evaluation');
    const confirm = screen.container.querySelector('input[aria-label="Confirm bounded decision evaluation"]') as HTMLInputElement;
    expect(buttonByText(screen.container, 'Start bounded eval')!.disabled).toBe(true);
    await userEvent.click(confirm);
    await userEvent.click(buttonByText(screen.container, 'Start bounded eval')!);
    await expect.poll(() => calls.some((c) => c.path === '/api/evals/llm/bootstrap' && c.method === 'POST'), { timeout: 5000 }).toBe(true);
    const startCall = calls.find((c) => c.path === '/api/evals/llm/bootstrap' && c.method === 'POST');
    expect(startCall?.body).toMatchObject({ role: 'copilot', provider: 'omlx', model: 'local-model', max_tokens: 512, timeout_s: 120, budget_usd: 0, confirm: true });
    await expect.poll(() => screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('status running');
    await expect.poll(() => screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Brier 0.1200');
    expect(screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '').toContain('ECE 0.0400');
  }, 15000);

  it('shows machine-readable dependency readiness with unavailable remediation', async () => {
    setAuthPhase('authenticated');
    installFetch();
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Dependency readiness');
    await userEvent.click(buttonByText(screen.container, 'Check dependency readiness')!);
    await expect.poll(() => screen.container.querySelector('[data-testid="dependency-readiness-graph"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Guided experiment execution');
    const graph = screen.container.querySelector('[data-testid="dependency-readiness-graph"]')?.textContent ?? '';
    expect(graph).toContain('missing literature');
    expect(graph).toContain('Enable sidecar');
    expect(graph).toContain('Dependency nodes (2)');
  });

  it('cancels a running bounded eval and reports cancelling then cancelled with retained checkpoint', async () => {
    setAuthPhase('authenticated');
    const calls = installFetch(undefined, true, {
      evalStart: { run_id: 'evalboot_cancel', status: 'running', resumable: true },
    });
    const screen = await render(<LLMSettings />);
    await expect.poll(() => screen.container.textContent ?? '', { timeout: 5000 }).toContain('Bounded decision evaluation');
    const confirm = screen.container.querySelector('input[aria-label="Confirm bounded decision evaluation"]') as HTMLInputElement;
    const start = buttonByText(screen.container, 'Start bounded eval')!;
    expect(start.disabled).toBe(true);
    await userEvent.click(confirm);
    await userEvent.click(start);
    await expect.poll(() => calls.some((c) => c.method === 'POST' && c.path === '/api/evals/llm/bootstrap'), { timeout: 5000 }).toBe(true);
    const cancel = Array.from(screen.container.querySelectorAll('button')).find((b) => /Cancel eval/.test(b.textContent ?? '')) as HTMLButtonElement;
    expect(cancel).toBeTruthy();
    await userEvent.click(cancel);
    await expect.poll(() => calls.some((c) => c.method === 'DELETE' && c.path === '/api/evals/llm/bootstrap'), { timeout: 5000 }).toBe(true);
    await expect.poll(() => screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('status cancelling');
    await expect.poll(() => screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('status cancelled');
    const status = screen.container.querySelector('[data-testid="llm-eval-bootstrap-status"]')?.textContent ?? '';
    expect(status).toContain('Checkpoint retained');
    expect(status).toContain('cancelled by operator');
  });
});
