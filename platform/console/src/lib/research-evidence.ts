import {
  API_BASE,
  apiFetch,
  authHeaders,
  fetchResearchCatalog,
  runResearchOperation,
  type ResearchCapabilityRecord,
} from './api';

export type ResearchCapability = ResearchCapabilityRecord;

export interface LiteratureMapStatus {
  lacuna_enabled: boolean;
  lacuna_env_opt_in: boolean;
  air_gapped: boolean;
  default_posture: string;
  redaction_active: boolean;
  cache_ttl_hours: number;
  quantum_rerank: boolean;
  alien_sampler_ready: boolean;
  mcp_literature_tools: number;
}

/** Read the backend-measured research capability catalogue (Go kernel). */
export async function fetchResearchCapabilities(): Promise<ResearchCapability[]> {
  const { go } = await fetchResearchCatalog();
  return go;
}

/** Read both Go kernel and Python bridged worker capability catalogues. */
export async function fetchAllResearchCapabilities(): Promise<{
  go: ResearchCapability[];
  python: string[];
}> {
  return fetchResearchCatalog();
}

/** Execute a pure-computation Go or bridged Python PRA research operation. */
export async function runResearchEvidenceOp(
  kind: string,
  payload: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  return runResearchOperation(kind, payload);
}

/** Resolve a backend API path for links (keeps components off direct API imports). */
export function researchApiUrl(path: string): string {
  return `${API_BASE}${path}`;
}

/** Run and seal a deterministic PRA computation with replay verification. */
export async function sealResearchEvidenceReceipt(
  kind: string,
  payload: Record<string, unknown>,
  sessionId: string,
  requestId: string,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  return runResearchOperation(kind, payload, { sealReceipt: true, sessionId, requestId });
}

/** Read sovereign Lacuna sidecar & Alien Sampler status. */
export async function fetchLiteratureMapStatus(): Promise<LiteratureMapStatus | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/literature/map/status`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    return (await res.json()) as LiteratureMapStatus;
  } catch {
    return null;
  }
}

/** Run Kubona's Experiment Atoms + Alien Sampler over campaign records. */
export async function proposeAlienHypotheses(
  body: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sampler/propose`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    }
    return { ok: true, data: payload };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}
