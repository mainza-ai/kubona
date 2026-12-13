import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { formatCopilotTargetName, useCopilotChat, type CopilotChatController } from '@/domain/useCopilotChat';
import type { CampaignState, ChatMessage } from '@/types';

type Holder = {
  controller: CopilotChatController | null;
  campaignUpdates: number;
  experimentsLaunched: number;
  materialized: string[];
  states: string[];
  sessionsSwitched: string[];
};

function msg(id: string, role: 'user' | 'assistant', content: string, extra: Partial<ChatMessage> = {}): ChatMessage {
  return { id, session_id: 's1', role, content, created_at: '2026-12-01T00:00:00Z', ...extra } as ChatMessage;
}

function Harness({ holder, sessionId, campaign, requiresSignIn = false, disabled = false }: {
  holder: Holder;
  sessionId: string;
  campaign?: CampaignState | null;
  requiresSignIn?: boolean;
  disabled?: boolean;
}) {
  const controller = useCopilotChat({
    sessionId,
    campaign,
    requiresSignIn,
    disabled,
    onSessionChange: (id) => holder.sessionsSwitched.push(id),
    onCampaignUpdated: () => { holder.campaignUpdates += 1; },
    onExperimentLaunched: () => { holder.experimentsLaunched += 1; },
    onRunStateChange: (phase, detail) => holder.states.push(`${phase}:${detail}`),
    onMaterialize: (kind) => holder.materialized.push(kind),
  });
  holder.controller = controller;
  return (
    <div data-testid="copilot">
      <span data-testid="messages">{controller.messages.map((m) => `${m.role}:${m.content}`).join('|')}</span>
      <span data-testid="error">{controller.errorMessage ?? ''}</span>
      <span data-testid="info">{controller.infoMessage ?? ''}</span>
      <span data-testid="needs-login">{String(controller.needsLogin)}</span>
      <span data-testid="follow-ups">{controller.followUps.map((f) => f.key).join(',')}</span>
      <span data-testid="attachments">{controller.attachments.map((a) => a.name).join(',')}</span>
      <span data-testid="target">{controller.targetDisplayName}</span>
      <span data-testid="streaming">{String(controller.streamingId)}</span>
    </div>
  );
}

function newHolder(): Holder {
  return { controller: null, campaignUpdates: 0, experimentsLaunched: 0, materialized: [], states: [], sessionsSwitched: [] };
}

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

function sse(frames: Array<{ event: string; data: unknown }>) {
  const body = frames.map((f) => `event: ${f.event}\ndata: ${JSON.stringify(f.data)}\n\n`).join('');
  return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

type Options = {
  stream?: 'ok' | 'fail' | 'accepted' | 'throw';
  unary?: 'ok' | 'null' | 'throw';
  followUps?: Array<{ label: string; prompt: string; kind?: string }>;
  regenerate?: 'ok' | 'null';
  messages?: ChatMessage[];
  feedback?: Array<Record<string, unknown>>;
  cleared?: number | null;
  clearError?: boolean;
  rewrite?: 'ok' | 'null';
  createSession?: 'ok' | 'fail';
  proposal?: boolean;
  tribunal?: boolean;
};

function installFetch(options: Options = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (method === 'GET' && url.pathname === '/api/sessions/s1/messages') {
      return json({ messages: options.messages ?? [] });
    }
    if (method === 'GET' && url.pathname === '/api/chat/feedback') {
      return json({
        feedback: options.feedback ?? [
          { message_id: 'a1', session_id: 's1', vote: 'up', reason: '', actor: 'x', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
          { message_id: 'a2', session_id: 's1', vote: 'down', reason: 'missed the anchor', actor: 'x', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
          { message_id: 'a3', session_id: 's1', vote: 'other', reason: '', actor: 'x', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
        ],
      });
    }
    if (method === 'POST' && url.pathname === '/api/sessions') {
      if (options.createSession === 'fail') return json({ message: 'refused' }, 422);
      return json({ id: 's-created' }, 201);
    }
    if (method === 'POST' && url.pathname === '/api/chat/stream') {
      if (options.stream === 'fail') return json({ message: 'stream refused' }, 500);
      if (options.stream === 'throw') throw new Error('transport down');
      if (options.stream === 'accepted') {
        return sse([
          { event: 'started', data: {} },
          { event: 'error', data: { error: 'provider dropped after accept' } },
        ]);
      }
      return sse([
        { event: 'started', data: {} },
        { event: 'token', data: { text: 'Measured ' } },
        { event: 'token', data: { text: '-1.137 Ha' } },
        { event: 'tool_start', data: { id: 't1', tool: 'run_experiment', round: 1 } },
        { event: 'tool_result', data: { id: 't1', tool: 'run_experiment', ok: true, round: 1, observation_id: 'obs-1' } },
        {
          event: 'done',
          data: {
            user: msg('u-live', 'user', 'measure H2'),
            assistant: { ...msg('a-live', 'assistant', 'Measured -1.137 Ha'), model: 'local', tribunal: options.tribunal ? { turns: [] } : undefined, proposal_json: options.proposal ? { id: 'p1' } : undefined },
            campaign: { session_id: 's1', target_system: 'H2', classical_anchor: { anchor_computed: true, discrepancy_mha: 1.2 } },
            duration_ms: 100,
            usage: { completion_tokens: 1, prompt_tokens: 2, total_tokens: 3 },
          },
        },
      ]);
    }
    if (method === 'POST' && url.pathname === '/api/chat/messages') {
      if (options.unary === 'throw') throw new Error('unary down');
      if (options.unary === 'null') return json({});
      return json({
        user: msg('u-unary', 'user', 'measure H2'),
        assistant: msg('a-unary', 'assistant', 'Unary reply'),
        model: 'local',
        follow_ups: options.followUps ?? [
          { label: 'Claim it', prompt: 'claim', kind: 'claim' },
          { label: 'Risk it', prompt: 'risk', kind: 'risk' },
          { label: 'Plain', prompt: 'plain' },
        ],
      });
    }
    if (url.pathname === '/api/sessions/s1/campaign') {
      return json({ session_id: 's1', target_system: 'H2', quantum_factors: {}, classical_anchor: {}, trajectory: [], updated_at: '2026-12-01T00:00:00Z' });
    }
    if (method === 'DELETE' && url.pathname === '/api/sessions/s1/messages') {
      if (options.clearError) return json({ message: 'clear refused' }, 500);
      return json({ deleted: options.cleared === undefined ? 4 : options.cleared });
    }
    if (method === 'POST' && url.pathname === '/api/chat/regenerate') {
      if (options.regenerate === 'null') return json({});
      return json({ assistant: msg('a-regen', 'assistant', 'Regenerated answer'), model: 'local' });
    }
    if (url.pathname === '/api/chat/rewrite') {
      if (options.rewrite === 'null') return json({});
      return json({ message: msg('u-rewrite', 'user', 'edited prompt') });
    }
    if (url.pathname === '/api/chat/feedback' && method === 'POST') {
      return json({ recorded: true, vote: String(body?.vote ?? ''), cleared: body?.vote === '' });
    }
    if (url.pathname === '/api/chat/tribunal') {
      return json({
        tribunal: { turns: [{ role: 'Ansatz Scout', content: 'Propose Givens' }] },
        assistant_message: msg('a-tribunal', 'assistant', 'Tribunal complete'),
        campaign: { session_id: 's1', target_system: 'H2', quantum_factors: {}, classical_anchor: {}, trajectory: [], updated_at: '2026-12-01T00:00:00Z' },
      });
    }
    return json({ ok: true });
  });
  return calls;
}

const CAMPAIGN = {
  session_id: 's1',
  target_system: 'H2',
  quantum_factors: {},
  classical_anchor: { anchor_computed: true, discrepancy_mha: 1.2, fci_exact_energy: -1.137 },
  trajectory: [],
  updated_at: '2026-12-01T00:00:00Z',
} as unknown as CampaignState;

function text(screen: { container: HTMLElement }, testId: string): string {
  return screen.container.querySelector(`[data-testid="${testId}"]`)?.textContent ?? '';
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('formatCopilotTargetName', () => {
  it('maps known targets and preserves unknown labels', () => {
    expect(formatCopilotTargetName('H2')).toBe('Hydrogen Molecule (H₂)');
    expect(formatCopilotTargetName('H₂')).toBe('Hydrogen Molecule (H₂)');
    expect(formatCopilotTargetName('LiH')).toBe('Lithium Hydride (LiH)');
    expect(formatCopilotTargetName('BeH2')).toBe('Beryllium Hydride (BeH₂)');
    expect(formatCopilotTargetName('H2O')).toBe('Water Molecule (H₂O)');
    expect(formatCopilotTargetName('N2')).toBe('Dinitrogen (N₂)');
    expect(formatCopilotTargetName('CO')).toBe('Carbon Monoxide (CO)');
    expect(formatCopilotTargetName('custom')).toBe('custom');
    expect(formatCopilotTargetName('')).toBe('No campaign');
  });
});

describe('useCopilotChat session bootstrap', () => {
  it('loads transcript messages and persisted feedback votes', async () => {
    installFetch({
      messages: [msg('u1', 'user', 'hello'), msg('a1', 'assistant', 'hi', { model: 'local' })],
    });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await expect.poll(() => text(screen, 'messages')).toContain('assistant:hi');
    expect(text(screen, 'target')).toBe('Hydrogen Molecule (H₂)');
  });

  it('renders no campaign state without one and tolerates a disabled hook', async () => {
    installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" disabled />);
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(text(screen, 'target')).toBe('No campaign selected');
  });

  it('creates a session when none is selected', async () => {
    const calls = installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="" campaign={null} />);
    await new Promise((resolve) => setTimeout(resolve, 20));
    await holder.controller!.send('measure H2');
    await expect.poll(() => holder.sessionsSwitched.length).toBeGreaterThan(0);
    expect(calls.some((c) => c.method === 'POST' && c.path === '/api/sessions')).toBe(true);
  });
});

describe('useCopilotChat slash commands and attachments', () => {
  it('answers /help and an unknown command inline', async () => {
    installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('/help');
    await expect.poll(() => text(screen, 'info')).toContain('Commands: /tribunal');
    await holder.controller!.send('/nope');
    await expect.poll(() => text(screen, 'info')).toContain('Unknown command /nope');
    await holder.controller!.send('/launch');
    await expect.poll(() => text(screen, 'info')).toContain('No proposal in this conversation yet');
  });

  it('attaches and detaches context, then sends it with the prompt', async () => {
    const calls = installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.attach('campaign.json', '{"target":"H2"}');
    await holder.controller!.attach('log.txt', 'step 1');
    await expect.poll(() => text(screen, 'attachments')).toBe('campaign.json,log.txt');
    await holder.controller!.detach('log.txt');
    await expect.poll(() => text(screen, 'attachments')).toBe('campaign.json');
    await holder.controller!.send('use the attachment');
    await expect.poll(() => text(screen, 'messages')).toContain('Measured -1.137 Ha');
    const stream = calls.find((c) => c.path === '/api/chat/stream');
    expect(String(stream?.body?.content)).toContain('[attached campaign.json]');
    expect(text(screen, 'attachments')).toBe('');
  });

  it('records tool calls and follow-up keys from a proposal reply', async () => {
    installFetch({ proposal: true });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('propose something');
    await expect.poll(() => text(screen, 'follow-ups')).toContain('launch-last');
    expect(holder.campaignUpdates).toBe(1);
    expect(holder.experimentsLaunched).toBe(1);
    const live = holder.controller!.messages.find((m) => m.id === 'a-live');
    expect(live?.tool_calls?.[0]).toMatchObject({ tool: 'run_experiment', status: 'ok' });
    await holder.controller!.runFollowUp('show-circuit');
    await holder.controller!.runFollowUp('show-shadows');
    await holder.controller!.runFollowUp('show-molecule');
    expect(holder.materialized).toEqual(['circuit', 'shadows', 'molecule']);
  });

  it('runs a tribunal and exposes circuit follow-ups for tribunal messages', async () => {
    installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.conveneTribunal('H2 ground state');
    await expect.poll(() => text(screen, 'messages')).toContain('Tribunal complete');
    expect(holder.states).toContain('tribunal:Ansatz Scout: proposing parameterization…');
    await expect.poll(() => text(screen, 'follow-ups')).toContain('show-circuit');
    await holder.controller!.runFollowUp('tribunal-topic');
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
});

describe('useCopilotChat stream fallbacks', () => {
  it('falls back to the unary chat and maps remote follow-ups', async () => {
    installFetch({ stream: 'fail' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('measure H2');
    await expect.poll(() => text(screen, 'messages')).toContain('Unary reply');
    expect(text(screen, 'follow-ups')).toBe('claim,risk,plain');
    expect(holder.campaignUpdates).toBeGreaterThan(0);
    await holder.controller!.runFollowUp('claim');
    await new Promise((resolve) => setTimeout(resolve, 20));
  });

  it('reports an unconfirmed unary reply and a transport failure', async () => {
    installFetch({ stream: 'fail', unary: 'null' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('measure H2');
    await expect.poll(() => text(screen, 'error')).toContain('AI engine did not respond');
    installFetch({ stream: 'fail', unary: 'throw' });
    await holder.controller!.send('again');
    await expect.poll(() => text(screen, 'error')).toContain('AI engine did not respond');
  });

  it('re-answers a stored prompt after an accepted stream failure', async () => {
    installFetch({ stream: 'accepted', regenerate: 'ok' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('measure H2');
    await expect.poll(() => text(screen, 'messages')).toContain('Regenerated answer');
  });

  it('surfaces a stored prompt with no reply', async () => {
    installFetch({ stream: 'accepted', regenerate: 'null' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('measure H2');
    await expect.poll(() => text(screen, 'error')).toContain('The prompt was stored, but the reply was not');
  });

  it('falls back to the unary path when the stream throws', async () => {
    installFetch({ stream: 'throw' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.send('measure H2');
    await expect.poll(() => text(screen, 'messages')).toContain('Unary reply');
  });
});

describe('useCopilotChat auth and maintenance', () => {
  it('requires login when no session can be created', async () => {
    installFetch({ createSession: 'fail' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="" requiresSignIn campaign={null} />);
    await holder.controller!.send('hello');
    await expect.poll(() => text(screen, 'needs-login')).toBe('true');
  });

  it('clears a transcript and reports the refused and null cases', async () => {
    installFetch({ cleared: 2 });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    expect(await holder.controller!.confirmClearChat()).toBe(true);
    await expect.poll(() => text(screen, 'info')).toContain('Cleared 2 messages');
    installFetch({ cleared: 0 });
    expect(await holder.controller!.confirmClearChat()).toBe(true);
    installFetch({ clearError: true });
    expect(await holder.controller!.confirmClearChat()).toBe(true);
    await expect.poll(() => text(screen, 'error')).toContain('Clear refused by backend');
  });

  it('votes, reasons and rewrites a message', async () => {
    const calls = installFetch();
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await holder.controller!.vote('a1', 'up');
    await holder.controller!.vote('a2', 'down');
    await holder.controller!.setFeedbackReason('a2', 'wrong anchor');
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.filter((c) => c.path === '/api/chat/feedback' && c.method === 'POST').length).toBeGreaterThanOrEqual(3);
    expect(await holder.controller!.rewriteSave('u1', 'edited prompt')).toBe(true);
    await expect.poll(() => text(screen, 'messages')).toContain('edited prompt');
    expect(await holder.controller!.rewriteSave('u1', '   ')).toBe(false);
  });

  it('refuses a rewrite the backend will not accept', async () => {
    installFetch({ rewrite: 'null' });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    expect(await holder.controller!.rewriteSave('a1', 'edited')).toBe(false);
    await expect.poll(() => text(screen, 'error')).toContain('Rewrite refused');
  });

  it('regenerates only when the last turn is not a user message', async () => {
    installFetch({ regenerate: 'ok', messages: [msg('u1', 'user', 'hi')] });
    const holder = newHolder();
    const screen = await render(<Harness holder={holder} sessionId="s1" campaign={CAMPAIGN} />);
    await expect.poll(() => text(screen, 'messages')).toContain('user:hi');
    await holder.controller!.regenerate();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(text(screen, 'messages')).not.toContain('Regenerated answer');
  });
});
