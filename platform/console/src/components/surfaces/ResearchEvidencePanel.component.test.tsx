import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { ResearchEvidencePanel } from './ResearchEvidencePanel';

afterEach(() => vi.unstubAllGlobals());

describe('ResearchEvidencePanel in a real browser (H-03)', () => {
  it('renders the preset-driven evidence workspace and survives capability refusal', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false,
      status: 503,
      json: async () => ({ message: 'worker offline' }),
      text: async () => 'worker offline',
    }));
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('Research Evidence');
    const select = screen.getByLabelText('PRA Operation');
    expect(select.element().tagName).toBe('SELECT');
    // PRA-01 exposes typed fields, not a raw JSON textarea.
    const residuals = screen.getByLabelText('Residuals (comma-separated)');
    expect((residuals.element() as HTMLInputElement).value).toContain('0.12');
    expect(screen.container.textContent ?? '').not.toContain('JSON Payload');
    await select.selectOptions('symbolic_regression');
    const xs = screen.getByLabelText('x values');
    expect((xs.element() as HTMLInputElement).value.split(',').length).toBe(10);
    expect(screen.container.textContent ?? '').not.toContain('undefined');
  });

  it('executes PRA-01, labels the local digest as not a ledger receipt, and offers copy/claim persistence', async () => {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), 'http://localhost').pathname;
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && path.endsWith('/api/research/capabilities')) {
        return { ok: true, status: 200, json: async () => ({ go: [], python: [] }), text: async () => '{}' };
      }
      if (method === 'POST' && path.endsWith('/api/research/run')) {
        return { ok: true, status: 200, json: async () => ({ quantile: 0.5, interval: [0.1, 0.2] }), text: async () => '{}' };
      }
      return { ok: false, status: 404, json: async () => ({ message: 'not found' }), text: async () => '{}' };
    });
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    const runner = screen.container.querySelector('[data-testid="research-runner"]') as HTMLElement;
    await expect.poll(() => runner.textContent ?? '').toContain('Run PRA Operation');
    await screen.getByRole('button', { name: 'Run PRA Operation' }).click();
    await expect.poll(() => runner.querySelector('[data-testid="research-run-output"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('"quantile": 0.5');
    const digest = runner.querySelector('[data-testid="pra-result-digest"]')?.textContent ?? '';
    expect(digest).toMatch(/local result sha256 [0-9a-f]{16}… · not yet ledger-sealed/);
    expect(screen.getByRole('button', { name: 'Copy result JSON' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Record as claim' })).toBeTruthy();
  });

  it('seals a replay-verified PRA receipt with idempotent operation link', async () => {
    const runBodies: Array<Record<string, unknown>> = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), 'http://localhost').pathname;
      const method = (init?.method ?? 'GET').toUpperCase();
      if (method === 'GET' && path.endsWith('/api/research/capabilities')) {
        return { ok: true, status: 200, json: async () => ({ go: [], python: [] }), text: async () => '{}' };
      }
      if (method === 'POST' && path.endsWith('/api/research/run')) {
        const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>;
        runBodies.push(body);
        const base = { quantile: 0.5, interval: [0.1, 0.2] };
        if (body.seal_receipt === true) {
          return {
            ok: true, status: 200,
            json: async () => ({
              ...base,
              pra_receipt: {
                schema: 'kubona.pra.receipt/v1',
                receipt_id: `pra_${String(body.request_id)}`,
                session_id: body.session_id,
                request_id: body.request_id,
                kind: body.kind,
                input_sha256: 'a'.repeat(64),
                result_sha256: 'b'.repeat(64),
                replay_sha256: 'b'.repeat(64),
                replay_verified: true,
                ledger_event_id: 42,
                ledger_entry_hash: 'c'.repeat(64),
                receipt_url: `/api/operations/${String(body.request_id)}?session_id=${String(body.session_id)}`,
                authority: 'computation_only',
                limitations: 'Deterministic PRA computation sealed after immediate replay hash verification; this is an audit receipt, not a scientific claim or hardware measurement.',
              },
            }),
            text: async () => '{}',
          };
        }
        return { ok: true, status: 200, json: async () => base, text: async () => '{}' };
      }
      return { ok: false, status: 404, json: async () => ({ message: 'not found' }), text: async () => '{}' };
    });
    const screen = await render(<ResearchEvidencePanel sessionId="s1" />);
    const runner = screen.container.querySelector('[data-testid="research-runner"]') as HTMLElement;
    await expect.poll(() => runner.textContent ?? '').toContain('Run PRA Operation');
    await screen.getByRole('button', { name: 'Run PRA Operation' }).click();
    await expect.poll(() => runner.querySelector('[data-testid="research-run-output"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('"quantile": 0.5');
    await screen.getByRole('button', { name: /Seal & replay-verify receipt/ }).click();
    await expect.poll(() => runner.querySelector('[data-testid="pra-receipt"]')?.textContent ?? '', { timeout: 5000 })
      .toContain('Replay-verified PRA receipt sealed in the ledger');
    const sealRequest = runBodies.at(-1);
    expect(sealRequest?.seal_receipt).toBe(true);
    expect(sealRequest?.session_id).toBe('s1');
    expect(typeof sealRequest?.request_id).toBe('string');
    expect(String(sealRequest?.request_id).length).toBeGreaterThan(8);
    const receiptBox = runner.querySelector('[data-testid="pra-receipt"]') as HTMLElement;
    expect(receiptBox.textContent).toContain(`pra_${String(sealRequest?.request_id)}`);
    expect(receiptBox.textContent).toContain('ledger event #42');
    expect(receiptBox.textContent).toContain('replay_verified=true');
    expect(receiptBox.textContent).toContain('not a scientific claim');
    const link = receiptBox.querySelector('a') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toContain(`/api/operations/${String(sealRequest?.request_id)}`);
    expect(link.getAttribute('href')).toContain('session_id=s1');
    expect(runner.querySelector('[data-testid="pra-result-digest"]')?.textContent ?? '').toContain('sealed via replay-verified receipt');
  });
});
