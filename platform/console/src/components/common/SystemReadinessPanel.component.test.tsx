import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { SystemReadinessPanel } from './SystemReadinessPanel';

const caps = {
  catalog_digest: 'abc123456789', harnesses: ['vqe'], tools: [],
  flags: { reviewer_configured: true, bridge_connected: true },
  budget: { max_tool_rounds: 4, max_observation_chars: 800 },
};
const fidelity = {
  device_name: 'ibm_heron', predicted_fidelity: 0.97, measured_clifford: 0, probe_run: false,
  decision: 'ADMIT', reason: 'above floor', recommended_action: 'proceed',
};

afterEach(() => vi.unstubAllGlobals());

describe('SystemReadinessPanel in a real browser', () => {
  it('shows capabilities and the fidelity floor result', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      const target = String(url);
      if (target.includes('/api/onboarding/checklist')) {
        return { ok: true, status: 200, json: async () => ({
          ok: true, launch_ready: true, items: [], counts: { ok: 0, warn: 0, action_required: 0 },
          lab_mode: { single_lab_declared: true, single_lab_effective: true },
        }) };
      }
      if (target.includes('/api/crypto/policy')) {
        return { ok: true, status: 200, json: async () => ({
          ok: true,
          policy: { v: 1, type: 'kubona.crypto-policy-pack', policy_path: 'docs/crypto/CRYPTO_POLICY.md', policy_sha256: 'sha256:test', approved: {}, forbidden: [], metadata_required: [], migration_targets: {} },
          cbom: { available: false, error: 'not mounted in fixture', component_count: 0, quantum_status: {}, assets: [] },
        }) };
      }
      if (target.includes('/api/crypto/audit/reports')) {
        return { ok: false, status: 401, json: async () => ({ code: 'unauthorized' }) };
      }
      return { ok: true, status: 200, json: async () => target.includes('/api/fidelity') ? fidelity : caps };
    });
    const screen = await render(<SystemReadinessPanel />);
    await expect.poll(() => document.body.textContent).toContain('abc123456789');
    await screen.getByRole('button', { name: 'Assess' }).click();
    await expect.poll(() => document.body.textContent).toContain('ADMIT');
    expect(document.body.textContent).toContain('0.97');
  });
});
