import { describe, it, expect, vi } from 'vitest';
import { grantCanonical, revokeCanonical, signGrant } from './grants';
import * as custody from './custody';

describe('grant canonical payloads', () => {
  it('sorts scopes and truncates expiry to UTC seconds', () => {
    const got = new TextDecoder().decode(grantCanonical('lab-a', 'lab-b', ['write', 'read'], '2030-01-01T00:00:00.999Z'));
    expect(got).toBe('grant|lab-a|lab-b|read,write|2030-01-01T00:00:00Z');
  });

  it('binds revocation to id and reason', () => {
    expect(new TextDecoder().decode(revokeCanonical('g1', 'mistake'))).toBe('grant-revoke|g1|mistake');
  });

  it('includes dual Ed25519+ML-DSA-65 fields when custody exposes an ML key', async () => {
    const ops = vi.spyOn(custody, 'signWithCustody').mockResolvedValue({
      publicKeyHex: 'aa'.repeat(32), signature: new Uint8Array(64).fill(7),
    });
    const dualSpy = vi.spyOn(custody, 'signDualWithCustody').mockResolvedValue({
      dual_signature: {
        v: 1, type: 'kubona.signature', domain: 'kubona:tenant-grant-v1:' + 'dd'.repeat(32),
        digest: 'sha384:x', alg: ['Ed25519', 'ML-DSA-65'], kid: 'ed25519:' + 'aa'.repeat(8),
        sigs: { Ed25519: 'AA==', 'ML-DSA-65': 'BB==' },
      },
      kid: 'ed25519:' + 'aa'.repeat(8), mlDsaPublicKeyHex: 'DD'.repeat(32),
    });
    try {
      const signed = await signGrant('lab-a', 'lab-b', ['read'], '2030-01-01T00:00:00Z');
      expect(signed.alg).toEqual(['Ed25519', 'ML-DSA-65']);
      expect(signed.kid).toBe('ed25519:' + 'aa'.repeat(8));
      expect(signed.mldsa_pubkey_hex).toBe('dd'.repeat(32));
      expect((signed.dual_signature as Record<string, unknown>).domain).toContain('kubona:tenant-grant-v1:');
    } finally {
      ops.mockRestore();
      dualSpy.mockRestore();
    }
  });
});
