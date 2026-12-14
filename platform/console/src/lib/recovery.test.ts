import { describe, it, expect } from 'vitest';
import { openRecovery, recoveryFilename, sealRecovery, validateRecoveryEnvelope } from './recovery';

describe('recovery envelope', () => {
  it('round-trips PKCS#8 and refuses a wrong passphrase / malformed envelope', async () => {
    const pair = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
    const pkcs8 = await crypto.subtle.exportKey('pkcs8', pair.privateKey);
    await expect(sealRecovery(pkcs8, 'short', 'lab-a', 'ab'.repeat(32))).rejects.toThrow(/12 characters/);

    const env = await sealRecovery(pkcs8, 'correct horse battery staple', 'lab-a', 'ab'.repeat(32));
    const opened = await openRecovery(env, 'correct horse battery staple');
    expect(new Uint8Array(opened)).toEqual(new Uint8Array(pkcs8));
    await expect(openRecovery(env, 'wrong passphrase')).rejects.toThrow(/invalid/);

    expect(() => validateRecoveryEnvelope(null)).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, version: 2 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, tenant_id: 123 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, public_key_hex: null })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, kdf: 'SCRYPT' })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, iterations: 1000 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, salt_b64: 1 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, iv_b64: 1 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, ciphertext_b64: 1 })).toThrow();
    expect(() => validateRecoveryEnvelope({ ...env, created_at: 1 })).toThrow();

    expect(recoveryFilename('lab-a', 'abcdef0123456789')).toBe('kubona-recovery-lab-a-abcdef012345.json');
  });
});
