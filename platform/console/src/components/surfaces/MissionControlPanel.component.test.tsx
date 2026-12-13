import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import { MissionControlPanel } from './MissionControlPanel';

function ok(payload: unknown) {
  return { ok: true, status: 200, json: async () => payload, text: async () => JSON.stringify(payload) };
}

function button(container: HTMLElement, label: string): HTMLButtonElement | undefined {
  return Array.from(container.querySelectorAll('button')).find((b) => b.textContent?.includes(label)) as HTMLButtonElement | undefined;
}

const aborted = {
  mission_id: 'mis_aborted', session_id: 's1', objective: 'Verify H2 chemical accuracy',
  domain: 'experiment', status: 'aborted', novelty_class: 'reproduction', evidence_basis: 'in_process',
  measured_spend_usd: null, budget_committed_usd: 0, spend_basis: 'unstarted',
  oversight: { approvals_granted: 0, approvals_required: 0, human_minutes: 0 },
  steps: [{ step_id: 'stp_1', step_index: 1, kind: 'experiment', status: 'failed', reason: 'import error' }],
  checkpoints: [{ checkpoint_id: 'cp_mis_aborted_1', mission_id: 'mis_aborted', step_index: 1, branch_label: 'main', created_at: '2026-12-03T00:00:00Z' }],
  report: { signed: false, verification_status: 'unverified_empty' },
};

const running = {
  mission_id: 'mis_running', session_id: 's1', objective: 'Measure H2', domain: 'experiment',
  status: 'running', novelty_class: 'reproduction', evidence_basis: 'none',
  measured_spend_usd: 0, budget_committed_usd: 1, spend_basis: 'planned',
  oversight: { approvals_granted: 0, approvals_required: 0, human_minutes: 0 },
  steps: [], checkpoints: [],
};

function installFetch() {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const parsed = new URL(String(url));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: parsed.pathname, body });
    if (method === 'GET' && parsed.pathname === '/api/sessions/s1/missions') {
      return ok({ session_id: 's1', missions: [aborted, running] });
    }
    if (method === 'POST' && parsed.pathname.endsWith('/missions/mis_aborted/clone')) {
      return ok({ ok: true, mission_id: 'mis_clone', status: 'draft' });
    }
    if (method === 'GET' && parsed.pathname.endsWith('/missions/mis_aborted/report')) {
      return ok({
        mission_id: 'mis_aborted', status: 'aborted',
        report: { signed: true, verification_status: 'measured', evidence_basis: 'ledger_jobs' },
        steps: [], checkpoints: [],
      });
    }
    if (method === 'POST' && parsed.pathname.endsWith('/missions/mis_running/step')) {
      return ok({ ok: true, mission_id: 'mis_running', status: 'running', step: { status: 'running' } });
    }
    return { ok: false, status: 404, json: async () => ({ message: 'unexpected' }), text: async () => 'unexpected' };
  });
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('MissionControlPanel', () => {
  it('clones a terminal mission, shows the report basis, and labels spend honestly', async () => {
    const calls = installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('mis_aborted'));
    expect(screen.container.textContent).toContain('measured spend not measured');
    expect(screen.container.textContent).toContain('evidence: in-process');

    const retry = button(screen.container, 'Retry as new mission');
    expect(retry).toBeTruthy();
    await userEvent.click(retry!);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Cloned mis_aborted'));
    expect(calls.some((c) => c.method === 'POST' && c.path.endsWith('/missions/mis_aborted/clone'))).toBe(true);
    expect(calls.find((c) => c.path.endsWith('/clone'))?.body).toMatchObject({ from_checkpoint: 'cp_mis_aborted_1' });

    const report = button(screen.container, 'Report');
    await userEvent.click(report!);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Mission report · mis_aborted'));
    expect(screen.container.textContent).toContain('evidence: ledger jobs');
    expect(screen.container.textContent).toContain('Ed25519 signed');
    await userEvent.click(button(screen.container, 'Close')!);
  });

  it('warns on an unbalanced objective and sends the typed step payload', async () => {
    const calls = installFetch();
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('mis_running'));

    const objective = screen.container.querySelector('input#\\:r1\\:') as HTMLInputElement | null;
    const objectiveInput = objective ?? (Array.from(screen.container.querySelectorAll('input')).find((i) => i.placeholder?.includes('Benchmark')) as HTMLInputElement);
    expect(objectiveInput).toBeTruthy();
    await userEvent.type(objectiveInput, 'Verify H2 (accuracy');
    await vi.waitFor(() => expect(screen.container.textContent).toContain('unbalanced parentheses'));
    const save = button(screen.container, 'Save Mission Draft');
    // C-18: an unbalanced objective warns but saves the raw value for audit.
    expect(save?.disabled).toBe(false);

    const runningArticle = Array.from(screen.container.querySelectorAll('article')).find((a) => a.textContent?.includes('mis_running'));
    expect(runningArticle).toBeTruthy();
    const timeline = Array.from(runningArticle!.querySelectorAll('button')).find((b) => b.textContent?.includes('Timeline'));
    await userEvent.click(timeline!);
    const shots = Array.from(runningArticle!.querySelectorAll('input')).find((i) => {
      const label = i.closest('div')?.querySelector('label')?.textContent;
      return label === 'Shots';
    }) as HTMLInputElement | undefined;
    expect(shots).toBeTruthy();
    await userEvent.clear(shots!);
    await userEvent.type(shots!, '512');
    await userEvent.click(button(screen.container, 'Run Step')!);
    await vi.waitFor(() => {
      const step = calls.find((c) => c.method === 'POST' && c.path.endsWith('/missions/mis_running/step'));
      expect(step?.body).toMatchObject({ action: 'experiment', payload: { shots: 512, molecule: 'H2' } });
    });
  });

  it('builds every mission domain without raw JSON', async () => {
    const mathMission = {
      mission_id: 'mis_math', session_id: 's1', objective: 'Prove the bound', domain: 'math',
      status: 'running', novelty_class: 'reproduction', evidence_basis: 'none',
      measured_spend_usd: 0, budget_committed_usd: 1, spend_basis: 'planned',
      oversight: { approvals_granted: 0, approvals_required: 0, human_minutes: 0 },
      steps: [], checkpoints: [],
    };
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      const parsed = new URL(String(url));
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && parsed.pathname === '/api/sessions/s1/missions') {
        return ok({ session_id: 's1', missions: [mathMission] });
      }
      return { ok: false, status: 404, json: async () => ({ message: 'unexpected' }), text: async () => 'unexpected' };
    });
    const screen = await render(<MissionControlPanel sessionId="s1" />);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('mis_math'));
    await userEvent.click(button(screen.container, 'Timeline')!);
    await vi.waitFor(() => expect(screen.container.textContent).toContain('Statement / goal'));
    expect(screen.container.textContent).not.toContain('Payload (JSON)');
  });
});
