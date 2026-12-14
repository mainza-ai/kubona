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

export interface AlphaWealthStepRecord {
  test_id: string;
  e_value: number;
  alpha_spent: number;
  rejected: boolean;
  wealth_before?: number;
  wealth_after?: number;
  timestamp?: string;
}

export interface AlphaWealthState {
  session_id: string;
  alpha_initial: number;
  wealth_remaining: number;
  tests_count: number;
  rejections_count: number;
  history?: AlphaWealthStepRecord[];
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

export async function recordAlphaWealthTest(
  sessionId: string,
  payload: { test_id: string; e_value: number; alpha_spend: number },
): Promise<{ ok: true; step: Record<string, unknown>; alpha_wealth: AlphaWealthState } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/stats/alpha-wealth`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as {
      step?: Record<string, unknown>;
      alpha_wealth?: AlphaWealthState;
      message?: string;
      error?: string;
    };
    if (!res.ok || !data.alpha_wealth) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, step: data.step ?? {}, alpha_wealth: data.alpha_wealth };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Alpha-wealth test failed' };
  }
}

export async function checkProtocolDiff(
  sessionId: string,
  payload: { preregistration_id: string; executed_spec: Record<string, unknown> },
): Promise<{ ok: true; diff: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/stats/protocol-diff`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as { diff?: Record<string, unknown>; message?: string; error?: string };
    if (!res.ok || !data.diff) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, diff: data.diff };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Protocol diff request failed' };
  }
}

export async function runConfirmatoryCheck(
  sessionId: string,
  payload: Record<string, unknown>,
): Promise<{ ok: true; verdict: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/stats/confirmatory-check`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as { verdict?: Record<string, unknown>; message?: string; error?: string };
    if (!res.ok || !data.verdict) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, verdict: data.verdict };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Confirmatory check failed' };
  }
}

export async function runStoppedEBH(
  sessionId: string,
  payload: { e_values: number[]; alpha: number },
): Promise<{ ok: true; ebh: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/stats/ebh`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
    const data = (await res.json().catch(() => ({}))) as { ebh?: Record<string, unknown>; message?: string; error?: string };
    if (!res.ok || !data.ebh) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, ebh: data.ebh };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'e-BH request failed' };
  }
}

export async function synthesizeContradictionExperiments(
  sessionId: string,
  disputeId?: string,
): Promise<{ ok: true; specs: Array<Record<string, unknown>> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-loop/contradiction`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(disputeId ? { dispute_id: disputeId } : {}),
    });
    const data = (await res.json().catch(() => ({}))) as { specs?: Array<Record<string, unknown>>; message?: string; error?: string };
    if (!res.ok) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, specs: Array.isArray(data.specs) ? data.specs : [] };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Contradiction synthesis failed' };
  }
}

export async function convertReviewToTasks(
  sessionId: string,
  critiques: Array<Record<string, unknown>>,
): Promise<{ ok: true; tasks: Array<Record<string, unknown>> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-loop/review-tasks`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ critiques }),
    });
    const data = (await res.json().catch(() => ({}))) as { tasks?: Array<Record<string, unknown>>; message?: string; error?: string };
    if (!res.ok) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, tasks: Array.isArray(data.tasks) ? data.tasks : [] };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Review-tasks request failed' };
  }
}

export async function runTasteAudit(
  sessionId: string,
  cases: Array<Record<string, unknown>>,
): Promise<{ ok: true; report: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-loop/taste-audit`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ cases }),
    });
    const data = (await res.json().catch(() => ({}))) as { report?: Record<string, unknown>; message?: string; error?: string };
    if (!res.ok || !data.report) {
      return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
    }
    return { ok: true, report: data.report };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : 'Taste audit failed' };
  }
}

// A-11: judge calibration input. The taste audit used a canned "reliable"
// fixture; real cases are supplied by the operator (or pasted from persisted
// reviews) and validated against research.JudgeCase before any call.
export interface JudgeCaseInput {
  id: string;
  chosen: string;
  a_position: string;
  a_labeled_expert: boolean;
  human_choice?: string;
}

export const JUDGE_MIN_CASES = 10;
export const JUDGE_MIN_LABELS = 5;

export function parseJudgeCases(raw: string): {
  cases: JudgeCaseInput[];
  labels: number;
  error: string | null;
} {
  const text = raw.trim();
  if (!text) {
    return { cases: [], labels: 0, error: `Paste at least ${JUDGE_MIN_CASES} judge cases (${JUDGE_MIN_LABELS}+ human-labelled) as a JSON array.` };
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return { cases: [], labels: 0, error: 'Judge cases must be valid JSON: an array of {id, chosen, a_position, a_labeled_expert, human_choice}.' };
  }
  if (!Array.isArray(parsed)) {
    return { cases: [], labels: 0, error: 'Judge cases must be a JSON array.' };
  }
  const cases: JudgeCaseInput[] = [];
  for (let i = 0; i < parsed.length; i += 1) {
    const c = (parsed[i] ?? {}) as Record<string, unknown>;
    const id = typeof c.id === 'string' && c.id.trim() ? c.id.trim() : `case-${i + 1}`;
    const chosen = String(c.chosen ?? '');
    const aPosition = String(c.a_position ?? '');
    const human = c.human_choice === undefined || c.human_choice === null ? '' : String(c.human_choice);
    if (!['A', 'B', 'tie'].includes(chosen)) {
      return { cases, labels: 0, error: `case ${id}: chosen must be "A", "B" or "tie" (got ${JSON.stringify(c.chosen)}).` };
    }
    if (!['first', 'second'].includes(aPosition)) {
      return { cases, labels: 0, error: `case ${id}: a_position must be "first" or "second" (got ${JSON.stringify(c.a_position)}).` };
    }
    if (human && !['A', 'B'].includes(human)) {
      return { cases, labels: 0, error: `case ${id}: human_choice must be "A", "B" or omitted (got ${JSON.stringify(c.human_choice)}).` };
    }
    cases.push({
      id,
      chosen,
      a_position: aPosition,
      a_labeled_expert: Boolean(c.a_labeled_expert),
      ...(human ? { human_choice: human } : {}),
    });
  }
  const labels = cases.filter((c) => c.human_choice === 'A' || c.human_choice === 'B').length;
  if (cases.length < JUDGE_MIN_CASES) {
    return { cases, labels, error: `The judge audit needs at least ${JUDGE_MIN_CASES} cases; ${cases.length} provided.` };
  }
  if (labels < JUDGE_MIN_LABELS) {
    return { cases, labels, error: `The judge audit needs at least ${JUDGE_MIN_LABELS} human-labelled cases; ${labels} provided.` };
  }
  return { cases, labels, error: null };
}
