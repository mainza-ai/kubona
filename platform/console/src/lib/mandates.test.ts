import { describe, it, expect, vi } from 'vitest';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import {
  computeCanonicalPayload,
  canonicalJobBinding,
  createSignedSpendMandate,
  createSignedSpendMandateWithCustody,
  peekSessionPubkeyHex,
  verifySpendMandateLocally,
  signLoginChallenge,
  signLoginChallengeWithCustody,
  signDiscoveryClaimWithCustody,
  signManuscriptWithCustody,
  verifyMissionReportLocally,
  type SpendMandate,
} from './mandates';
import * as custody from './custody';
import * as ed from '@noble/ed25519';

// Cross-language fixture: produced once with @noble/ed25519 over the exact
// canonical string below. The mirror test in Go (mandates package,
// TestCrossLanguageMandateVector) verifies the same public key and signature
// bytes with crypto/ed25519 — together they prove the browser signer and the
// Go verifier agree byte-for-byte. Ed25519 is deterministic, so this vector
// is stable.
const VECTOR = {
  tenantId: 'tenant-vector',
  jobHash: 'jobhash-vector',
  maxBudgetUsd: 25.5,
  expiryIso: '2030-01-01T00:00:00Z',
  publicKeyHex: 'c99aff667c7578056bd7d4590df92bf2ae108a6a7f33dd52384a83bf325f0269',
  signatureHex:
    'ea6a9a67b22c82be13f918e22824d1fd7d8f4f6e70a51f14f19112782dbc9e6e2075ba41c3c141955f24278e1cb6b8e0f643fdd0ddc0bc818412e7ed5d97570e',
};

describe('mandate canonical payload (must match Go %.4f + RFC3339)', () => {
  it('formats the exact canonical string Go signs', () => {
    const bytes = computeCanonicalPayload(
      VECTOR.tenantId,
      VECTOR.jobHash,
      VECTOR.maxBudgetUsd,
      VECTOR.expiryIso
    );
    expect(new TextDecoder().decode(bytes)).toBe(
      'tenant-vector:jobhash-vector:25.5000:2030-01-01T00:00:00Z'
    );
  });

  it('verifies the fixed cross-language fixture signature', () => {
    const mandate: SpendMandate = {
      tenant_id: VECTOR.tenantId,
      job_hash: VECTOR.jobHash,
      max_budget_usd: VECTOR.maxBudgetUsd,
      expiry_timestamp: VECTOR.expiryIso,
      public_key_hex: VECTOR.publicKeyHex,
      signature_hex: VECTOR.signatureHex,
    };
    expect(verifySpendMandateLocally(mandate)).toBe(true);
  });

  it('rejects a tampered budget without re-signing', () => {
    const mandate: SpendMandate = {
      tenant_id: VECTOR.tenantId,
      job_hash: VECTOR.jobHash,
      max_budget_usd: 999.0,
      expiry_timestamp: VECTOR.expiryIso,
      public_key_hex: VECTOR.publicKeyHex,
      signature_hex: VECTOR.signatureHex,
    };
    expect(verifySpendMandateLocally(mandate)).toBe(false);
  });

  it('round-trips a freshly signed mandate', () => {
    const mandate = createSignedSpendMandate({ tenantId: 't', jobHash: 'j', maxBudgetUsd: 10 });
    expect(verifySpendMandateLocally(mandate)).toBe(true);
    expect(mandate.expiry_timestamp).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/);
  });
});

describe('canonical job binding v1 (must match Go CanonicalJobBinding)', () => {
  const QASM = 'OPENQASM 2.0;\nqreg q[1];\n';
  it('computes the fixed cross-language vector', () => {
    expect(canonicalJobBinding('sess-vec', QASM)).toBe(
      '67cc6d01173411aecf553a038cc9873a15779416dafd58a30e3c15a98c63bbfb'
    );
  });
  it('rebinds on session, program, or type change', () => {
    const base = canonicalJobBinding('sess-vec', QASM);
    expect(canonicalJobBinding('sess-other', QASM)).not.toBe(base);
    expect(canonicalJobBinding('sess-vec', QASM + 'h q[0];\n')).not.toBe(base);
    expect(canonicalJobBinding('sess-vec', QASM, 'mitigate')).not.toBe(base);
  });
});

describe('signLoginChallenge (A4 Ed25519 login challenge)', () => {
  it('signs kubona-auth/v1 login <nonce> deterministically with Ed25519', () => {
    const secretKey = ed.etc.hexToBytes('01'.repeat(32));
    const publicKey = ed.getPublicKey(secretKey);
    const nonce = 'deadbeef0123456789abcdef01234567';
    const { pubkey_hex, signature_hex } = signLoginChallenge(nonce, { secretKey, publicKey });
    expect(pubkey_hex).toBe(ed.etc.bytesToHex(publicKey));
    const msg = new TextEncoder().encode(`kubona-auth/v1 login ${nonce}`);
    expect(
      ed.verify(ed.etc.hexToBytes(signature_hex), msg, publicKey)
    ).toBe(true);
    // Domain separation: does not verify under a different nonce or prefix
    const wrongMsg = new TextEncoder().encode(`kubona-tenant-admin/v1 ${nonce}`);
    expect(
      ed.verify(ed.etc.hexToBytes(signature_hex), wrongMsg, publicKey)
    ).toBe(false);
  });
});

describe('verifyMissionReportLocally (P0.3 cryptographic mission report verification)', () => {
  const secretKey = ed.etc.hexToBytes('22'.repeat(32));
  const publicKey = ed.getPublicKey(secretKey);
  const pubHex = ed.etc.bytesToHex(publicKey);

  function signReport(payload: Record<string, unknown>): Record<string, unknown> {
    const canonical = JSON.stringify(
      Object.fromEntries(Object.keys(payload).sort().map((k) => [k, payload[k]])),
    );
    const bytes = new TextEncoder().encode(canonical);
    const sigHex = ed.etc.bytesToHex(ed.sign(bytes, secretKey));
    return {
      ...payload,
      signed: true,
      signer_pubkey_hex: pubHex,
      signature_hex: sigHex,
    };
  }

  it('verifies a valid Ed25519 mission report against a pinned key', () => {
    const rep = signReport({
      domain: 'qec',
      measured_steps: 2,
      mission_id: 'mis_test_1',
      status: 'aborted',
    });
    const res = verifyMissionReportLocally(rep, pubHex);
    expect(res.status).toBe('verified');
    if (res.status === 'verified') {
      expect(res.keyPinned).toBe(true);
      expect(res.pubkeyHex).toBe(pubHex);
    }
  });

  it('rejects a forged signed=true boolean with bogus signature', () => {
    const res = verifyMissionReportLocally({
      mission_id: 'mis_fake',
      signed: true,
      signature_hex: '00'.repeat(64),
      signer_pubkey_hex: pubHex,
    }, pubHex);
    expect(res.status).toBe('invalid');
  });

  it('rejects a tampered payload without re-signing', () => {
    const rep = signReport({
      domain: 'qec',
      measured_steps: 1,
      mission_id: 'mis_tamper',
      status: 'aborted',
    });
    rep.measured_steps = 99;
    const res = verifyMissionReportLocally(rep, pubHex);
    expect(res.status).toBe('invalid');
  });

  it('rejects a valid signature from an unpinned signer key', () => {
    const rep = signReport({
      domain: 'qec',
      measured_steps: 1,
      mission_id: 'mis_wrong_key',
      status: 'aborted',
    });
    const otherPubHex = ed.etc.bytesToHex(ed.getPublicKey(ed.etc.hexToBytes('33'.repeat(32))));
    const res = verifyMissionReportLocally(rep, otherPubHex);
    expect(res.status).toBe('invalid');
  });

  it('returns unsigned for null or unsigned reports and invalid for malformed signatures', () => {
    expect(verifyMissionReportLocally(null)).toEqual({ status: 'unsigned' });
    expect(verifyMissionReportLocally({ signed: false })).toEqual({ status: 'unsigned' });
    expect(verifyMissionReportLocally({ signed: true, signer_pubkey_hex: 'ab', signature_hex: 'cd' })).toEqual({
      status: 'invalid',
      reason: 'missing or malformed Ed25519 signature/pubkey',
    });
  });

  it('verifies nested objects/arrays, report_sha256, and historical Go HTML-escaped <, >, & payloads', () => {
    const payload = {
      domain: 'qec',
      goal: 'check LER < 1e-3 & fidelity > 0.99',
      meta: { b: 2, a: 1, omitted: undefined },
      steps: [{ z: 1, a: 0 }],
    };
    // Canonical JSON with nested sorted keys
    const rawJson = JSON.stringify({
      domain: 'qec',
      goal: 'check LER < 1e-3 & fidelity > 0.99',
      meta: { a: 1, b: 2 },
      steps: [{ a: 0, z: 1 }],
    });
    const escapedJson = rawJson
      .replace(/</g, '\\u003c')
      .replace(/>/g, '\\u003e')
      .replace(/&/g, '\\u0026');
    const escapedBytes = new TextEncoder().encode(escapedJson);
    const escapedHash = bytesToHex(sha256(escapedBytes));
    const escapedSig = ed.etc.bytesToHex(ed.sign(escapedBytes, secretKey));

    const verifiedEscaped = verifyMissionReportLocally({
      ...payload,
      signed: true,
      signer_pubkey_hex: pubHex,
      signature_hex: escapedSig,
      report_sha256: escapedHash,
    });
    expect(verifiedEscaped).toEqual({
      status: 'verified',
      pubkeyHex: pubHex,
      sha256: escapedHash,
      keyPinned: false,
    });

    // SHA-256 mismatch path
    const badHash = verifyMissionReportLocally({
      ...payload,
      signed: true,
      signer_pubkey_hex: pubHex,
      signature_hex: escapedSig,
      report_sha256: 'ff'.repeat(32),
    });
    expect(badHash).toEqual({ status: 'invalid', reason: 'report SHA-256 mismatch' });

    // Malformed hex throws inside try/catch
    const badHex = verifyMissionReportLocally({
      mission_id: 'm1',
      signed: true,
      signer_pubkey_hex: 'z'.repeat(64),
      signature_hex: 'z'.repeat(128),
    });
    expect(badHex).toEqual({ status: 'invalid', reason: 'signature verification threw' });
  });
});

describe('mandate validation, session pubkey, and custody signers', () => {
  it('validates required fields and handles malformed hex in verifySpendMandateLocally', () => {
    expect(() => createSignedSpendMandate({ tenantId: '', jobHash: 'j', maxBudgetUsd: 5 })).toThrow(/tenant_id/);
    expect(() => createSignedSpendMandate({ tenantId: 't', jobHash: ' ', maxBudgetUsd: 5 })).toThrow(/job_hash/);
    expect(() => createSignedSpendMandate({ tenantId: 't', jobHash: 'j', maxBudgetUsd: 0 })).toThrow(/maxBudgetUsd/);
    expect(() => createSignedSpendMandate({ tenantId: 't', jobHash: 'j', maxBudgetUsd: Number.NaN })).toThrow(/maxBudgetUsd/);

    expect(peekSessionPubkeyHex()).toMatch(/^[0-9a-f]{64}$/);
    expect(verifySpendMandateLocally({
      tenant_id: 't',
      job_hash: 'j',
      max_budget_usd: 1,
      expiry_timestamp: '2030-01-01T00:00:00Z',
      public_key_hex: 'not-hex',
      signature_hex: 'not-hex',
    })).toBe(false);
  });

  it('emits dual Ed25519+ML-DSA-65 discovery claim fields when custody exposes an ML key', async () => {
    const ops = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32),
      signature: new Uint8Array(64).fill(7),
    });
    const dualSpy = vi.spyOn(custody, 'signDualWithCustody').mockResolvedValue({
      dual_signature: {
        v: 1, type: 'kubona.signature', domain: 'kubona:discovery-claim-v1:' + 'cc'.repeat(32),
        digest: 'sha384:x', alg: ['Ed25519', 'ML-DSA-65'], kid: 'ed25519:' + 'aa'.repeat(8),
        sigs: { Ed25519: 'AA==', 'ML-DSA-65': 'BB==' },
      },
      kid: 'ed25519:' + 'aa'.repeat(8),
      mlDsaPublicKeyHex: 'CC'.repeat(32),
    });
    try {
      const claim = await signDiscoveryClaimWithCustody('c1', 'sha1', 'gates1');
      expect(claim.alg).toEqual(['Ed25519', 'ML-DSA-65']);
      expect(claim.kid).toBe('ed25519:' + 'aa'.repeat(8));
      expect(claim.mldsa_pubkey_hex).toBe('cc'.repeat(32));
      expect((claim.dual_signature as Record<string, unknown>).domain).toContain('kubona:discovery-claim-v1:');
    } finally {
      ops.mockRestore();
      dualSpy.mockRestore();
    }
  });

  it('emits dual Ed25519+ML-DSA-65 manuscript signoff fields when custody exposes an ML key', async () => {
    const ops = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32),
      signature: new Uint8Array(64).fill(7),
    });
    const dualSpy = vi.spyOn(custody, 'signDualWithCustody').mockResolvedValue({
      dual_signature: {
        v: 1, type: 'kubona.signature', domain: 'kubona:manuscript-signoff-v1:' + 'bb'.repeat(32),
        digest: 'sha384:x', alg: ['Ed25519', 'ML-DSA-65'], kid: 'ed25519:' + 'aa'.repeat(8),
        sigs: { Ed25519: 'AA==', 'ML-DSA-65': 'BB==' },
      },
      kid: 'ed25519:' + 'aa'.repeat(8),
      mlDsaPublicKeyHex: 'BB'.repeat(32),
    });
    try {
      const ms = await signManuscriptWithCustody('s1', 'm1', 'hash1', '2030-01-01T00:00:00Z');
      expect(ms.alg).toEqual(['Ed25519', 'ML-DSA-65']);
      expect(ms.kid).toBe('ed25519:' + 'aa'.repeat(8));
      expect(ms.mldsa_pubkey_hex).toBe('bb'.repeat(32));
      expect((ms.dual_signature as Record<string, unknown>).domain).toContain('kubona:manuscript-signoff-v1:');
    } finally {
      ops.mockRestore();
      dualSpy.mockRestore();
    }
  });

  it('emits dual Ed25519+ML-DSA-65 login challenge fields when custody exposes an ML key', async () => {
    const ops = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32),
      signature: new Uint8Array(64).fill(7),
    });
    const dualSpy = vi.spyOn(custody, 'signDualWithCustody').mockResolvedValue({
      dual_signature: {
        v: 1, type: 'kubona.signature', domain: 'kubona:auth-login-v1:' + 'cc'.repeat(32),
        digest: 'sha384:x', alg: ['Ed25519', 'ML-DSA-65'], kid: 'ed25519:' + 'aa'.repeat(8),
        sigs: { Ed25519: 'AA==', 'ML-DSA-65': 'BB==' },
      },
      kid: 'ed25519:' + 'aa'.repeat(8),
      mlDsaPublicKeyHex: 'CC'.repeat(32),
    });
    try {
      const login = await signLoginChallengeWithCustody('nonce-dual');
      expect(login.pubkey_hex).toBe('aa'.repeat(32));
      expect(login.alg).toEqual(['Ed25519', 'ML-DSA-65']);
      expect(login.kid).toBe('ed25519:' + 'aa'.repeat(8));
      expect(login.mldsa_pubkey_hex).toBe('cc'.repeat(32));
      expect((login.dual_signature as Record<string, unknown>).domain).toContain('kubona:auth-login-v1:');
    } finally {
      ops.mockRestore();
      dualSpy.mockRestore();
    }
  });

  it('emits dual Ed25519+ML-DSA-65 spend mandate fields when custody exposes an ML key', async () => {
    const ops = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32),
      signature: new Uint8Array(64).fill(7),
    });
    const dualSpy = vi.spyOn(custody, 'signDualWithCustody').mockResolvedValue({
      dual_signature: {
        v: 1, type: 'kubona.signature', domain: 'kubona:spend-mandate-v1:' + 'cc'.repeat(32),
        digest: 'sha384:x', alg: ['Ed25519', 'ML-DSA-65'], kid: 'ed25519:' + 'aa'.repeat(8),
        sigs: { Ed25519: 'AA==', 'ML-DSA-65': 'BB==' },
      },
      kid: 'ed25519:' + 'aa'.repeat(8),
      mlDsaPublicKeyHex: 'CC'.repeat(32),
    });
    try {
      const mandate = await createSignedSpendMandateWithCustody({ tenantId: 't1', jobHash: 'h1', maxBudgetUsd: 2.5 });
      expect(mandate.alg).toEqual(['Ed25519', 'ML-DSA-65']);
      expect(mandate.kid).toBe('ed25519:' + 'aa'.repeat(8));
      expect(mandate.mldsa_pubkey_hex).toBe('cc'.repeat(32));
      expect((mandate.dual_signature as Record<string, unknown>).domain).toContain('kubona:spend-mandate-v1:');
    } finally {
      ops.mockRestore();
      dualSpy.mockRestore();
    }
  });

  it('signs login challenges, spend mandates, discovery claims, and manuscripts via custody', async () => {
    const spy = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32),
      signature: new Uint8Array(64).fill(7),
    });
    try {
      const login = await signLoginChallengeWithCustody('nonce-1');
      expect(login.pubkey_hex).toBe('aa'.repeat(32));
      expect(login.signature_hex).toBe('07'.repeat(64));

      await expect(createSignedSpendMandateWithCustody({ tenantId: '', jobHash: 'j', maxBudgetUsd: 1 })).rejects.toThrow(/tenant_id/);
      await expect(createSignedSpendMandateWithCustody({ tenantId: 't', jobHash: '', maxBudgetUsd: 1 })).rejects.toThrow(/job_hash/);
      await expect(createSignedSpendMandateWithCustody({ tenantId: 't', jobHash: 'j', maxBudgetUsd: -1 })).rejects.toThrow(/maxBudgetUsd/);

      const mandate = await createSignedSpendMandateWithCustody({ tenantId: 't1', jobHash: 'h1', maxBudgetUsd: 4.5, ttlSeconds: 60 });
      expect(mandate.public_key_hex).toBe('aa'.repeat(32));
      expect(mandate.signature_hex).toBe('07'.repeat(64));

      const claim = await signDiscoveryClaimWithCustody('c1', 'sha1', 'gates1');
      expect(claim.operator_pubkey_hex).toBe('aa'.repeat(32));

      const ms = await signManuscriptWithCustody(' s1 ', ' m1 ', ' hash1 ', ' 2030-01-01T00:00:00.123Z ');
      expect(ms.expiry).toBe('2030-01-01T00:00:00Z');
      expect(ms.signer_pubkey_hex).toBe('aa'.repeat(32));
    } finally {
      spy.mockRestore();
    }
  });
});
