import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { FlightRecorder } from './FlightRecorder';
import type { CampaignState, LedgerEvent } from '@/types';

function campaignWith(trajectory: CampaignState['trajectory'], anchorComputed = true): CampaignState {
  return {
    session_id: 's',
    research_goal: 'g',
    target_system: 'H2',
    quantum_factors: { ansatz_family: 'UCCSD' },
    classical_anchor: { fci_exact_energy: -1.13727, chemical_accuracy_limit: 1.6, anchor_computed: anchorComputed },
    trajectory,
    branches: [],
    epistemics: {},
    notebook: {},
    updated_at: '',
  } as unknown as CampaignState;
}

function bodyText(): string {
  return document.body.textContent ?? '';
}

afterEach(() => vi.unstubAllGlobals());

describe('FlightRecorder measured points in a real browser', () => {
  it('labels measured observations distinctly from optimizer steps', async () => {
    const campaign = campaignWith([
      { step: 1, energy: -1.05, loss: 0.4, theta: [0.1], grad_norm: 0.1, watchdog: 'normal', timestamp: '' },
      { step: 2, energy: -1.13699, loss: 0.0003, theta: [], grad_norm: 0, watchdog: 'measured_krylov', timestamp: '' },
    ]);
    await render(<FlightRecorder campaign={campaign} />);

    // The story card clamps to the last milestone (the measured point).
    await expect.poll(bodyText).toContain('Measured Point 2 (measured_krylov)');
    expect(bodyText()).toContain('an observation, not an optimizer step');
    // The baseline milestone is still reachable from the tick roster.
    expect(bodyText()).toContain('Baseline H2 Hypothesis');
  });

  it('withholds Δ and breakthrough labels when anchor_computed is false', async () => {
    const campaign = campaignWith(
      [{ step: 1, energy: 0, loss: 0, theta: [0], grad_norm: 0, watchdog: 'normal', timestamp: '' }],
      false
    );
    await render(<FlightRecorder campaign={campaign} />);

    await expect.poll(bodyText).toContain('UNVERIFIED (no measurement)');
    expect(bodyText()).not.toContain('(Accuracy Met)');
  });

  it('states "no live loops" (via the override roster) when the loop roster is empty', async () => {
    const campaign = campaignWith([]);
    await render(<FlightRecorder loops={[]} events={[]} campaign={campaign} onLoopsChanged={() => {}} />);

    await expect.poll(bodyText).toContain('no live loops');
  });

  it('pages older ledger events through the cursor endpoint', async () => {
    const calls: Array<{ url: string; method: string }> = [];
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      calls.push({ url: String(url), method: init?.method ?? 'GET' });
      return {
        ok: true,
        status: 200,
        json: async () => ({
          events: [{ id: 1, timestamp: '2026-11-01T10:00:00Z', session_id: 's', event_type: 'older', payload: {} }],
        }),
      };
    });

    const screen = await render(
      <FlightRecorder
        campaign={campaignWith([])}
        sessionId="s"
        events={[{ id: 2, timestamp: '2026-11-01T10:01:00Z', session_id: 's', event_type: 'newer', payload: {} } as LedgerEvent]}
      />,
    );

    // The cursor button lives inside a closed <details>; open it as a user would.
    await screen.getByText('Ledger history · 1 loaded').click();
    await screen.getByRole('button', { name: 'Load older events' }).click();

    await expect.poll(bodyText).toContain('older');
    const cursorCall = calls.find((call) => call.url.includes('/api/events'));
    expect(cursorCall).toBeTruthy();
    expect(cursorCall!.method).toBe('GET');
    expect(cursorCall!.url).toContain('session_id=s');
    // Cursor is the smallest loaded id (2), not the count.
    expect(cursorCall!.url).toContain('before_id=2');
    expect(bodyText()).toContain('Ledger history · 2 loaded');
  });

  it('labels the story card by milestone position, not by raw iteration number', async () => {
    // Audit 2026-10-21: the header read "Iteration 15 of 7" — a global
    // iteration counter over a milestone count (15 > 7). The position
    // ("Milestone 1 of 2") and the global counter ("Iteration 15") are
    // distinct facts; the header must state both, coherently.
    const campaign = campaignWith([
      { step: 15, energy: -1.05, loss: 0.4, theta: [0.1], grad_norm: 0.1, watchdog: 'normal', timestamp: '' },
      { step: 30, energy: -1.13699, loss: 0.0003, theta: [], grad_norm: 0, watchdog: 'measured_krylov', timestamp: '' },
    ]);
    await render(<FlightRecorder campaign={campaign} />);

    await expect.poll(bodyText).toContain('Milestone 2 of 2 · Iteration 30');
    expect(bodyText()).not.toContain('Iteration 30 of');
  });
});

describe('FlightRecorder domain neutrality (F-27)', () => {
  it('never renders chemistry labels for a QEC campaign', async () => {
    const qecCampaign = {
      session_id: 'qec', research_goal: 'surface code', target_system: 'd=5 surface code',
      trajectory: undefined, branches: [], epistemics: {}, notebook: {}, updated_at: '',
    } as unknown as CampaignState;
    await render(<FlightRecorder campaign={qecCampaign} />);
    expect(bodyText()).not.toContain('Chemical Discrepancy');
    expect(bodyText()).toContain('No chemistry metrics for this campaign');
  });

  it('offers event-type chips, export and an end-of-history state', async () => {
    const events: LedgerEvent[] = [
      { id: 1, timestamp: '2026-12-13T00:00:00Z', session_id: 's', event_type: 'job_completed', payload: {} },
      { id: 2, timestamp: '2026-12-13T00:00:01Z', session_id: 's', event_type: 'job_completed', payload: {} },
      { id: 3, timestamp: '2026-12-13T00:00:02Z', session_id: 's', event_type: 'claim_minted', payload: {} },
    ];
    const screen = await render(<FlightRecorder events={events} />);
    await screen.getByText(/^Ledger history/).click();
    await expect.poll(bodyText).toContain('End of loaded history (3 events)');
    const chip = screen.getByRole('button', { name: 'job_completed 2' });
    await chip.click();
    await expect.poll(bodyText).toContain('(2 matched)');
    expect(screen.getByRole('button', { name: 'Export JSON' })).toBeTruthy();
  });

  it('renders live Blood OTel telemetry waterfall and KLL quantiles from /api/ops/telemetry', async () => {
    const { resetBloodVisualCapabilityCache } = await import('@/lib/blood-visual');
    resetBloodVisualCapabilityCache();
    vi.stubGlobal('fetch', async (url: string) => {
      const s = String(url);
      if (s.includes('/api/capabilities')) {
        return new Response(JSON.stringify({ ok: true, blood_visual: true }), { status: 200 });
      }
      if (s.includes('/api/ops/telemetry')) {
        return new Response(
          JSON.stringify({
            ok: true,
            engine: 'blood-pkg-sketch',
            requests_total: 42,
            p50_ms: 4.5,
            p95_ms: 14.2,
            p99_ms: 21.8,
            hll_unique_sessions: 3,
            recent_spans: [
              { id: 1, method: 'POST', route: '/api/quantum/anchor', status: 200, duration_ms: 18.4, session: 's1' },
              { id: 2, method: 'GET', route: '/api/visual/chart', status: 200, duration_ms: 6.2, session: 's1' },
              { id: 3, method: 'POST', route: '/api/ledger/sql-readonly', status: 422, duration_ms: 1.1, session: 's2' },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ ok: true, frames: [], episodes: [] }), { status: 200 });
    });

    const screen = await render(<FlightRecorder sessionId="s" campaign={campaignWith([])} events={[]} />);
    await expect.element(screen.getByTestId('blood-otel-telemetry-strip')).toBeVisible();
    await expect.element(screen.getByTestId('blood-otel-span-waterfall')).toBeVisible();
    await expect.poll(bodyText).toContain('requests=42');
    expect(bodyText()).toContain('/api/quantum/anchor');
    expect(bodyText()).toContain('18.40 ms');
    resetBloodVisualCapabilityCache();
  });
});
