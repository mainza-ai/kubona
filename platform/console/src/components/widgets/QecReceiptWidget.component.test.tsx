import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { QecReceiptWidget } from './QecReceiptWidget';
import type { QecRunRecord } from '@/lib/api';

function run(over: Partial<QecRunRecord> = {}): QecRunRecord {
  return {
    run_id: 'qec_abcdef12',
    session_id: 's1',
    campaign_id: 's1',
    code_canonical_hash: 'hash',
    code_family: 'weight5_bb',
    n: 18,
    k: 4,
    d_proved: 0,
    schedule_id: 'bb_interleaved',
    noise_model: 'heron_calibration',
    decoder: 'bposd',
    p_physical: 0.003,
    rounds: 2,
    basis: 'z',
    seeds: [7],
    shots: 1024,
    errors: 8,
    logical_error_rate: 0.059,
    ci_low: 0.046,
    ci_high: 0.0754,
    ci_level: 0.99,
    execution_status: 'completed',
    measurement_status: 'valid',
    scientific_outcome: 'supports',
    experiment_key: 'key',
    created_at: '2026-11-29T00:00:00Z',
    ...over,
  };
}

describe('QecReceiptWidget in a real browser', () => {
  it('states the absence and offers the QEC surface', async () => {
    let opened = 0;
    const screen = await render(<QecReceiptWidget runs={[]} onOpenQec={() => { opened += 1; }} />);
    expect(screen.container.textContent).toContain('No authoritative QEC run is recorded for this campaign.');
    await screen.getByRole('button', { name: 'Open QEC Frontier' }).click();
    expect(opened).toBe(1);
  });

  it('renders the newest run with code, LER interval, decoder, sample, and outcome', async () => {
    const screen = await render(
      <QecReceiptWidget
        runs={[run(), run({ run_id: 'qec_older', created_at: '2026-11-28T00:00:00Z', code_family: 'steane_7_1_3' })]}
      />,
    );
    const text = screen.container.textContent ?? '';
    expect(text).toContain('weight5_bb');
    expect(text).toContain('[[18,4]]');
    expect(text).toContain('d not proved');
    expect(text).toContain('0.0590');
    expect(text).toContain('[0.0460, 0.0754]');
    expect(text).toContain('99%');
    expect(text).toContain('bposd');
    expect(text).toContain('1024 shots');
    expect(text).toContain('supports');
    expect(text).toContain('qec_abcdef12');
    expect(text).toContain('2 recorded runs');
    expect(text).toContain('2 codes');
  });

  it('reports a proved distance when the run carries one', async () => {
    const screen = await render(<QecReceiptWidget runs={[run({ d_proved: 6 })]} />);
    expect(screen.container.textContent).toContain('d = 6 proved');
  });
});
