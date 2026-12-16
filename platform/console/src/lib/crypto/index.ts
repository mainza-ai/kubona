// Browser/TS cryptographic facade (CRYPTO_POLICY.md §2.3).
//
// Application code calls this module instead of importing @noble/ed25519 or
// node:crypto directly (enforced by scripts/crypto-import-lint.py). Metadata
// and canonical bytes mirror Go pkg/crypto and Python kubona.crypto.

import * as ed from '@noble/ed25519';
import { sha256 as nobleSha256, sha512 as nobleSha512 } from '@noble/hashes/sha2.js';
import {
  bytesToHex as nobleBytesToHex,
  hexToBytes as nobleHexToBytes,
  utf8ToBytes as nobleUtf8ToBytes,
} from '@noble/hashes/utils.js';

export const ALG_ED25519 = 'Ed25519' as const;
export const ALG_MLDSA65 = 'ML-DSA-65' as const;
export const ALG_SLHDSA128S = 'SLH-DSA-SHA2-128s' as const;

export interface SignatureEnvelope {
  v: 1;
  type: 'kubona.signature';
  domain: string;
  digest: string;
  alg: string[];
  kid: string;
  sigs: Record<string, string>;
}

export interface RecoveryEnvelopeV2 {
  version: 2;
  tenant_id: string;
  public_key_hex: string;
  alg: string[];
  kid: string;
  kdf: 'PBKDF2-SHA256';
  iterations: number;
  salt_b64: string;
  iv_b64: string;
  ciphertext_b64: string;
  created_at: string;
}

export function b64(bytes: Uint8Array): string {
  let s = '';
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s);
}

export function unb64(value: string): Uint8Array {
  const s = atob(value);
  const out = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
  return out;
}

export function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

export function unhex(value: string): Uint8Array {
  const clean = value.trim();
  if (clean.length % 2 !== 0 || !/^[0-9a-fA-F]*$/.test(clean)) {
    throw new Error('crypto: invalid hex');
  }
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  return out;
}

function concat(...parts: Uint8Array[]): Uint8Array {
  const len = parts.reduce((n, p) => n + p.length, 0);
  const out = new Uint8Array(len);
  let off = 0;
  for (const p of parts) {
    out.set(p, off);
    off += p.length;
  }
  return out;
}

async function sha384(parts: Uint8Array[]): Promise<Uint8Array> {
  return new Uint8Array(await globalThis.crypto.subtle.digest('SHA-384', concat(...parts) as unknown as BufferSource));
}

async function signatureMessage(domain: string, payload: Uint8Array): Promise<Uint8Array> {
  const enc = new TextEncoder();
  const digest = await sha384([enc.encode(`kubona-signature-v1:${domain}`), new Uint8Array([0]), payload]);
  return concat(enc.encode(domain), new Uint8Array([0]), digest);
}

async function importEd25519Public(raw: Uint8Array): Promise<CryptoKey> {
  if (raw.length !== 32) throw new Error('crypto: invalid Ed25519 public key');
  return globalThis.crypto.subtle.importKey('raw', raw as unknown as BufferSource, { name: 'Ed25519' }, false, ['verify']);
}

async function importMLDSA65Public(raw: Uint8Array): Promise<CryptoKey> {
  if (raw.length !== 1952) throw new Error('crypto: invalid ML-DSA-65 public key');
  // WebCrypto exposes ML-DSA keys as SPKI/PKCS#8, not raw. Wrap the canonical
  // 1952-byte FIPS 204 public key in a DER SubjectPublicKeyInfo header for
  // id-alg-ml-dsa-65 (2.16.840.1.101.3.4.3.18).
  const prefix = unhex('308207b2300b0609608648016503040312038207a100');
  const spki = concat(prefix, raw);
  return globalThis.crypto.subtle.importKey('spki', spki as unknown as BufferSource, { name: 'ML-DSA-65' }, false, ['verify']);
}

/** Sign canonical domain-separated bytes with both Ed25519 and ML-DSA-65. */
export async function signDual(
  domain: string,
  payload: Uint8Array,
  kid: string,
  edPrivateKey: CryptoKey,
  mlDsaPrivateKey: CryptoKey,
): Promise<SignatureEnvelope> {
  if (!domain) throw new Error('crypto: signature domain required');
  const msg = await signatureMessage(domain, payload);
  const edSig = new Uint8Array(await globalThis.crypto.subtle.sign({ name: 'Ed25519' }, edPrivateKey, msg as unknown as BufferSource));
  const mlSig = new Uint8Array(await globalThis.crypto.subtle.sign({ name: 'ML-DSA-65' }, mlDsaPrivateKey, msg as unknown as BufferSource));
  const digest = await sha384([new TextEncoder().encode(`kubona-payload-v1:${domain}`), new Uint8Array([0]), payload]);
  return {
    v: 1,
    type: 'kubona.signature',
    domain,
    digest: `sha384:${hex(digest)}`,
    alg: [ALG_ED25519, ALG_MLDSA65],
    kid,
    sigs: { [ALG_ED25519]: b64(edSig), [ALG_MLDSA65]: b64(mlSig) },
  };
}

/** Verify a dual signature envelope; both algorithms must verify. */
export async function verifyDual(
  env: SignatureEnvelope,
  payload: Uint8Array,
  edPublicRaw: Uint8Array,
  mlDsaPublicRaw: Uint8Array,
): Promise<void> {
  if (!env || env.v !== 1 || env.type !== 'kubona.signature' || !env.domain) {
    throw new Error('crypto: unsupported signature envelope');
  }
  const digest = await sha384([new TextEncoder().encode(`kubona-payload-v1:${env.domain}`), new Uint8Array([0]), payload]);
  if (env.digest !== `sha384:${hex(digest)}`) throw new Error('crypto: payload digest mismatch');
  const alg = new Set(env.alg || []);
  if (!alg.has(ALG_ED25519) || !alg.has(ALG_MLDSA65) || alg.size !== 2) {
    throw new Error('crypto: dual Ed25519+ML-DSA-65 signatures required');
  }
  const msg = await signatureMessage(env.domain, payload);
  const edKey = await importEd25519Public(edPublicRaw);
  const edOk = await globalThis.crypto.subtle.verify(
    { name: 'Ed25519' }, edKey, unb64(env.sigs[ALG_ED25519]) as unknown as BufferSource, msg as unknown as BufferSource,
  );
  if (!edOk) throw new Error('crypto: Ed25519 signature does not verify');
  const mlKey = await importMLDSA65Public(mlDsaPublicRaw);
  const mlOk = await globalThis.crypto.subtle.verify(
    { name: 'ML-DSA-65' }, mlKey, unb64(env.sigs[ALG_MLDSA65]) as unknown as BufferSource, msg as unknown as BufferSource,
  );
  if (!mlOk) throw new Error('crypto: ML-DSA-65 signature does not verify');
}

/** Verify legacy Ed25519-only signature bytes (explicit compatibility path). */
export async function verifyLegacyEd25519(
  publicRaw: Uint8Array,
  message: Uint8Array,
  signature: Uint8Array,
): Promise<void> {
  if (signature.length !== 64) throw new Error('crypto: malformed legacy Ed25519 signature');
  const key = await importEd25519Public(publicRaw);
  const ok = await globalThis.crypto.subtle.verify(
    { name: 'Ed25519' }, key, signature as unknown as BufferSource, message as unknown as BufferSource,
  );
  if (!ok) throw new Error('crypto: legacy Ed25519 signature does not verify');
}

const V2_ITERATIONS = 600_000;

async function deriveRecoveryKey(passphrase: string, salt: Uint8Array, iterations: number): Promise<CryptoKey> {
  const material = await globalThis.crypto.subtle.importKey(
    'raw', new TextEncoder().encode(passphrase), 'PBKDF2', false, ['deriveKey'],
  );
  return globalThis.crypto.subtle.deriveKey(
    { name: 'PBKDF2', salt: salt as unknown as BufferSource, iterations, hash: 'SHA-256' },
    material,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  );
}

function v2Aad(tenantId: string, publicKeyHex: string, kid: string): Uint8Array {
  return new TextEncoder().encode(`kubona-recovery-v2|${tenantId}|${publicKeyHex}|${kid}`);
}

/** Seal v2 hybrid custody seeds (Ed25519 PKCS#8 + ML-DSA-65 seed) with
 * PBKDF2-SHA256 600k + AES-256-GCM and algorithm/kid metadata. v1 recovery
 * envelopes remain readable through lib/recovery.ts openRecovery. */
export async function sealRecoveryV2(
  ed25519Pkcs8: ArrayBuffer,
  mlDsa65Private: Uint8Array,
  passphrase: string,
  tenantId: string,
  publicKeyHex: string,
  kid: string,
): Promise<RecoveryEnvelopeV2> {
  if (passphrase.length < 12) throw new Error('recovery passphrase must be at least 12 characters');
  if (!tenantId || !publicKeyHex || !kid) throw new Error('crypto: recovery metadata required');
  if (mlDsa65Private.length === 0) throw new Error('crypto: ML-DSA-65 private key required');
  const payload: Record<string, string> = {
    ed25519_pkcs8_b64: b64(new Uint8Array(ed25519Pkcs8)),
  };
  if (mlDsa65Private.length === 32) {
    payload.mldsa65_seed_b64 = b64(mlDsa65Private);
  } else {
    payload.mldsa65_pkcs8_b64 = b64(mlDsa65Private);
  }
  const plaintext = new TextEncoder().encode(JSON.stringify(payload));
  const salt = globalThis.crypto.getRandomValues(new Uint8Array(16));
  const iv = globalThis.crypto.getRandomValues(new Uint8Array(12));
  const key = await deriveRecoveryKey(passphrase, salt, V2_ITERATIONS);
  const ciphertext = new Uint8Array(await globalThis.crypto.subtle.encrypt(
    { name: 'AES-GCM', iv: iv as unknown as BufferSource, additionalData: v2Aad(tenantId, publicKeyHex, kid) as unknown as BufferSource },
    key,
    plaintext as unknown as BufferSource,
  ));
  return {
    version: 2,
    tenant_id: tenantId,
    public_key_hex: publicKeyHex,
    alg: [ALG_ED25519, ALG_MLDSA65],
    kid,
    kdf: 'PBKDF2-SHA256',
    iterations: V2_ITERATIONS,
    salt_b64: b64(salt),
    iv_b64: b64(iv),
    ciphertext_b64: b64(ciphertext),
    created_at: new Date().toISOString(),
  };
}


/** Validate a v2 hybrid recovery envelope shape before opening it. */
export function validateRecoveryEnvelopeV2(value: unknown): RecoveryEnvelopeV2 {
  const v = value as Partial<RecoveryEnvelopeV2> | null;
  if (!v || v.version !== 2 || !v.tenant_id || !v.public_key_hex || !v.kid
      || v.kdf !== 'PBKDF2-SHA256' || typeof v.iterations !== 'number' || v.iterations < 100_000
      || typeof v.salt_b64 !== 'string' || typeof v.iv_b64 !== 'string'
      || typeof v.ciphertext_b64 !== 'string' || typeof v.created_at !== 'string'
      || !Array.isArray(v.alg) || !v.alg.includes(ALG_ED25519) || !v.alg.includes(ALG_MLDSA65)) {
    throw new Error('crypto: invalid recovery v2 envelope');
  }
  return v as RecoveryEnvelopeV2;
}

export async function openRecoveryV2(
  envelope: RecoveryEnvelopeV2,
  passphrase: string,
): Promise<{ ed25519Pkcs8: ArrayBuffer; mlDsa65Seed?: Uint8Array; mlDsa65Pkcs8?: ArrayBuffer }> {
  if (!envelope || envelope.version !== 2 || envelope.kdf !== 'PBKDF2-SHA256'
      || envelope.iterations < 100_000 || !envelope.tenant_id || !envelope.public_key_hex || !envelope.kid
      || !Array.isArray(envelope.alg) || !envelope.alg.includes(ALG_ED25519) || !envelope.alg.includes(ALG_MLDSA65)) {
    throw new Error('crypto: invalid recovery v2 envelope');
  }
  const key = await deriveRecoveryKey(passphrase, unb64(envelope.salt_b64), envelope.iterations);
  let plain: ArrayBuffer;
  try {
    plain = await globalThis.crypto.subtle.decrypt(
      {
        name: 'AES-GCM',
        iv: unb64(envelope.iv_b64) as unknown as BufferSource,
        additionalData: v2Aad(envelope.tenant_id, envelope.public_key_hex, envelope.kid) as unknown as BufferSource,
      },
      key,
      unb64(envelope.ciphertext_b64) as unknown as BufferSource,
    );
  } catch {
    throw new Error('crypto: recovery v2 passphrase or envelope is invalid');
  }
  const parsed = JSON.parse(new TextDecoder().decode(plain)) as {
    ed25519_pkcs8_b64?: string;
    mldsa65_seed_b64?: string;
    mldsa65_pkcs8_b64?: string;
  };
  if (!parsed.ed25519_pkcs8_b64 || (!parsed.mldsa65_seed_b64 && !parsed.mldsa65_pkcs8_b64)) {
    throw new Error('crypto: recovery v2 payload incomplete');
  }
  const out: { ed25519Pkcs8: ArrayBuffer; mlDsa65Seed?: Uint8Array; mlDsa65Pkcs8?: ArrayBuffer } = {
    ed25519Pkcs8: unb64(parsed.ed25519_pkcs8_b64).buffer as ArrayBuffer,
  };
  if (parsed.mldsa65_seed_b64) out.mlDsa65Seed = unb64(parsed.mldsa65_seed_b64);
  if (parsed.mldsa65_pkcs8_b64) out.mlDsa65Pkcs8 = unb64(parsed.mldsa65_pkcs8_b64).buffer as ArrayBuffer;
  return out;
}


// Synchronous Ed25519 + hashing helpers for explicit-keypair / legacy
// libraries. They live inside the facade so application and test code never
// imports @noble primitives directly (scripts/crypto-import-lint.py).
ed.hashes.sha512 = (...m: Uint8Array[]) => nobleSha512(concat(...m));

export function bytesToHex(bytes: Uint8Array): string {
  return nobleBytesToHex(bytes);
}

export function hexToBytes(value: string): Uint8Array {
  return nobleHexToBytes(value);
}

export function utf8ToBytes(value: string): Uint8Array {
  return nobleUtf8ToBytes(value);
}

export function sha256Bytes(data: Uint8Array): Uint8Array {
  return nobleSha256(data);
}

export function sha512Bytes(data: Uint8Array): Uint8Array {
  return nobleSha512(data);
}

export function concatBytes(...parts: Uint8Array[]): Uint8Array {
  return concat(...parts);
}

export function ed25519Keygen(): { secretKey: Uint8Array; publicKey: Uint8Array } {
  return ed.keygen();
}

export function ed25519GetPublicKey(secretKey: Uint8Array): Uint8Array {
  return ed.getPublicKey(secretKey);
}

export function ed25519Sign(message: Uint8Array, secretKey: Uint8Array): Uint8Array {
  return ed.sign(message, secretKey);
}

export function ed25519Verify(signature: Uint8Array, message: Uint8Array, publicKey: Uint8Array): boolean {
  return ed.verify(signature, message, publicKey);
}
