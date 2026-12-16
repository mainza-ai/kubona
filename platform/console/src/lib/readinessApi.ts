import { API_BASE, apiFetch, authHeaders } from './api';
import { contractReadiness } from './readinessContracts';

export interface CryptoPolicyPosture {
  ok: boolean;
  policy: {
    v: number;
    type: string;
    policy_path?: string;
    policy_sha256: string;
    approved: Record<string, string[]>;
    forbidden: string[];
    metadata_required: string[];
    migration_targets?: Record<string, string>;
  };
  cbom: {
    available: boolean;
    error?: string;
    bom_format?: string;
    spec_version?: string;
    serial_number?: string;
    component_count: number;
    quantum_status: Record<string, number>;
    asset_types?: Record<string, number>;
    assets: Array<{
      name: string;
      ref?: string;
      asset_type?: string;
      primitive?: string;
      quantum_status: string;
    }>;
  };
}

export interface CryptoAuditFinding {
  id: string;
  rule_id: string;
  rule?: string;
  severity: string;
  location: { file: string; line?: number };
  evidence?: string;
  remediation?: string;
  policy_ref?: string;
}

export interface CryptoAuditReportMeta {
  report_id: string;
  created_at: string;
  report_sha256: string;
  signature_verified: boolean;
  signed?: boolean;
  signature_kid?: string;
  ledger_event_id?: number;
  summary?: Record<string, number>;
  tool?: Record<string, unknown>;
  input?: Record<string, unknown>;
  cbom_diff?: { discovered_algorithms?: string[]; unregistered_in_cbom?: string[] };
  findings?: CryptoAuditFinding[];
  coverage_gaps?: string[];
}

export interface CryptoAuditReportsResponse {
  ok: boolean;
  reports: CryptoAuditReportMeta[];
  latest: CryptoAuditReportMeta | null;
}

/** Public policy pack + CBOM risk/coverage breakdown (no secrets). */
export async function fetchCryptoPolicyPosture(): Promise<CryptoPolicyPosture | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/crypto/policy`, { cache: 'no-store' });
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const parsed = contractReadiness('crypto.posture', payload) as unknown as CryptoPolicyPosture;
    if (!parsed || typeof parsed !== 'object' || parsed.ok !== true || !parsed.policy || !parsed.cbom) return null;
    return parsed;
  } catch {
    return null;
  }
}

/** Bearer-gated advisory audit reports; returns null on refusal/unavailable. */
export async function fetchCryptoAuditReports(): Promise<CryptoAuditReportsResponse | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/crypto/audit/reports`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const parsed = contractReadiness('crypto.audit.reports', payload) as unknown as CryptoAuditReportsResponse;
    if (!parsed || typeof parsed !== 'object' || parsed.ok !== true || !Array.isArray(parsed.reports)) return null;
    return parsed;
  } catch {
    return null;
  }
}


export interface OnboardingChecklistItem {
  id: string;
  label: string;
  status: 'ok' | 'warn' | 'action_required' | string;
  detail: string;
  remediation?: string;
  docs?: string;
}

export interface OnboardingChecklist {
  ok: boolean;
  launch_ready: boolean;
  items: OnboardingChecklistItem[];
  counts: { ok: number; warn: number; action_required: number };
  lab_mode: { single_lab_declared: boolean; single_lab_effective: boolean };
}

/** Read-only first-boot/go-live checklist derived from real daemon probes. */
export async function fetchOnboardingChecklist(): Promise<OnboardingChecklist | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/onboarding/checklist`, { cache: 'no-store' });
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const parsed = contractReadiness('onboarding.checklist', payload) as unknown as OnboardingChecklist;
    if (!parsed || typeof parsed !== 'object' || parsed.ok !== true || !Array.isArray(parsed.items)) return null;
    return parsed;
  } catch {
    return null;
  }
}
