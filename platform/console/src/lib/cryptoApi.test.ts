import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  fetchCryptoAuditReports,
  fetchCryptoPolicyPosture,
  fetchOnboardingChecklist,
} from './readinessApi';

const policyPayload = {
  ok: true,
  policy: {
    v: 1, type: 'kubona.crypto-policy-pack', policy_path: 'docs/crypto/CRYPTO_POLICY.md',
    policy_sha256: 'sha256:abc',
    approved: { signatures: ['Ed25519', 'ML-DSA-65'] },
    forbidden: ['MD5'], metadata_required: ['v', 'alg', 'kid'],
    migration_targets: { classical_signature_disallowed_after: '2030' },
  },
  cbom: {
    available: true, component_count: 1,
    quantum_status: { 'quantum-vulnerable': 1 }, assets: [{ name: 'Ed25519', quantum_status: 'quantum-vulnerable' }],
  },
};

const reportsPayload = {
  ok: true,
  reports: [{ report_id: 'car_1', created_at: '2026-12-16T00:00:00Z', report_sha256: 'aa', signature_verified: true }],
  latest: null,
};

const checklistPayload = {
  ok: true, launch_ready: true, items: [], counts: { ok: 0, warn: 0, action_required: 0 },
  lab_mode: { single_lab_declared: true, single_lab_effective: true },
};

afterEach(() => vi.unstubAllGlobals());

describe('crypto/onboarding API wrappers', () => {
  it('returns typed posture, reports, and checklist on success', async () => {
    vi.stubGlobal('fetch', vi.fn(async (url: string) => ({
      ok: true, status: 200,
      json: async () => {
        if (String(url).includes('/api/crypto/policy')) return policyPayload;
        if (String(url).includes('/api/crypto/audit/reports')) return reportsPayload;
        return checklistPayload;
      },
    })));
    const posture = await fetchCryptoPolicyPosture();
    expect(posture?.policy.policy_sha256).toBe('sha256:abc');
    const reports = await fetchCryptoAuditReports();
    expect(reports?.reports[0].report_id).toBe('car_1');
    const checklist = await fetchOnboardingChecklist();
    expect(checklist?.launch_ready).toBe(true);
  });

  it('returns null on HTTP refusal, malformed payload, and network error', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: false, status: 401, json: async () => ({}) })));
    expect(await fetchCryptoPolicyPosture()).toBeNull();
    expect(await fetchCryptoAuditReports()).toBeNull();
    expect(await fetchOnboardingChecklist()).toBeNull();

    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, status: 200, json: async () => ({ nope: true }) })));
    expect(await fetchCryptoPolicyPosture()).toBeNull();
    expect(await fetchCryptoAuditReports()).toBeNull();
    expect(await fetchOnboardingChecklist()).toBeNull();

    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('network down'); }));
    expect(await fetchCryptoPolicyPosture()).toBeNull();
    expect(await fetchCryptoAuditReports()).toBeNull();
    expect(await fetchOnboardingChecklist()).toBeNull();
  });
});
