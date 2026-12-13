import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { WorkflowPanel } from './WorkflowPanel';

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

const PLAN_OK = {
  ok: true, dry_run: true, workflow_id: 'wf-1', steps: [], unresolved_references: [], compensations_planned: [],
};

function installFetch(options: {
  plan?: ReturnType<typeof json> | 'throw';
  approve?: ReturnType<typeof json> | 'throw';
  run?: ReturnType<typeof json> | 'throw';
  events?: unknown[];
  capabilities?: unknown;
} = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (url.pathname === '/api/capabilities') {
      return json(options.capabilities ?? { tools: ['run_vqe', { name: 'run_qaoa' }, { bad: true }, ''], mcp_tools: ['extra_tool'] });
    }
    if (url.pathname === '/api/events') return json({ events: options.events ?? [] });
    if (url.pathname === '/api/workflows/plan') {
      if (options.plan === 'throw') throw new Error('plan transport down');
      return options.plan ?? json(PLAN_OK);
    }
    if (url.pathname === '/api/workflows/approve') {
      if (options.approve === 'throw') throw new Error('approve transport down');
      return options.approve ?? json({ ok: true, approval_token: 'signed-token', workflow_sha256: 'abc', expires_at: '2099-01-01T00:00:00Z' });
    }
    if (url.pathname === '/api/workflows/run') {
      if (options.run === 'throw') throw new Error('run refused (HTTP 409)');
      return options.run ?? json({ ok: true, workflow_id: 'wf-1', steps_completed: 1, spent_usd: 0, last_results: {} });
    }
    return json({ ok: true });
  });
  return calls;
}

function rawTextarea(container: HTMLElement): HTMLTextAreaElement {
  return container.querySelector('textarea') as HTMLTextAreaElement;
}

function buttonByText(container: HTMLElement, text: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((button) =>
    (button.textContent ?? '').trim().toLowerCase().includes(text.toLowerCase())
  ) as HTMLButtonElement | undefined;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('WorkflowPanel validation and builder errors', () => {
  it('reports invalid workflow JSON and a missing steps array', async () => {
    installFetch();
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.fill(rawTextarea(screen.container), '{not json');
    await userEvent.click(buttonByText(screen.container, 'Plan (dry run)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('workflow must be valid JSON');
    await userEvent.fill(rawTextarea(screen.container), '{"name":"x"}');
    await userEvent.click(buttonByText(screen.container, 'Plan (dry run)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('steps[] array');
  });

  it('validates the visual step builder args and appends a step', async () => {
    installFetch();
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(screen.getByText(/Visual step builder/).element());
    const argsInput = screen.getByLabelText('Step args JSON').element() as HTMLInputElement;
    await userEvent.fill(argsInput, '[]');
    await userEvent.click(buttonByText(screen.container, '+ Add step')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Step args must be a JSON object');
    await userEvent.fill(argsInput, '{bad');
    await userEvent.click(buttonByText(screen.container, '+ Add step')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Step args must be valid JSON');
    await userEvent.fill(argsInput, '{"shots":512}');
    await userEvent.fill(screen.getByLabelText('Step ID').element() as HTMLInputElement, 's9');
    await userEvent.click(buttonByText(screen.container, '+ Add step')!);
    await expect.poll(() => JSON.parse(rawTextarea(screen.container).value).steps.at(-1).id).toBe('s9');
  });

  it('refuses step mutation while the raw workflow is invalid', async () => {
    installFetch();
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    const before = JSON.parse(rawTextarea(screen.container).value).steps.length;
    expect(before).toBeGreaterThan(0);
    await userEvent.fill(rawTextarea(screen.container), '{bad');
    const deleteButton = screen.container.querySelector('[aria-label="Delete step 1"]');
    expect(deleteButton).toBeNull();
    await userEvent.fill(rawTextarea(screen.container), '{"name":"x","steps":{}}');
    expect(screen.container.querySelector('[data-testid^="workflow-step-"]')).toBeNull();
    expect(screen.container.textContent).toContain('No steps yet');
  });
});

describe('WorkflowPanel backend refusals', () => {
  it('reports a refused plan and a plan transport failure', async () => {
    installFetch({ plan: json({ ok: false, error: 'unknown tool run_bogus' }) });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(buttonByText(screen.container, 'Plan (dry run)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('unknown tool run_bogus');
    installFetch({ plan: 'throw' });
    await userEvent.click(buttonByText(screen.container, 'Plan (dry run)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('plan transport down');
  });

  it('reports an approve transport failure', async () => {
    installFetch({ approve: 'throw' });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(buttonByText(screen.container, 'Approve current workflow')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('approve transport down');
  });

  it('reports a run transport failure with a settlement label', async () => {
    installFetch({ run: 'throw' });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(buttonByText(screen.container, 'Run workflow…')!);
    await vi.waitFor(() => expect(screen.container.querySelector('[role="alertdialog"]')).toBeTruthy());
    const dialog = screen.getByRole('alertdialog');
    await dialog.getByRole('textbox').fill('provider-audit');
    const confirm = screen.getByRole('button', { name: 'Run workflow' });
    await expect.poll(() => (confirm.element() as HTMLButtonElement).disabled).toBe(false);
    await confirm.click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('run refused (HTTP 409)');
  });

  it('plans with unresolved references and histories recorded workflow events', async () => {
    installFetch({
      plan: json({ ...PLAN_OK, unresolved_references: ['session:s9', 'job:j1'] }),
      events: [
        { id: 1, event_type: 'workflow_planned', timestamp: '2026-12-01T00:00:00Z', payload: { workflow_id: 'wf-1' } },
        { id: 2, event_type: 'workflow_run', timestamp: '2026-12-01T00:01:00Z', payload: JSON.stringify({ name: 'run-two' }) },
        { id: 3, event_type: 'workflow_bad', payload: '{not json' },
        { id: 4, event_type: 'unrelated', timestamp: '2026-12-01T00:02:00Z', payload: {} },
      ],
    });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(buttonByText(screen.container, 'Plan (dry run)')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('unresolved: session:s9, job:j1');
    await expect.poll(() => screen.container.textContent ?? '').toContain('workflow_run');
  });

  it('uses discovered capability tools in the step picker', async () => {
    installFetch({ capabilities: { tools: ['run_vqe', { name: 'run_qaoa' }, { bad: true }, ''], mcp_tools: ['extra_tool'] } });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(screen.getByText(/Visual step builder/).element());
    const select = screen.getByLabelText('Step tool').element() as HTMLSelectElement;
    await expect.poll(() => Array.from(select.options).map((o) => o.value)).toContain('run_qaoa');
    expect(Array.from(select.options).map((o) => o.value)).toContain('run_vqe');
  });

  it('falls back to mcp_tools when the tools list is absent', async () => {
    installFetch({ capabilities: { mcp_tools: ['extra_tool'] } });
    const screen = await render(<WorkflowPanel sessionId="s1" />);
    await userEvent.click(screen.getByText(/Visual step builder/).element());
    const select = screen.getByLabelText('Step tool').element() as HTMLSelectElement;
    await expect.poll(() => Array.from(select.options).map((o) => o.value)).toContain('extra_tool');
  });

  it('renders with no session and disables approval', async () => {
    installFetch();
    const screen = await render(<WorkflowPanel sessionId="" />);
    expect((buttonByText(screen.container, 'Approve current workflow') as HTMLButtonElement).disabled).toBe(true);
    expect((buttonByText(screen.container, 'Run workflow…') as HTMLButtonElement).disabled).toBe(true);
  });
});
