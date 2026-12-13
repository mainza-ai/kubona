import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  checkProtocolDiff,
  commitSessionPreregistration,
  convertReviewToTasks,
  fetchSessionAlphaWealth,
  fetchSessionFrontierMap,
  fetchSessionPreregistrations,
  recordAlphaWealthTest,
  runConfirmatoryCheck,
  runSessionEIGSelection,
  runStoppedEBH,
  runTasteAudit,
  parseJudgeCases,
  synthesizeContradictionExperiments,
} from './rigor';
import { classifyTribunalVerdict } from './verdict';
import { formatElapsed } from './time';
import { ghostBandHeights, replayFrame } from './vault-view';

afterEach(() => {
  vi.unstubAllGlobals();
});

function mockJsonFetch(status: number, body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: status >= 200 && status < 300,
      status,
      json: async () => body,
    })),
  );
}

function mockRejectFetch(err: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      throw err;
    }),
  );
}

describe('rigor API client branches', () => {
  it('covers fetchSessionAlphaWealth ok, missing field, non-ok, and network error', async () => {
    mockJsonFetch(200, { alpha_wealth: { session_id: 's1', alpha_initial: 0.05, wealth_remaining: 0.04, tests_count: 1, rejections_count: 0 } });
    expect((await fetchSessionAlphaWealth('s1'))?.wealth_remaining).toBe(0.04);

    mockJsonFetch(200, {});
    expect(await fetchSessionAlphaWealth('s1')).toBeNull();

    mockJsonFetch(500, {});
    expect(await fetchSessionAlphaWealth('s1')).toBeNull();

    mockRejectFetch(new Error('offline'));
    expect(await fetchSessionAlphaWealth('s1')).toBeNull();
  });

  it('covers fetchSessionPreregistrations including prereg_json hydration, bad JSON, non-array, non-ok, and throw', async () => {
    mockJsonFetch(200, {
      preregistrations: [
        { id: 'p1', session_id: 's1', prereg_json: JSON.stringify({ primary_endpoint: 'ler', alpha_budget: 0.02 }) },
        { id: 'p2', session_id: 's1', prereg_json: '{bad-json' },
        { id: 'p3', session_id: 's1', primary_endpoint: 'energy', alpha_budget: 0.05 },
      ],
    });
    const list = await fetchSessionPreregistrations('s1');
    expect(list).toHaveLength(3);
    expect(list[0].primary_endpoint).toBe('ler');
    expect(list[1].id).toBe('p2');

    mockJsonFetch(200, { preregistrations: 'not-an-array' });
    expect(await fetchSessionPreregistrations('s1')).toEqual([]);

    mockJsonFetch(403, {});
    expect(await fetchSessionPreregistrations('s1')).toEqual([]);

    mockRejectFetch(new Error('boom'));
    expect(await fetchSessionPreregistrations('s1')).toEqual([]);
  });

  it('covers commitSessionPreregistration success, server refusal, HTTP fallback, and catch', async () => {
    const payload = {
      primary_endpoint: 'ler',
      null_hypothesis: 'h0',
      alpha_budget: 0.05,
      sample_size_rule: '10k',
      stop_rule: 'fixed',
      protocol_spec: {},
    };
    mockJsonFetch(201, { preregistration: { id: 'pr1', session_id: 's1', ...payload } });
    const okRes = await commitSessionPreregistration('s1', payload);
    expect(okRes.ok).toBe(true);

    mockJsonFetch(400, { message: 'bad spec' });
    expect(await commitSessionPreregistration('s1', payload)).toEqual({ ok: false, error: 'bad spec' });

    mockJsonFetch(500, {});
    expect(await commitSessionPreregistration('s1', payload)).toEqual({ ok: false, error: 'HTTP 500' });

    mockRejectFetch(new Error('net down'));
    expect(await commitSessionPreregistration('s1', payload)).toEqual({ ok: false, error: 'net down' });

    mockRejectFetch('string-err');
    expect(await commitSessionPreregistration('s1', payload)).toEqual({ ok: false, error: 'Preregistration request failed' });
  });

  it('covers fetchSessionFrontierMap and runSessionEIGSelection', async () => {
    mockJsonFetch(200, { frontier: { frontier: [], admitted_count: 1, rejected_untrusted_count: 0, dominated_count: 0 } });
    expect((await fetchSessionFrontierMap('s1'))?.admitted_count).toBe(1);
    mockJsonFetch(200, {});
    expect(await fetchSessionFrontierMap('s1')).toBeNull();
    mockJsonFetch(404, {});
    expect(await fetchSessionFrontierMap('s1')).toBeNull();
    mockRejectFetch(new Error('err'));
    expect(await fetchSessionFrontierMap('s1')).toBeNull();

    mockJsonFetch(200, { selected: { experiment_id: 'e1', expected_bits: 0.5 } });
    expect((await runSessionEIGSelection('s1', {})).ok).toBe(true);
    mockJsonFetch(400, { error: 'need 2 rivals' });
    expect(await runSessionEIGSelection('s1', {})).toEqual({ ok: false, error: 'need 2 rivals' });
    mockJsonFetch(502, {});
    expect(await runSessionEIGSelection('s1', {})).toEqual({ ok: false, error: 'HTTP 502' });
    mockRejectFetch(new Error('eig fail'));
    expect(await runSessionEIGSelection('s1', {})).toEqual({ ok: false, error: 'eig fail' });
    mockRejectFetch(42);
    expect(await runSessionEIGSelection('s1', {})).toEqual({ ok: false, error: 'EIG request failed' });
  });

  it('covers recordAlphaWealthTest, checkProtocolDiff, runConfirmatoryCheck, runStoppedEBH', async () => {
    mockJsonFetch(200, { step: { rejected: true }, alpha_wealth: { session_id: 's1', alpha_initial: 0.05, wealth_remaining: 0.05, tests_count: 1, rejections_count: 1 } });
    expect((await recordAlphaWealthTest('s1', { test_id: 't1', e_value: 200, alpha_spend: 0.01 })).ok).toBe(true);
    mockJsonFetch(400, { message: 'bad alpha' });
    expect(await recordAlphaWealthTest('s1', { test_id: 't1', e_value: 1, alpha_spend: 0.9 })).toEqual({ ok: false, error: 'bad alpha' });
    mockJsonFetch(500, {});
    expect(await recordAlphaWealthTest('s1', { test_id: 't1', e_value: 1, alpha_spend: 0.01 })).toEqual({ ok: false, error: 'HTTP 500' });
    mockRejectFetch('fail');
    expect(await recordAlphaWealthTest('s1', { test_id: 't1', e_value: 1, alpha_spend: 0.01 })).toEqual({ ok: false, error: 'Alpha-wealth test failed' });

    mockJsonFetch(200, { diff: { claim_class: 'confirmatory' } });
    expect((await checkProtocolDiff('s1', { preregistration_id: 'p1', executed_spec: {} })).ok).toBe(true);
    mockJsonFetch(404, { error: 'missing' });
    expect(await checkProtocolDiff('s1', { preregistration_id: 'p1', executed_spec: {} })).toEqual({ ok: false, error: 'missing' });
    mockRejectFetch(new Error('diff net'));
    expect(await checkProtocolDiff('s1', { preregistration_id: 'p1', executed_spec: {} })).toEqual({ ok: false, error: 'diff net' });

    mockJsonFetch(200, { verdict: { eligible: true } });
    expect((await runConfirmatoryCheck('s1', {})).ok).toBe(true);
    mockJsonFetch(400, {});
    expect(await runConfirmatoryCheck('s1', {})).toEqual({ ok: false, error: 'HTTP 400' });
    mockRejectFetch('oops');
    expect(await runConfirmatoryCheck('s1', {})).toEqual({ ok: false, error: 'Confirmatory check failed' });

    mockJsonFetch(200, { ebh: { rejected_indices: [0] } });
    expect((await runStoppedEBH('s1', { e_values: [50], alpha: 0.05 })).ok).toBe(true);
    mockJsonFetch(400, { message: 'empty' });
    expect(await runStoppedEBH('s1', { e_values: [], alpha: 0.05 })).toEqual({ ok: false, error: 'empty' });
    mockRejectFetch(new Error('ebh err'));
    expect(await runStoppedEBH('s1', { e_values: [1], alpha: 0.05 })).toEqual({ ok: false, error: 'ebh err' });
  });

  it('covers synthesizeContradictionExperiments, convertReviewToTasks, and runTasteAudit', async () => {
    mockJsonFetch(200, { specs: [{ id: 'sp1' }] });
    expect(await synthesizeContradictionExperiments('s1', 'd1')).toEqual({ ok: true, specs: [{ id: 'sp1' }] });
    mockJsonFetch(200, {});
    expect(await synthesizeContradictionExperiments('s1')).toEqual({ ok: true, specs: [] });
    mockJsonFetch(404, { error: 'no dispute' });
    expect(await synthesizeContradictionExperiments('s1', 'd1')).toEqual({ ok: false, error: 'no dispute' });
    mockRejectFetch(new Error('contra err'));
    expect(await synthesizeContradictionExperiments('s1')).toEqual({ ok: false, error: 'contra err' });

    mockJsonFetch(200, { tasks: [{ task_id: 'r1' }] });
    expect(await convertReviewToTasks('s1', [])).toEqual({ ok: true, tasks: [{ task_id: 'r1' }] });
    mockJsonFetch(200, {});
    expect(await convertReviewToTasks('s1', [])).toEqual({ ok: true, tasks: [] });
    mockJsonFetch(500, {});
    expect(await convertReviewToTasks('s1', [])).toEqual({ ok: false, error: 'HTTP 500' });
    mockRejectFetch('rev err');
    expect(await convertReviewToTasks('s1', [])).toEqual({ ok: false, error: 'Review-tasks request failed' });

    mockJsonFetch(200, { report: { reliable: true } });
    expect(await runTasteAudit('s1', [])).toEqual({ ok: true, report: { reliable: true } });
    mockJsonFetch(400, { message: 'chosen invalid' });
    expect(await runTasteAudit('s1', [])).toEqual({ ok: false, error: 'chosen invalid' });
    mockRejectFetch('audit err');
    expect(await runTasteAudit('s1', [])).toEqual({ ok: false, error: 'Taste audit failed' });
  });
});

describe('verdict, time, and vault-view helpers', () => {
  it('classifies every tribunal verdict branch', () => {
    expect(classifyTribunalVerdict('Corroborated')).toBe('corroborated');
    expect(classifyTribunalVerdict('Falsified')).toBe('falsified');
    expect(classifyTribunalVerdict('Abstain')).toBe('abstain');
    expect(classifyTribunalVerdict('uncertain')).toBe('contested');
    expect(classifyTribunalVerdict(null)).toBe('contested');
  });

  it('formats elapsed durations and handles invalid/future timestamps', () => {
    const t0 = '2026-12-10T00:00:00Z';
    expect(formatElapsed(t0, Date.parse('2026-12-10T01:02:03Z'))).toBe('01:02:03');
    expect(formatElapsed(t0, Date.parse('2026-12-09T00:00:00Z'))).toBe('00:00:00');
    expect(formatElapsed('not-a-date', Date.now())).toBe('00:00:00');
  });

  it('computes ghost bands and replay frames across edge branches', () => {
    const band = ghostBandHeights(-1.1, 0.05, -1.14, -0.95);
    expect(band.upper).toBeTypeOf('number');
    expect(band.lower).toBeTypeOf('number');
    expect(replayFrame([], 0)).toBeNull();
    expect(replayFrame([{}], 0)).toBeNull();
    const frame = replayFrame(
      [{ event_type: 'prediction', prediction_hash: 'abcdef123456', expected_mean: -1.1, expected_std: 0.01, surprise_z: 0.2, level: 'calm', rho: 0.9 }],
      0,
    );
    expect(frame?.label).toBe('prediction abcdef12');
    expect(frame?.level).toBe('calm');
    const partial = replayFrame([{ rho: 0.5 }], 0);
    expect(partial?.label).toBe('event ????');
    expect(partial?.mean).toBeNull();
  });
});

describe('parseJudgeCases (A-11)', () => {
  const base = Array.from({ length: 10 }, (_, i) => ({
    id: `c${i}`,
    chosen: i % 2 ? 'B' : 'A',
    a_position: i % 3 ? 'first' : 'second',
    a_labeled_expert: i % 2 === 0,
    ...(i < 5 ? { human_choice: i % 2 ? 'B' : 'A' } : {}),
  }));

  it('refuses empty input with guidance instead of auditing a fixture', () => {
    expect(parseJudgeCases('').error).toContain('Paste at least 10');
  });

  it('refuses fewer than 10 cases', () => {
    expect(parseJudgeCases(JSON.stringify(base.slice(0, 9))).error).toContain('at least 10 cases');
  });

  it('refuses fewer than 5 human labels', () => {
    const unlabeled = base.map((c) => ({ ...c, human_choice: undefined }));
    expect(parseJudgeCases(JSON.stringify(unlabeled)).error).toContain('at least 5 human-labelled');
  });

  it('accepts 10 cases with 5 labels', () => {
    const out = parseJudgeCases(JSON.stringify(base));
    expect(out.error).toBeNull();
    expect(out.cases).toHaveLength(10);
    expect(out.labels).toBe(5);
  });

  it('refuses invalid field values', () => {
    expect(parseJudgeCases(JSON.stringify([{ ...base[0], chosen: 'X' }])).error).toContain('chosen');
    expect(parseJudgeCases(JSON.stringify([{ ...base[0], a_position: 'middle' }])).error).toContain('a_position');
    expect(parseJudgeCases(JSON.stringify([{ ...base[0], human_choice: 'C' }])).error).toContain('human_choice');
  });

  it('refuses non-JSON and non-array input', () => {
    expect(parseJudgeCases('{bad').error).toContain('valid JSON');
    expect(parseJudgeCases('{"a":1}').error).toContain('JSON array');
  });
});
