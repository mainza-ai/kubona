import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import { userEvent } from 'vitest/browser';
import React from 'react';
import { CryptoAuditPanel } from './CryptoAuditPanel';

const posture = {
  ok: true,
  policy: {
    v: 1, type: 'kubona.crypto-policy-pack', policy_path: 'docs/crypto/CRYPTO_POLICY.md',
    policy_sha256: 'sha256:abc123',
    approved: { signatures: ['Ed25519', 'ML-DSA-65'], envelope_kem: ['X25519+ML-KEM-768'] },
    forbidden: ['MD5', 'SHA-1'],
    metadata_required: ['v', 'alg', 'kid'],
    migration_targets: { classical_signature_disallowed_after: '2030' },
  },
  cbom: {
    available: true, bom_format: 'CycloneDX', spec_version: '1.7', component_count: 2,
    quantum_status: { 'quantum-vulnerable': 2 },
    asset_types: { algorithm: 2 },
    assets: [
      { name: 'Ed25519', ref: 'crypto-alg-ed25519', asset_type: 'algorithm', primitive: 'signature', quantum_status: 'quantum-vulnerable' },
      { name: 'ML-DSA-65', ref: 'crypto-alg-mldsa65', asset_type: 'algorithm', primitive: 'signature', quantum_status: 'pq' },
    ],
  },
};

const reports = {
  ok: true,
  reports: [{ report_id: 'car_abc123', created_at: '2026-12-16T00:00:00Z', report_sha256: 'abcdef0123456789', signature_verified: true }],
  latest: {
    report_id: 'car_abc123', created_at: '2026-12-16T00:00:00Z', report_sha256: 'abcdef0123456789',
    signature_verified: true, signed: true, signature_kid: 'auditor-1', ledger_event_id: 42,
    summary: { critical: 0, high: 1, medium: 0, low: 0, coverage_gaps: 1 },
    cbom_diff: { discovered_algorithms: ['Ed25519'], unregistered_in_cbom: ['X25519'] },
    findings: [{
      id: 'CA-0001', rule_id: 'CA003', rule: 'signature.classical-only', severity: 'high',
      location: { file: 'server/auth.go', line: 42 },
      remediation: 'Dual-sign with Ed25519 + ML-DSA-65.',
    }],
    coverage_gaps: ['binary.bin: binary content'],
  },
};

afterEach(() => vi.unstubAllGlobals());

describe('CryptoAuditPanel', () => {
  it('renders policy, CBOM posture, and verified findings table', async () => {
    vi.stubGlobal('fetch', async (url: string) => ({
      ok: true, status: 200,
      json: async () => (String(url).includes('/api/crypto/audit/reports') ? reports : posture),
    }));
    await render(<CryptoAuditPanel />);
    await expect.poll(() => document.body.textContent).toContain('sha256:abc123');
    expect(document.body.textContent).toContain('quantum-vulnerable: 2');
    expect(document.body.textContent).toContain('dual-signature verified');
    expect(document.body.textContent).toContain('CA-0001');
    expect(document.body.textContent).toContain('server/auth.go:42');
    expect(document.body.textContent).toContain('Download JSON');
  });

  it('explains missing CBOM and unauthenticated report list honestly', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (String(url).includes('/api/crypto/policy')) {
        return { ok: true, status: 200, json: async () => ({ ...posture, cbom: { available: false, error: 'CBOM not mounted', component_count: 0, quantum_status: {}, assets: [] } }) };
      }
      return { ok: false, status: 401, json: async () => ({ code: 'unauthorized', message: 'session required' }) };
    });
    await render(<CryptoAuditPanel />);
    await expect.poll(() => document.body.textContent).toContain('CBOM not mounted');
    expect(document.body.textContent).toContain('Stored reports require a signed-in session or operator token');
  });


  it('handles no stored reports, empty findings, download, and failure paths', async () => {
    let calls = 0;
    const created: Blob[] = [];
    vi.stubGlobal('URL', Object.assign(URL, {
      createObjectURL: vi.fn((blob: Blob) => { created.push(blob); return 'blob:test'; }),
      revokeObjectURL: vi.fn(),
    }));
    vi.stubGlobal('fetch', async (url: string) => {
      if (String(url).includes('/api/crypto/policy')) {
        calls++;
        if (calls === 1) {
          return { ok: true, status: 200, json: async () => ({
            ...posture,
            cbom: { ...posture.cbom, quantum_status: { hybrid: 1 }, assets: [{ name: 'X25519MLKEM768', quantum_status: 'hybrid' }] },
          }) };
        }
        return { ok: false, status: 503, json: async () => ({}) };
      }
      return { ok: true, status: 200, json: async () => ({
        ok: true,
        reports: [{ report_id: 'car_u', created_at: '2026-12-16T00:00:00Z', report_sha256: 'bb', signature_verified: false }],
        latest: {
          report_id: 'car_u', created_at: '2026-12-16T00:00:00Z', report_sha256: 'bb', signed: true,
          signature_verified: false, summary: { high: 0, coverage_gaps: 0 }, findings: [],
          coverage_gaps: ['big.bin: binary content'],
        },
      }) };
    });
    await render(<CryptoAuditPanel />);
    await expect.poll(() => document.body.textContent).toContain('hybrid: 1');
    expect(document.body.textContent).toContain('signature unverified');
    expect(document.body.textContent).toContain('No findings for the scanned patterns');
    expect(document.body.textContent).toContain('Coverage gaps (1)');
    await expect.poll(() => document.body.textContent).toContain('Download JSON');
    const buttons = Array.from(document.querySelectorAll('button'));
    const downloadBtn = buttons.find((b) => b.textContent?.includes('Download JSON'));
    expect(downloadBtn).toBeTruthy();
    await userEvent.click(downloadBtn as HTMLButtonElement);
    await expect.poll(() => created.length).toBeGreaterThan(0);
    const text = await created[0].text();
    expect(text).toContain('car_u');
    const refreshBtn = buttons.find((b) => b.textContent?.includes('Refresh posture'));
    await userEvent.click(refreshBtn as HTMLButtonElement);
    await expect.poll(() => document.body.textContent).toContain('Crypto policy/CBOM posture is unavailable');
  });

  it('shows empty-report message when authenticated list is empty', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (String(url).includes('/api/crypto/policy')) {
        return { ok: true, status: 200, json: async () => ({
          ...posture,
          cbom: { ...posture.cbom, available: true, quantum_status: {}, assets: [] },
          policy: { ...posture.policy, approved: {}, forbidden: [] },
        }) };
      }
      return { ok: true, status: 200, json: async () => ({ ok: true, reports: [], latest: null }) };
    });
    await render(<CryptoAuditPanel />);
    await expect.poll(() => document.body.textContent).toContain('No audit reports stored yet');
  });


  it('renders unsigned sparse reports with fallback labels and absent summary fields', async () => {
    vi.stubGlobal('fetch', async (url: string) => {
      if (String(url).includes('/api/crypto/policy')) {
        return { ok: true, status: 200, json: async () => ({
          ...posture,
          policy: { ...posture.policy, approved: { signatures: ['Ed25519'] }, forbidden: [] },
          cbom: { available: true, component_count: 1, quantum_status: { pq: 1 }, assets: [{ name: 'ML-DSA-65', quantum_status: 'pq' }] },
        }) };
      }
      return { ok: true, status: 200, json: async () => ({
        ok: true,
        reports: [{ report_id: '', created_at: '2026-12-16T00:00:00Z', report_sha256: 'cc', signature_verified: false }],
        latest: {
          report_id: '', created_at: '2026-12-16T00:00:00Z', report_sha256: 'cc',
          signature_verified: false, signed: false, summary: {}, cbom_diff: {},
          findings: [{ id: 'CA-0009', rule_id: 'CA009', severity: 'novel', location: { file: 'x.go' } }],
        },
      }) };
    });
    vi.stubGlobal('URL', Object.assign(URL, {
      createObjectURL: vi.fn(() => 'blob:sparse'),
      revokeObjectURL: vi.fn(),
    }));
    await render(<CryptoAuditPanel />);
    await expect.poll(() => document.body.textContent).toContain('unsigned');
    expect(document.body.textContent).toContain('critical 0');
    expect(document.body.textContent).toContain('discovered [—]');
    expect(document.body.textContent).toContain('unregistered [none]');
    expect(document.body.textContent).toContain('CA-0009');
    expect(document.body.textContent).toContain('x.go:?');
    expect(document.body.textContent).toContain('—');
    const downloadBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes('Download JSON'));
    await userEvent.click(downloadBtn as HTMLButtonElement);
  });
});
