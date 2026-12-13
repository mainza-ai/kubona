import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  launchPESHardware,
  launchQAOAHardware,
  launchSpinChainHardware,
  launchVQEHardware,
  preparePESHardware,
  prepareQAOAHardware,
  prepareSpinChainHardware,
  prepareVQEHardware,
  settleSessionLoops,
} from './api';

function ok(payload: unknown) {
  return {
    ok: true, status: 200, statusText: 'OK',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

function bad(status: number, payload: unknown) {
  return {
    ok: false, status, statusText: 'Error',
    json: async () => payload, text: async () => JSON.stringify(payload),
    headers: new Headers({ 'Content-Type': 'application/json' }),
  };
}

function capture(responder: (body: Record<string, unknown> | undefined) => ReturnType<typeof ok> | ReturnType<typeof bad>) {
  const bodies: Array<Record<string, unknown> | undefined> = [];
  vi.stubGlobal('fetch', async (_input: RequestInfo | URL, init?: RequestInit) => {
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    bodies.push(body);
    return responder(body);
  });
  return bodies;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('frontier QEM mitigation payloads', () => {
  it('maps boolean and string mitigation into the VQE prepare body', async () => {
    const bodies = capture(() => ok({ binding: 'bind-1', spec: {}, pricing: {} }));
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, true, true);
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, ' zne ');
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'VNCDR', { mitigationScales: [1, 5] });
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'NONE');
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'OFF');
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'CDR', { cdrMode: 'global', ansatzFamily: 'givens' });
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'AUTO', {
      cdrMode: 'per_group', ansatzFamily: 'lucj', liveReadoutCal: true,
      symmetryVerification: true, qwcGrouping: false, enforcePowerGate: true,
    });
    expect(bodies[0]).toMatchObject({ mitigation: 'ZNE', mitigation_scales: [1, 3, 5] });
    expect(bodies[1]).toMatchObject({ mitigation: 'ZNE' });
    expect(bodies[2]).toMatchObject({ mitigation: 'VNCDR', mitigation_scales: [1, 5] });
    expect(bodies[3]).not.toHaveProperty('mitigation');
    expect(bodies[4]).not.toHaveProperty('mitigation');
    expect(bodies[5]).toMatchObject({ mitigation: 'CDR', cdr_mode: 'global', ansatz_family: 'givens' });
    expect(bodies[5]).not.toHaveProperty('mitigation_scales');
    expect(bodies[6]).toMatchObject({
      mitigation: 'AUTO', cdr_mode: 'per_group', ansatz_family: 'lucj', live_readout_cal: true,
      symmetry_verification: true, qwc_grouping: false, enforce_power_gate: true,
    });
  });

  it('applies PEA scales and ignores a CDR mode for a non-CDR method', async () => {
    const bodies = capture(() => ok({ binding: 'bind-1', spec: {} }));
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'PEA');
    await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 4096, false, 'ZNE', { cdrMode: 'global' });
    expect(bodies[0]).toMatchObject({ mitigation: 'PEA', mitigation_scales: [1, 3, 5] });
    expect(bodies[1]).not.toHaveProperty('cdr_mode');
  });

  it('throws the sanitized refusal on prepare and returns the launch job', async () => {
    capture(() => bad(422, { message: 'x'.repeat(400) }));
    await expect(prepareVQEHardware('s1', 'job-1', 'ibm_fez', 1, false)).rejects.toThrow(/^x{280}$/);
    capture(() => bad(503, {}));
    await expect(preparePESHardware('s1', 'job-1', 'ibm_fez', 1, true)).rejects.toThrow('hardware PES prepare refused (HTTP 503)');
    capture(() => bad(503, { error: 'vendor offline' }));
    await expect(launchVQEHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', false, 'false')).rejects.toThrow('vendor offline');
    capture(() => bad(500, {}));
    await expect(launchPESHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', 'false')).rejects.toThrow('hardware PES launch refused (HTTP 500)');
    capture(() => bad(500, {}));
    await expect(prepareSpinChainHardware('s1', 'job-1', 'ibm_fez', 1)).rejects.toThrow('hardware prepare refused (HTTP 500)');
    capture(() => bad(500, {}));
    await expect(launchSpinChainHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US')).rejects.toThrow('hardware launch refused (HTTP 500)');
    capture(() => bad(500, {}));
    await expect(prepareQAOAHardware('s1', 'job-1', 'ibm_fez', 1, false)).rejects.toThrow('QAOA hardware prepare refused (HTTP 500)');
    capture(() => bad(500, {}));
    await expect(launchQAOAHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', false)).rejects.toThrow('QAOA hardware launch refused (HTTP 500)');
  });

  it('returns a null launch job when the contract omits one', async () => {
    capture(() => ok({ ok: true }));
    expect(await launchVQEHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', false)).toBeNull();
    expect(await launchPESHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', false)).toBeNull();
    expect(await launchSpinChainHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US')).toBeNull();
    expect(await launchQAOAHardware('s1', 'job-1', 'm', 'ibm_fez', 1, 1, 'r', 'US', false)).toBeNull();
  });

  it('falls back to default mitigation scales and empty spec fields', async () => {
    const bodies = capture(() => ok({ binding: '', spec: undefined }));
    const result = await prepareVQEHardware('s1', 'job-1', 'ibm_fez', 1, true, 'PEA', { mitigationScales: [] });
    expect(bodies[0]).toMatchObject({ mitigation_scales: [1, 3, 5] });
    expect(result).toEqual({ binding: '', spec: {}, pricing: undefined });
  });
});

describe('settleSessionLoops error fallbacks', () => {
  it('prefers message, then error, then raw text, then the status fallback', async () => {
    vi.stubGlobal('fetch', async () => bad(409, { message: 'already settled' }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: false, error: 'already settled' });
    vi.stubGlobal('fetch', async () => bad(409, { error: 'loop busy' }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: false, error: 'loop busy' });
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 409, statusText: 'Conflict',
      json: async () => { throw new SyntaxError('x'); },
      text: async () => 'raw refusal text',
      headers: new Headers(),
    }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: false, error: 'raw refusal text' });
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 409, statusText: 'Conflict',
      json: async () => { throw new SyntaxError('x'); },
      text: async () => '',
      headers: new Headers(),
    }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: false, error: 'settle failed (409)' });
  });

  it('returns the settled loop ids on success', async () => {
    vi.stubGlobal('fetch', async () => ok({ settled: ['lp-1'], session_id: 's1' }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: true, settled: ['lp-1'] });
    vi.stubGlobal('fetch', async () => ok({ settled: undefined, session_id: 's1' }));
    expect(await settleSessionLoops('s1')).toEqual({ ok: true, settled: [] });
  });
});
