import { API_BASE, apiFetch } from './api';

export interface PreregistrationRecord {
  id: string;
  session_id: string;
  primary_endpoint: string;
  null_hypothesis: string;
  alpha_budget: number;
  sample_size_rule: string;
  stop_rule: string;
  spec_hash?: string;
  committed_at?: string;
  signer_pubkey_hex?: string;
  signature_hex?: string;
}

export interface AlphaWealthState {
  session_id: string;
  alpha_initial: number;
  wealth_remaining: number;
  tests_count: number;
  rejections_count: number;
}

export interface FrontierEntryRecord {
  run_id: string;
  code_canonical_hash: string;
  code_family: string;
  n: number;
  k: number;
  d_proved: number;
  fom: number;
  logical_error_rate: number;
  ci_high: number;
  noise_model: string;
  decoder: string;
}

export interface FrontierMapState {
  frontier: FrontierEntryRecord[];
  admitted_count: number;
  rejected_untrusted_count: number;
  unproved_distance_count?: number;
  dominated_count: number;
}

export interface EIGSelectionResult {
  experiment_id: string;
  description: string;
  rival_a: string;
  rival_b: string;
  expected_bits: number;
  adjusted_bits: number;
  estimated_usd: number;
  eig_per_usd: number;
  simulator_trust_factor: number;
  simulator_trust_warning?: string;
}

export async function fetchSessionAlphaWealth(sessionId: string): Promise<AlphaWealthState | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/stats/alpha-wealth`, {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return null;
    const data = (await res.json()) as { alpha_wealth?: AlphaWealthState };
    return data.alpha_wealth ?? null;
  } catch {
    return null;
  }
}

export async function fetchSessionPreregistrations(sessionId: string): Promise<PreregistrationRecord[]> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/preregistrations`, {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return [];
    const data = (await res.json()) as { preregistrations?: Array<PreregistrationRecord & { prereg_json?: string }> };
    if (!Array.isArray(data.preregistrations)) return [];
    return data.preregistrations.map((row) => {
      if (row.prereg_json) {
        try {
          const parsed = JSON.parse(row.prereg_json) as Partial<PreregistrationRecord>;
          return { ...parsed, ...row, primary_endpoint: row.primary_endpoint || parsed.primary_endpoint || 'primary', alpha_budget: row.alpha_budget ?? parsed.alpha_budget ?? 0.05 };
        } catch {
          return row;
        }
      }
      return row;
    });
  } catch {
    return [];
  }
}

export async function commitSessionPreregistration(
  sessionId: string,
  body: {
    primary_endpoint: string;
    null_hypothesis: string;
    alpha_budget: number;
    sample_size_rule: string;
    stop_rule: string;
    protocol_spec: Record<string, unknown>;
  },
): Promise<{ ok: true; preregistration: PreregistrationRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/preregistrations`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    const data = (await res.json().catch(() => ({}))) as { preregistration?: PreregistrationRecord; message?: string; error?: string };
    if (!res.ok || !data.preregistration) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, preregistration: data.preregistration };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Preregistration request failed' };
  }
}

export async function fetchSessionFrontierMap(sessionId: string): Promise<FrontierMapState | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-loop/frontier`, {
      method: 'GET',
      cache: 'no-store',
    });
    if (!res.ok) return null;
    const data = (await res.json()) as { frontier?: FrontierMapState };
    return data.frontier ?? null;
  } catch {
    return null;
  }
}

export async function runSessionEIGSelection(
  sessionId: string,
  payload: Record<string, unknown>,
): Promise<{ ok: true; selected: EIGSelectionResult } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-loop/eig`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as { selected?: EIGSelectionResult; message?: string; error?: string };
    if (!res.ok || !data.selected) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, selected: data.selected };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'EIG request failed' };
  }
}
