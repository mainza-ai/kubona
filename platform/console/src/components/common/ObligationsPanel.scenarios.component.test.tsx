import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { ObligationsPanel } from './ObligationsPanel';
import { resetSharedResourcesForTests } from '@/domain/shared-resource';
import { setAuthPhase } from '@/domain/auth-state';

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

const BLOCKED = {
  id: 'ob-blocked-1', subject_kind: 'tribunal_verdict', subject_id: 'trib-1234567890', owner: 'session:s1',
  disposition: 'open', required_cases: [], required_authorities: [], close_ready: false,
  close_reasons: ['missing tribunal verdict', 'operator ack required'],
};

const ACKED = {
  id: 'ob-acked-1', subject_kind: 'mandate', subject_id: 'm-1', owner: 'session:s1',
  disposition: 'open', required_cases: [], required_authorities: [], close_ready: true, close_reasons: [],
};

function installFetch(options: {
  rows?: unknown[];
  events?: unknown[];
  close?: ReturnType<typeof json>;
  append?: ReturnType<typeof json> | 'null';
  tribunal?: ReturnType<typeof json>;
} = {}) {
  const calls: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [];
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = (init?.method ?? 'GET').toUpperCase();
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ method, path: url.pathname, body });
    if (url.pathname === '/api/obligations/open') return json({ obligations: options.rows ?? [BLOCKED, ACKED] });
    if (url.pathname === '/api/events') return json({ events: options.events ?? [] });
    if (url.pathname === '/api/obligations/ob-acked-1') return options.close ?? json({ ok: true, closed: true });
    if (url.pathname === '/api/obligations/ob-blocked-1') {
      return options.close ?? json({ ok: true, closed: false, reasons: ['missing tribunal verdict'] });
    }
    if (url.pathname === '/api/ledger/append') {
      if (options.append === 'null') throw new Error('ledger offline');
      return options.append ?? json({ ok: true, record_hash: 'hash-1' });
    }
    if (url.pathname === '/api/chat/tribunal') {
      return options.tribunal ?? json({ tribunal: { turns: [] }, assistant_message: { id: 'a1', role: 'assistant', content: 'retried' } });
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

beforeEach(() => {
  setAuthPhase('authenticated');
  resetSharedResourcesForTests();
});
afterEach(() => {
  setAuthPhase('anonymous');
  vi.unstubAllGlobals();
});

describe('ObligationsPanel scenarios', () => {
  it('lists blocked and ready rows with their reasons and owner', async () => {
    installFetch();
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('ob-blocked-1');
    const text = screen.container.textContent ?? '';
    expect(text).toContain('missing tribunal verdict');
    expect(text).toContain('Not close-ready');
    expect(text).toContain('Acknowledge Anomaly');
    expect(text).toContain('Retry Tribunal');
    expect(text).toContain('owner session:s1');
  });

  it('acknowledges an anomaly and hydrates prior acknowledgements', async () => {
    const calls = installFetch({
      events: [
        { id: 1, timestamp: '2026-12-01T00:00:00Z', session_id: 's1', event_type: 'operator_anomaly_acknowledged', payload: { obligation_id: 'ob-blocked-1' } },
        { id: 2, timestamp: '2026-12-01T00:00:00Z', session_id: 's1', event_type: 'other', payload: {} },
      ],
    });
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('ob-blocked-1');
    expect(screen.container.textContent).toContain('Acknowledged');
    expect(calls.some((c) => c.path === '/api/events')).toBe(true);
  });

  it('acknowledges an anomaly when not hydrated and reports the ledger write', async () => {
    const calls = installFetch();
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Acknowledge Anomaly');
    await userEvent.click(buttonByText(screen.container, 'Acknowledge Anomaly')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('anomaly ob-block');
    const append = calls.find((c) => c.path === '/api/ledger/append');
    expect(append?.body).toMatchObject({ event_type: 'operator_anomaly_acknowledged', payload: { obligation_id: 'ob-blocked-1', subject_kind: 'tribunal_verdict' } });
  });

  it('refuses an acknowledgement without a bound session', async () => {
    installFetch();
    const screen = await render(<ObligationsPanel />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Acknowledge Anomaly');
    await userEvent.click(buttonByText(screen.container, 'Acknowledge Anomaly')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('bind an active session before acknowledging');
  });

  it('retries a stalled tribunal', async () => {
    const calls = installFetch();
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Retry Tribunal');
    await userEvent.click(buttonByText(screen.container, 'Retry Tribunal')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('tribunal retry dispatched');
    expect(calls.some((c) => c.path === '/api/chat/tribunal')).toBe(true);
  });

  it('reports an unreachable tribunal retry', async () => {
    installFetch({ tribunal: json({ ok: false, message: 'tribunal offline' }, 503) });
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Retry Tribunal');
    await userEvent.click(buttonByText(screen.container, 'Retry Tribunal')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('tribunal retry unreachable');
  });

  it('closes a ready obligation and reports a not-ready and refused close', async () => {
    installFetch();
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Evaluate close');
    await userEvent.click(buttonByText(screen.container, 'Evaluate close')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('obligation ob-acked closed');
    const notReady = screen.container.querySelector('button[title*="missing tribunal verdict"]') as HTMLButtonElement;
    expect(notReady.disabled).toBe(true);
  });

  it('reports a refused close', async () => {
    installFetch({ close: json({ ok: false, error: 'not authorized' }, 403) });
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Evaluate close');
    await userEvent.click(buttonByText(screen.container, 'Evaluate close')!);
    await expect.poll(() => screen.container.textContent ?? '').toContain('not authorized');
  });

  it('renders the empty queue and refreshes', async () => {
    installFetch({ rows: [] });
    const screen = await render(<ObligationsPanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No open obligations');
    await userEvent.click(buttonByText(screen.container, 'Refresh')!);
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
});
