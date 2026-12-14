import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  fetchIBMStatus,
  launchPESHardware,
  launchQAOAHardware,
  launchQECHardware,
  launchSpinChainHardware,
  launchVQEHardware,
  preparePESHardware,
  prepareQAOAHardware,
  prepareQECHardware,
  prepareSpinChainHardware,
  prepareVQEHardware,
  runHardwarePreflight,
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

describe('IBM Heron status, ISA preflight, QEC hardware & mitigation helpers', () => {
  it('fetches IBM status with optional backend filter and degrades to null on error', async () => {
    const urls: string[] = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      urls.push(String(input));
      return ok({ ok: true, plan: 'open', is_free_plan: true, usage_remaining_seconds: 15, backends: [] });
    });
    const st1 = await fetchIBMStatus();
    const st2 = await fetchIBMStatus('ibm_fez');
    expect(st1?.plan).toBe('open');
    expect(st2?.usage_remaining_seconds).toBe(15);
    expect(urls[1]).toContain('?backend=ibm_fez');

    vi.stubGlobal('fetch', async () => bad(503, {}));
    expect(await fetchIBMStatus()).toBeNull();

    vi.stubGlobal('fetch', async () => { throw new Error('offline'); });
    expect(await fetchIBMStatus()).toBeNull();
  });

  it('runs zero-spend ISA hardware preflight and propagates refusals', async () => {
    const bodies = capture(() => ok({ success: true, dry_run: true, backend: 'ibm_fez', isa_two_qubit_gates: 4, isa_depth: 12, physical_layout: [5, 6] }));
    const res = await runHardwarePreflight({ session_id: 's1', source_job_id: 'j1', backend: 'ibm_fez', shots: 1024 });
    expect(res.isa_two_qubit_gates).toBe(4);
    expect(bodies[0]).toMatchObject({ session_id: 's1', backend: 'ibm_fez' });

    capture(() => bad(400, { error: 'missing qasm' }));
    await expect(runHardwarePreflight({ session_id: 's1' })).rejects.toThrow('missing qasm');
    capture(() => bad(502, {}));
    await expect(runHardwarePreflight({ session_id: 's1' })).rejects.toThrow('hardware preflight refused (HTTP 502)');
  });

  it('prepares and launches QEC hardware and carries mitigation on spin-chain & QAOA', async () => {
    const bodies = capture(() => ok({ binding: 'bind-qec', spec: { code_name: 'steane_7_1_3' } }));
    const prep = await prepareQECHardware({
      sessionId: 's1', codeName: 'steane_7_1_3', n: 7, k: 1, d: 3, rounds: 2,
      backend: 'ibm_fez', shots: 1024, qasm: 'OPENQASM 2.0;', deferred: true,
    });
    expect(prep.binding).toBe('bind-qec');
    expect(bodies[0]).toMatchObject({ code_name: 'steane_7_1_3', deferred: true, qasm: 'OPENQASM 2.0;' });

    await prepareSpinChainHardware('s1', 'j-spin', 'ibm_fez', 1024, 'CDR');
    await prepareSpinChainHardware('s1', 'j-spin', 'ibm_fez', 1024, true);
    await prepareQAOAHardware('s1', 'j-qaoa', 'ibm_fez', 1024, false, 'CVAR');
    await prepareQAOAHardware('s1', 'j-qaoa', 'ibm_fez', 1024, false, true);
    expect(bodies[1]).toMatchObject({ mitigation: 'CDR' });
    expect(bodies[2]).toMatchObject({ mitigation: 'ZNE' });
    expect(bodies[3]).toMatchObject({ mitigation: 'CVAR' });
    expect(bodies[4]).toMatchObject({ mitigation: 'ZNE' });

    const launchBodies = capture(() => ok({ job: { id: 'qec-hw-1', status: 'QUEUED' } }));
    const qecJob = await launchQECHardware({
      sessionId: 's1', codeName: 'steane_7_1_3', n: 7, k: 1, d: 3, rounds: 2,
      backend: 'ibm_fez', shots: 1024, qasm: 'OPENQASM 2.0;', deferred: true,
      mandateRef: 'm1', budgetUsd: 1.0, requestId: 'req-1', jurisdiction: 'ZM',
    });
    expect(qecJob?.id).toBe('qec-hw-1');
    expect(launchBodies[0]).toMatchObject({ mandate_ref: 'm1', deferred: true });

    await launchSpinChainHardware('s1', 'j-spin', 'm1', 'ibm_fez', 1024, 1, 'r1', 'ZM', 'CDR');
    await launchSpinChainHardware('s1', 'j-spin', 'm1', 'ibm_fez', 1024, 1, 'r2', 'ZM', true);
    await launchQAOAHardware('s1', 'j-qaoa', 'm1', 'ibm_fez', 1024, 1, 'r3', 'ZM', false, 'M3');
    await launchQAOAHardware('s1', 'j-qaoa', 'm1', 'ibm_fez', 1024, 1, 'r4', 'ZM', false, true);
    expect(launchBodies[1]).toMatchObject({ mitigation: 'CDR' });
    expect(launchBodies[2]).toMatchObject({ mitigation: 'ZNE' });
    expect(launchBodies[3]).toMatchObject({ mitigation: 'M3' });
    expect(launchBodies[4]).toMatchObject({ mitigation: 'ZNE' });

    capture(() => bad(400, { message: 'bad qec' }));
    await expect(prepareQECHardware({
      sessionId: 's1', codeName: 'c', n: 7, k: 1, d: 3, rounds: 2, backend: 'ibm_fez', shots: 1024,
    })).rejects.toThrow('bad qec');
    capture(() => bad(500, {}));
    await expect(launchQECHardware({
      sessionId: 's1', codeName: 'c', n: 7, k: 1, d: 3, rounds: 2, backend: 'ibm_fez', shots: 1024,
      mandateRef: 'm1', budgetUsd: 1, requestId: 'r', jurisdiction: 'ZM',
    })).rejects.toThrow('QEC hardware launch refused (HTTP 500)');
  });
});
