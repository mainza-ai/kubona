import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import {
  ALG_ED25519, ALG_MLDSA65, hex, openRecoveryV2, sealRecoveryV2,
  signDual, unhex, verifyDual, verifyLegacyEd25519, type SignatureEnvelope,
} from './index';

describe('crypto facade', () => {
  it('round-trips dual signatures and rejects missing/tampered components', async () => {
    const ed = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
    const ml = (await crypto.subtle.generateKey({ name: 'ML-DSA-65' }, true, ['sign', 'verify'])) as CryptoKeyPair;
    const edPub = new Uint8Array(await crypto.subtle.exportKey('raw', ed.publicKey));
    const mlSpki = new Uint8Array(await crypto.subtle.exportKey('spki', ml.publicKey));
    const mlPub = mlSpki.slice(mlSpki.length - 1952);
    const payload = new TextEncoder().encode('{"run_id":"run-1"}');
    const env = await signDual('kubona:run-manifest:v1', payload, 'rev-1', ed.privateKey, ml.privateKey);
    await expect(verifyDual(env, payload, edPub, mlPub)).resolves.toBeUndefined();
    await expect(verifyDual(env, new TextEncoder().encode('tampered'), edPub, mlPub)).rejects.toThrow();
    const onlyEd = { ...env, alg: [ALG_ED25519], sigs: { [ALG_ED25519]: env.sigs[ALG_ED25519] } };
    await expect(verifyDual(onlyEd, payload, edPub, mlPub)).rejects.toThrow(/dual/);
    const badKind = { ...env, type: 'other' } as unknown as SignatureEnvelope;
    await expect(verifyDual(badKind, payload, edPub, mlPub)).rejects.toThrow();
    // Legacy Ed25519 verification remains explicit and separate.
    const sig = new Uint8Array(await crypto.subtle.sign({ name: 'Ed25519' }, ed.privateKey, payload));
    await expect(verifyLegacyEd25519(edPub, payload, sig)).resolves.toBeUndefined();
    await expect(verifyLegacyEd25519(edPub, new TextEncoder().encode('x'), sig)).rejects.toThrow();
  });

  it('verifies Go-generated cross-language vectors and opens v2 recovery', async () => {
    const vectorsPath = resolve(process.cwd(), '..', 'contracts', 'crypto-vectors.json');
    const vectors = JSON.parse(readFileSync(vectorsPath, 'utf8'));
    const edPub = unhex(vectors.keys.ed25519_public_hex ?? hex(unb64Local(vectors.keys.ed25519_public)));
    const mlPub = unb64Local(vectors.keys.mldsa_public);
    const payload = new TextEncoder().encode(vectors.signature.payload);
    await expect(verifyDual(vectors.signature.envelope, payload, edPub, mlPub)).resolves.toBeUndefined();
    await expect(verifyDual(vectors.signature.python_envelope, payload, edPub, mlPub)).resolves.toBeUndefined();
    await expect(verifyLegacyEd25519(edPub, new TextEncoder().encode('legacy-payload'), unb64Local(vectors.signature.legacy_sig)))
      .resolves.toBeUndefined();

    const pkcs8 = new Uint8Array(64).fill(7);
    const seed = new Uint8Array(32).fill(9);
    const env = await sealRecoveryV2(pkcs8.buffer, seed, 'correct horse battery staple', 'lab-a', 'ab'.repeat(32), 'kid-1');
    expect(env.alg).toEqual([ALG_ED25519, ALG_MLDSA65]);
    expect(env.ciphertext_b64).not.toContain('BwcH');
    const opened = await openRecoveryV2(env, 'correct horse battery staple');
    expect(new Uint8Array(opened.ed25519Pkcs8)).toEqual(pkcs8);
    expect(opened.mlDsa65Seed).toEqual(seed);
    await expect(openRecoveryV2(env, 'wrong passphrase')).rejects.toThrow(/invalid/);
    await expect(openRecoveryV2({ ...env, kid: 'kid-2' }, 'correct horse battery staple')).rejects.toThrow(/invalid/);
    await expect(sealRecoveryV2(pkcs8.buffer, seed, 'short', 'lab-a', 'ab'.repeat(32), 'kid-1')).rejects.toThrow(/12 characters/);
  });
});

function unb64Local(value: string): Uint8Array {
  const s = atob(value);
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
  return out;
}

describe('crypto facade recovery v2 pkcs8 payload', () => {
  it('round-trips an ML-DSA-65 PKCS#8 private key payload and rejects AAD tamper', async () => {
    const pkcs8 = new Uint8Array(48).fill(3);
    const mlPkcs8 = new Uint8Array(96).fill(5);
    const env = await sealRecoveryV2(pkcs8.buffer, mlPkcs8, 'correct horse battery staple', 'lab-b', 'cd'.repeat(32), 'kid-9');
    const opened = await openRecoveryV2(env, 'correct horse battery staple');
    expect(opened.mlDsa65Pkcs8).toBeTruthy();
    expect(new Uint8Array(opened.mlDsa65Pkcs8!)).toEqual(mlPkcs8);
    await expect(openRecoveryV2({ ...env, tenant_id: 'lab-c' }, 'correct horse battery staple')).rejects.toThrow(/invalid/);
  });
});
