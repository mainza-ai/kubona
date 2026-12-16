import { bytesToHex } from '@noble/hashes/utils.js';
import { signDualWithCustody, signWithCustody } from './custody';

// Canonical bytes mirror platform/core/pkg/tenants/grants.go exactly.
// Scopes are sorted; expiry is UTC seconds precision.
export function grantCanonical(sourceTenant: string, targetTenant: string, scopes: string[], expiryIso: string): Uint8Array {
  const sorted = [...scopes].sort();
  const expiry = new Date(expiryIso).toISOString().replace(/\.\d{3}Z$/, 'Z');
  return new TextEncoder().encode(`grant|${sourceTenant}|${targetTenant}|${sorted.join(',')}|${expiry}`);
}

export function revokeCanonical(grantId: string, reason: string): Uint8Array {
  return new TextEncoder().encode(`grant-revoke|${grantId}|${reason}`);
}

async function dualFields(msg: Uint8Array): Promise<{
  alg?: string[]; kid?: string; mldsa_pubkey_hex?: string; dual_signature?: unknown;
}> {
  let dual: Awaited<ReturnType<typeof signDualWithCustody>> = null;
  try {
    dual = await signDualWithCustody(msg, 'kubona:tenant-grant-v1');
  } catch {
    dual = null;
  }
  if (!dual) return {};
  return {
    alg: ['Ed25519', 'ML-DSA-65'],
    kid: dual.kid,
    mldsa_pubkey_hex: dual.mlDsaPublicKeyHex.toLowerCase(),
    dual_signature: dual.dual_signature,
  };
}

export async function signGrant(sourceTenant: string, targetTenant: string, scopes: string[], expiryIso: string) {
  const msg = grantCanonical(sourceTenant, targetTenant, scopes, expiryIso);
  const { publicKeyHex, signature } = await signWithCustody(msg);
  return {
    grantor_pubkey_hex: publicKeyHex,
    signature_hex: bytesToHex(signature),
    ...(await dualFields(msg)),
  };
}

export async function signGrantRevoke(grantId: string, reason: string) {
  const msg = revokeCanonical(grantId, reason);
  const { publicKeyHex, signature } = await signWithCustody(msg);
  return {
    grantor_pubkey_hex: publicKeyHex,
    signature_hex: bytesToHex(signature),
    ...(await dualFields(msg)),
  };
}
