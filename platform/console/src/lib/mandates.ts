import * as ed from '@noble/ed25519';
import { sha512, sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import { signDualWithCustody, signWithCustody } from './custody';

// Configure synchronous sha512 for noble-ed25519 v3
ed.hashes.sha512 = (...m: Uint8Array[]) => sha512(ed.etc.concatBytes(...m));

export interface SpendMandate {
  tenant_id: string;
  job_hash: string;
  max_budget_usd: number;
  expiry_timestamp: string; // ISO 8601 UTC string (RFC 3339)
  public_key_hex: string;
  signature_hex: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}

export interface SpendMandateParams {
  tenantId?: string;
  jobHash?: string;
  maxBudgetUsd: number;
  ttlSeconds?: number;
}

let sessionKeyPair: { secretKey: Uint8Array; publicKey: Uint8Array } | null = null;

// Key custody (Q-56 C5, 2026-10-28): production paths use lib/custody.ts —
// a non-extractable WebCrypto Ed25519 key persisted in IndexedDB. The
// synchronous keypair helpers below are the explicit-keypair/legacy path
// (tests and deliberate injection); production surfaces must call the
// *WithCustody variants instead.

// Signs an auth challenge for /api/auth/login. The exact bytes the server
// verifies: "kubona-auth/v1 login " + nonce (must match the daemon's
// loginChallengeMessage — never add fields here without updating both).
/** Production path: non-extractable WebCrypto custody (Q-56 C5). */
export async function signLoginChallengeWithCustody(
  nonce: string
): Promise<{
  pubkey_hex: string;
  signature_hex: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}> {
  const msg = new TextEncoder().encode(`kubona-auth/v1 login ${nonce}`);
  const { publicKeyHex, signature } = await signWithCustody(msg);
  const base = { pubkey_hex: publicKeyHex, signature_hex: bytesToHex(signature) };
  let dual: Awaited<ReturnType<typeof signDualWithCustody>> = null;
  try {
    dual = await signDualWithCustody(msg, 'kubona:auth-login-v1');
  } catch {
    dual = null;
  }
  if (!dual) return base;
  return {
    ...base,
    alg: ['Ed25519', 'ML-DSA-65'],
    kid: dual.kid,
    mldsa_pubkey_hex: dual.mlDsaPublicKeyHex.toLowerCase(),
    dual_signature: dual.dual_signature,
  };
}

export function signLoginChallenge(
  nonce: string,
  keyPair: { secretKey: Uint8Array; publicKey: Uint8Array }
): { pubkey_hex: string; signature_hex: string } {
  const encoder = new TextEncoder();
  const sig = ed.sign(encoder.encode(`kubona-auth/v1 login ${nonce}`), keyPair.secretKey);
  return { pubkey_hex: bytesToHex(keyPair.publicKey), signature_hex: bytesToHex(sig) };
}

export function getOrCreateSessionKeyPair(): { secretKey: Uint8Array; publicKey: Uint8Array } {
  if (!sessionKeyPair) {
    sessionKeyPair = ed.keygen();
  }
  return sessionKeyPair;
}

// Peeks the browser keypair's public key WITHOUT generating one (unlike
// getOrCreateSessionKeyPair). Tenant-write surfaces use this to decide
// whether the operator holds a key at all — key creation stays an explicit
// keyring action, never a side effect of rendering a lab row.
export function peekSessionPubkeyHex(): string | null {
  if (!sessionKeyPair) return null;
  return bytesToHex(sessionKeyPair.publicKey);
}

/**
 * Computes the deterministic canonical payload string for a spend mandate matching Go's SpendMandate.CanonicalPayload():
 * fmt.Sprintf("%s:%s:%.4f:%s", m.TenantID, m.JobHash, m.MaxBudgetUSD, m.ExpiryTimestamp.UTC().Format(time.RFC3339))
 */
export function computeCanonicalPayload(
  tenantId: string,
  jobHash: string,
  maxBudgetUsd: number,
  expiryTimestampIso: string
): Uint8Array {
  // Format budget to 4 decimal places matching Go's %.4f
  const budgetStr = maxBudgetUsd.toFixed(4);
  const raw = `${tenantId}:${jobHash}:${budgetStr}:${expiryTimestampIso}`;
  return new TextEncoder().encode(raw);
}

/**
 * Canonical v1 job binding (W0.4): hex(sha256("kubona-job-v1\n" + jobType +
 * "\n" + sessionId + "\n" + qasm)). Must match Go's
 * mandates.CanonicalJobBinding byte-for-byte — pinned by the fixed vector
 * test on both sides. The daemon recomputes this from the submitted job at
 * admission and refuses a receipt bound to any other program.
 */
export function canonicalJobBinding(sessionId: string, qasm: string, jobType = 'circuit_run'): string {
  return bytesToHex(sha256(new TextEncoder().encode(`kubona-job-v1\n${jobType}\n${sessionId}\n${qasm}`)));
}

/**
 * Creates and signs a real Ed25519 SpendMandate envelope.
 * Fail-closed: missing tenant/job throws (no fail-open defaults), and a
 * non-finite or non-positive budget throws — callers must refuse, never mint.
 */
export async function createSignedSpendMandateWithCustody(params: SpendMandateParams): Promise<SpendMandate> {
  const tenantId = (params.tenantId ?? '').trim();
  const jobHash = (params.jobHash ?? '').trim();
  const maxBudgetUsd = params.maxBudgetUsd;
  if (!tenantId) throw new Error('refused: tenant_id is required (no fail-open default)');
  if (!jobHash) throw new Error('refused: job_hash is required (no fail-open default)');
  if (typeof maxBudgetUsd !== 'number' || !Number.isFinite(maxBudgetUsd) || maxBudgetUsd <= 0) {
    throw new Error('refused: maxBudgetUsd must be a finite number > 0');
  }
  const ttlSeconds = params.ttlSeconds || 3600;
  const expirySeconds = Math.floor(Date.now() / 1000) + ttlSeconds;
  const expiry = new Date(expirySeconds * 1000);
  const expiryIso = expiry.toISOString().replace(/\.\d{3}Z$/, 'Z');
  const payloadBytes = computeCanonicalPayload(tenantId, jobHash, maxBudgetUsd, expiryIso);
  const { publicKeyHex, signature } = await signWithCustody(payloadBytes);
  const base: SpendMandate = {
    tenant_id: tenantId,
    job_hash: jobHash,
    max_budget_usd: maxBudgetUsd,
    expiry_timestamp: expiryIso,
    public_key_hex: publicKeyHex,
    signature_hex: bytesToHex(signature),
  };
  let dual: Awaited<ReturnType<typeof signDualWithCustody>> = null;
  try {
    dual = await signDualWithCustody(payloadBytes, 'kubona:spend-mandate-v1');
  } catch {
    dual = null;
  }
  if (!dual) return base;
  return {
    ...base,
    alg: ['Ed25519', 'ML-DSA-65'],
    kid: dual.kid,
    mldsa_pubkey_hex: dual.mlDsaPublicKeyHex.toLowerCase(),
    dual_signature: dual.dual_signature,
  };
}

export function createSignedSpendMandate(params: SpendMandateParams): SpendMandate {
  const tenantId = (params.tenantId ?? '').trim();
  const jobHash = (params.jobHash ?? '').trim();
  const maxBudgetUsd = params.maxBudgetUsd;
  if (!tenantId) throw new Error('refused: tenant_id is required (no fail-open default)');
  if (!jobHash) throw new Error('refused: job_hash is required (no fail-open default)');
  if (typeof maxBudgetUsd !== 'number' || !Number.isFinite(maxBudgetUsd) || maxBudgetUsd <= 0) {
    throw new Error('refused: maxBudgetUsd must be a finite number > 0');
  }
  const ttlSeconds = params.ttlSeconds || 3600;

  const expirySeconds = Math.floor(Date.now() / 1000) + ttlSeconds;
  const expiry = new Date(expirySeconds * 1000);
  const expiryIso = expiry.toISOString().replace(/\.\d{3}Z$/, 'Z');

  const keyPair = getOrCreateSessionKeyPair();
  const payloadBytes = computeCanonicalPayload(tenantId, jobHash, maxBudgetUsd, expiryIso);

  const sigBytes = ed.sign(payloadBytes, keyPair.secretKey);

  return {
    tenant_id: tenantId,
    job_hash: jobHash,
    max_budget_usd: maxBudgetUsd,
    expiry_timestamp: expiryIso,
    public_key_hex: bytesToHex(keyPair.publicKey),
    signature_hex: bytesToHex(sigBytes),
  };
}

/**
 * Verifies that a signed spend mandate is authentic against its public key.
 */
export async function signDiscoveryClaimWithCustody(
  claimId: string,
  artifactSha256: string,
  gatesDigest: string,
): Promise<{
  operator_pubkey_hex: string;
  operator_signature_hex: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}> {
  const msg = new TextEncoder().encode(`kubona:discovery_claim:v1:${claimId}:${artifactSha256}:${gatesDigest}`);
  const { publicKeyHex, signature } = await signWithCustody(msg);
  const base = {
    operator_pubkey_hex: publicKeyHex,
    operator_signature_hex: bytesToHex(signature),
  };
  let dual: Awaited<ReturnType<typeof signDualWithCustody>> = null;
  try {
    dual = await signDualWithCustody(msg, 'kubona:discovery-claim-v1');
  } catch {
    dual = null;
  }
  if (!dual) return base;
  return {
    ...base,
    alg: ['Ed25519', 'ML-DSA-65'],
    kid: dual.kid,
    mldsa_pubkey_hex: dual.mlDsaPublicKeyHex.toLowerCase(),
    dual_signature: dual.dual_signature,
  };
}

export interface ManuscriptCustodySignature {
  signer_pubkey_hex: string;
  signature_hex: string;
  expiry: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}

export async function signManuscriptWithCustody(
  sessionId: string,
  manuscriptId: string,
  contentHash: string,
  expiry: string,
): Promise<ManuscriptCustodySignature> {
  // Match Go's time.RFC3339 normalization (no fractional seconds) so server verification matches verbatim.
  const normExpiry = expiry.trim().replace(/\.\d+Z$/, 'Z');
  const msg = new TextEncoder().encode(
    `kubona:manuscript_signoff:v1:${sessionId.trim()}:${manuscriptId.trim()}:${contentHash.trim()}:${normExpiry}`,
  );
  const { publicKeyHex, signature } = await signWithCustody(msg);
  const base: ManuscriptCustodySignature = {
    signer_pubkey_hex: publicKeyHex,
    signature_hex: bytesToHex(signature),
    expiry: normExpiry,
  };
  let dual: Awaited<ReturnType<typeof signDualWithCustody>> = null;
  try {
    dual = await signDualWithCustody(msg, 'kubona:manuscript-signoff-v1');
  } catch {
    dual = null;
  }
  if (!dual) return base;
  return {
    ...base,
    alg: ['Ed25519', 'ML-DSA-65'],
    kid: dual.kid,
    mldsa_pubkey_hex: dual.mlDsaPublicKeyHex.toLowerCase(),
    dual_signature: dual.dual_signature,
  };
}

export function verifySpendMandateLocally(mandate: SpendMandate): boolean {
  try {
    const payloadBytes = computeCanonicalPayload(
      mandate.tenant_id,
      mandate.job_hash,
      mandate.max_budget_usd,
      mandate.expiry_timestamp
    );
    const pubKeyBytes = ed.etc.hexToBytes(mandate.public_key_hex);
    const sigBytes = ed.etc.hexToBytes(mandate.signature_hex);
    return ed.verify(sigBytes, payloadBytes, pubKeyBytes);
  } catch {
    return false;
  }
}

export type MissionReportVerification =
  | { status: 'unsigned' }
  | { status: 'verified'; pubkeyHex: string; sha256: string; keyPinned: boolean }
  | { status: 'invalid'; reason: string };

const MISSION_SIG_META_KEYS = new Set([
  'signed',
  'signature_hex',
  'signer_pubkey_hex',
  'report_sha256',
  'signature_error',
  'signature_verified',
  'alg',
  'kid',
  'mldsa_pubkey_hex',
  'dual_signature',
]);

function canonicalJsonValue(v: unknown): unknown {
  if (Array.isArray(v)) {
    return v.map(canonicalJsonValue);
  }
  if (v && typeof v === 'object') {
    const src = v as Record<string, unknown>;
    const out: Record<string, unknown> = {};
    for (const k of Object.keys(src).sort()) {
      if (src[k] !== undefined) {
        out[k] = canonicalJsonValue(src[k]);
      }
    }
    return out;
  }
  return v;
}

/**
 * P0.3: Cryptographically verify a server-signed mission report in the browser
 * against the exact canonical JSON byte-form signed by Go's signMissionReport.
 * Never trusts the boolean `signed` flag without verifying SHA-256 + Ed25519.
 */
export function verifyMissionReportLocally(
  report: Record<string, unknown> | null | undefined,
  trustedPubkeyHex?: string | null,
): MissionReportVerification {
  if (!report || !report.signed) {
    return { status: 'unsigned' };
  }
  const pubHex = typeof report.signer_pubkey_hex === 'string' ? report.signer_pubkey_hex.trim().toLowerCase() : '';
  const sigHex = typeof report.signature_hex === 'string' ? report.signature_hex.trim().toLowerCase() : '';
  const wantHash = typeof report.report_sha256 === 'string' ? report.report_sha256.trim().toLowerCase() : '';
  if (pubHex.length !== 64 || sigHex.length !== 128) {
    return { status: 'invalid', reason: 'missing or malformed Ed25519 signature/pubkey' };
  }
  const pinned = typeof trustedPubkeyHex === 'string' ? trustedPubkeyHex.trim().toLowerCase() : '';
  if (pinned && pubHex !== pinned) {
    return { status: 'invalid', reason: 'signer pubkey does not match trusted server key' };
  }
  try {
    const stripped: Record<string, unknown> = {};
    for (const k of Object.keys(report).sort()) {
      if (MISSION_SIG_META_KEYS.has(k) || report[k] === undefined) continue;
      stripped[k] = canonicalJsonValue(report[k]);
    }
    const rawJson = JSON.stringify(stripped);
    const pubKeyBytes = ed.etc.hexToBytes(pubHex);
    const sigBytes = ed.etc.hexToBytes(sigHex);
    const encoder = new TextEncoder();
    const candidates = [rawJson];
    // Back-compat: historical Go json.Marshal HTML-escaped <, >, & before signing.
    if (/[<>&]/.test(rawJson)) {
      candidates.push(
        rawJson
          .replace(/</g, '\\u003c')
          .replace(/>/g, '\\u003e')
          .replace(/&/g, '\\u0026'),
      );
    }
    let lastHash = '';
    for (const candidate of candidates) {
      const material = encoder.encode(candidate);
      const computedHash = bytesToHex(sha256(material));
      lastHash = computedHash;
      if (wantHash && computedHash !== wantHash) continue;
      if (ed.verify(sigBytes, material, pubKeyBytes)) {
        return { status: 'verified', pubkeyHex: pubHex, sha256: computedHash, keyPinned: Boolean(pinned) };
      }
    }
    if (wantHash && lastHash !== wantHash) {
      return { status: 'invalid', reason: 'report SHA-256 mismatch' };
    }
    return { status: 'invalid', reason: 'Ed25519 signature verification failed' };
  } catch {
    return { status: 'invalid', reason: 'signature verification threw' };
  }
}
