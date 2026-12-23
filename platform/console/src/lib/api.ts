import { Session, ChatMessage, Job, Loop, LedgerEvent, Lab, type Need } from '@/types';
import { contract, setContractDriftHandler, type ContractName } from './responseContract';
import { setAuthPhase, setMultiLabAuthRequired } from '@/lib/auth-state';
import { API_OPERATIONS, type ApiOperationName, type ApiOperationResponse } from './generated/openapi';
import { OperationError, failedResult, type ApiFailure } from './api-errors';

function alignLoopbackApiBase(raw: string): string {
  if (typeof window === 'undefined') return raw;
  try {
    const pageHost = window.location.hostname;
    if (pageHost !== '127.0.0.1' && pageHost !== 'localhost') return raw;
    const parsed = new URL(raw);
    if ((parsed.hostname === 'localhost' || parsed.hostname === '127.0.0.1') && parsed.hostname !== pageHost) {
      parsed.hostname = pageHost;
      return parsed.toString().replace(/\/$/, '');
    }
  } catch {
    // non-URL relative base; leave unchanged
  }
  return raw;
}

// Build-time default (local dev). The runtime route /api/config can
// override this per deployment (see configureApiBase) so one image
// serves any backend without a rebuild.
export let API_BASE = alignLoopbackApiBase(process.env.NEXT_PUBLIC_API_URL || 'http://localhost:8080');
// Runtime kill switch: defaults on, disabled only by an explicit config answer.
export let CONSOLE_WORKBENCH_ENABLED = true;
// Opt-in v1 path alias: the server rewrites /api/v1/* to the same handlers
// and stamps Kubona-API-Version: 1. Legacy /api remains the default until
// the rollout date in the upgrade plan.
const API_VERSIONED = process.env.NEXT_PUBLIC_KUBONA_API_VERSION === '1';

let apiBaseConfigured = false;
let apiBaseRetryAt = 0;
const API_BASE_RETRY_MS = 5000;

// Reads the runtime backend URL and switches all subsequent API calls to
// it. A definitive answer pins it: a valid apiUrl, or a 4xx (older bundle /
// static export with no /api/config). A transient network/5xx failure keeps
// the build-time default for this call but allows a bounded retry, so one
// blip at boot cannot pin localhost for the whole session.
export async function configureApiBase(): Promise<string> {
  if (apiBaseConfigured) return API_BASE;
  if (apiBaseRetryAt !== 0 && Date.now() < apiBaseRetryAt) return API_BASE;
  try {
    const res = await apiFetch('/api/config', { cache: 'no-store' });
    if (res.ok) {
      const data = (await res.json()) as { apiUrl?: unknown; workbench?: unknown };
      if (typeof data.apiUrl === 'string') {
        const trimmed = data.apiUrl.trim();
        if (trimmed === '' || trimmed.startsWith('/') || /^https?:\/\//.test(trimmed)) {
          API_BASE = alignLoopbackApiBase(trimmed.replace(/\/$/, ''));
        }
      }
      if (typeof data.workbench === 'boolean') CONSOLE_WORKBENCH_ENABLED = data.workbench;
      apiBaseConfigured = true;
    } else if (res.status >= 400 && res.status < 500) {
      apiBaseConfigured = true;
    } else {
      apiBaseRetryAt = Date.now() + API_BASE_RETRY_MS;
    }
  } catch {
    apiBaseRetryAt = Date.now() + API_BASE_RETRY_MS;
  }
  return API_BASE;
}

// Operator bearer token (local dev only): the bridge requires `Authorization:
// Bearer <token>` on every route and fails closed without it. In production
// this variable is unset, so no header is sent and the bridge keeps refusing.
// Never bake a real operator token into a shipped bundle.
const CONSOLE_TOKEN = process.env.NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN || '';
// Memory-only operator bearer entered explicitly by the operator in this tab.
// Never persisted to localStorage/sessionStorage/URLs; cleared on reload or
// when the Settings surface unmounts. Used only as Authorization on requests
// that already go through authHeaders().
let runtimeOperatorBearer: string | null = null;

export function setRuntimeOperatorBearer(token: string | null): void {
  const trimmed = typeof token === 'string' ? token.trim() : '';
  runtimeOperatorBearer = trimmed || null;
}


// NEXT_PUBLIC_* values ship inside the client JS bundle by construction —
// a real operator token here is a published secret. Local dev (`dev-token`)
// is the only legitimate use; production must unset it and log in through
// AuthPanel (Ed25519 session cookie) instead. A production build with the
// token set fails closed (2026-10-26 audit UI-03); KUBONA_ALLOW_DEV_TOKEN=1
// is the explicit, auditable escape hatch for a throwaway local demo build.
if (CONSOLE_TOKEN && process.env.NODE_ENV === 'production'
    && process.env.KUBONA_ALLOW_DEV_TOKEN !== '1') {
  throw new Error(
    '[kubona] refusing a production build with NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN set: ' +
      'the bearer ships to every browser. Unset it and use AuthPanel login, or set ' +
      'KUBONA_ALLOW_DEV_TOKEN=1 for a throwaway local demo build.',
  );
}

function authHeaders(extra: Record<string, string> = {}): Record<string, string> {
  const token = CONSOLE_TOKEN || runtimeOperatorBearer;
  return token ? { Authorization: `Bearer ${token}`, ...extra } : { ...extra };
}

// All console fetches carry cookies (same-origin by default). Required
// for session auth cross-origin (:3000 → :8080): without credentials the
// browser drops the kubona_session cookie and every session-authed call
// 401s despite a live login. Bearer headers (above) still work — the
// server checks the cookie first, then the token.
function withCredentials(init: RequestInit): RequestInit {
  return { credentials: 'include' as RequestCredentials, ...init };
}

// Default per-request timeout (streams excluded — they carry their own
// caller signal and a stall detector instead). A hung backend must fail
// loudly, never hang the UI forever: every wrapper below funnels through
// apiFetch, so this one default covers all of them.
export const API_TIMEOUT_MS = 15000;
// Local reasoning LLMs (e.g. Strata) and LaTeX/autoresearch steps legitimately
// take 30–180s. Long-running routes use this wider budget so the UI never
// aborts a live deliberation or plan while the backend keeps running.
export const API_LONG_TIMEOUT_MS = 240000;
// Four reasoning-model tribunal turns each have a per-turn budget (up to 180s
// for cloud roles) and stream over SSE; the client must not abort the whole
// debate at the short long-path timeout while the server is still authoring.
export const API_TRIBUNAL_TIMEOUT_MS = 900000;

const TRIBUNAL_TIMEOUT_PATH_RE =
  /\/api\/(?:v1\/)?(?:chat\/tribunal|tribunal\/resume)/;

const LONG_TIMEOUT_PATH_RE =
  /\/api\/(?:v1\/)?(?:lab\/cycle|discovery\/(?:plan|run)|codesign\/rerun|autoresearch\/loops\/[^/]+\/step|sessions\/[^/]+\/(?:hypotheses(?:\/tournament)?|missions\/[^/]+\/step|manuscripts\/[^/]+\/(?:build|verify|reviews|signoff|deposit)))/;

function defaultTimeoutFor(input: RequestInfo | URL): number {
  const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url;
  if (TRIBUNAL_TIMEOUT_PATH_RE.test(url)) return API_TRIBUNAL_TIMEOUT_MS;
  return LONG_TIMEOUT_PATH_RE.test(url) ? API_LONG_TIMEOUT_MS : API_TIMEOUT_MS;
}

// Stall budget for server-sent streams: a frame (token|done|error) must
// arrive at least this often or the stream is declared dead. The backend
// now emits SSE heartbeats during the pre-token/tool phase; 120s leaves
// room for a slow local model's first token without treating a live turn
// as a dead backend. Without a bound a wedged backend holds the cursor
// forever with no recovery.
export const STREAM_STALL_MS = 120000;

// Dispatched on window whenever the backend answers 401 (expired/invalid
// session or token). The shell listens and surfaces "session expired —
// log in again" instead of rendering empty states; flows that would
// otherwise auto-create fresh state on auth failure must check
// wasRecentAuthFailure() first (see CopilotDrawer getActiveSessionId).
export const UNAUTH_EVENT = 'kubona:unauthorized';
// A 401 while anonymous is a sign-in affordance, not an expired session.
// Surfaces listen to this locally; it must never render the global
// "Session expired" banner.
export const AUTH_REQUIRED_EVENT = 'kubona:auth-required';
/** A real login/logout changed the identity. Labs re-reads its role. */
export const AUTH_CHANGED_EVENT = 'kubona:auth-changed';
// Any non-2xx/transport failure notifies the shell, even when a legacy
// wrapper below collapses it to []/null. Surfaces can keep their local
// empty-state copy without hiding a refusal globally.
export const API_PROBLEM_EVENT = 'kubona:api-problem';
export interface ApiProblem {
  path: string;
  status: number | null;
  message: string;
  at: number;
  /** Typed need carried by a budget/approval/anchor refusal. */
  need?: Need;
}
let lastProblemKey = '';
let lastProblemAt = 0;
function notifyApiProblem(input: RequestInfo | URL, status: number | null, message: string, need?: Need): void {
  const raw = typeof input === 'string' ? input : input instanceof URL ? input.toString() : String(input.url || '');
  let path = raw;
  if (raw.startsWith('contract:')) {
    // Contract drift is not a route: keep the schema marker so the status
    // strip can render it as a contract chip instead of a bogus API path.
    path = raw;
  } else {
    try { path = new URL(raw, typeof window !== 'undefined' ? window.location.origin : 'http://localhost').pathname; } catch { /* keep raw */ }
  }
  if (path === '/api/config' || path === '/api/health' || path === '/api/ready') return;
  const key = `${path}|${status ?? 'transport'}|${message.slice(0, 80)}`;
  const now = Date.now();
  if (key === lastProblemKey && now - lastProblemAt < 5000) return;
  lastProblemKey = key;
  lastProblemAt = now;
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    window.dispatchEvent(new CustomEvent<ApiProblem>(API_PROBLEM_EVENT, {
      detail: { path, status, message: message.slice(0, 240), at: now, ...(need ? { need } : {}) },
    }));
  }
}
// Console contract drift is an API problem: route it through the existing
// banner once per schema, and let NEXT_PUBLIC_KUBONA_STRICT_CONTRACTS=1 make
// the response fail instead of only logging.
setContractDriftHandler((name, issues) => {
  const detail = issues.map((i) => `${i.path}: ${i.message}`).join('; ');
  notifyApiProblem(`contract:${name}`, null, `response contract drifted: ${detail}`);
});

let lastAuthFailureAt = 0;
// True only after this document has observed an authenticated identity (login
// or whoami). A 401 before that is "sign in required", not "session expired".
let authenticatedSession = false;
export function wasRecentAuthFailure(withinMs = 30000): boolean {
  return Date.now() - lastAuthFailureAt < withinMs;
}
function notifyUnauthorized(): void {
  const expired = authenticatedSession;
  authenticatedSession = false;
  setAuthPhase(expired ? 'expired' : 'anonymous');
  lastAuthFailureAt = Date.now();
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    window.dispatchEvent(new CustomEvent(expired ? UNAUTH_EVENT : AUTH_REQUIRED_EVENT));
  }
}

// Module fetch: every console call goes through here so the session
// cookie flows cross-origin. Callers pass auth headers as before;
// credentials are orthogonal (the server checks cookie first, then bearer).
/** Rewrite one console path to the versioned alias when the rollout flag is on. */
export function versionedApiPath(path: string, enabled: boolean = API_VERSIONED): string {
  if (
    !enabled ||
    !path.startsWith('/api/') ||
    path.startsWith('/api/v1/') ||
    path === '/api/config' ||
    path === '/api/lens-image' ||
    path.startsWith('/api/lens-image?')
  ) {
    return path;
  }
  return `/api/v1${path.slice(4)}`;
}

function versionedInput(input: RequestInfo | URL): RequestInfo | URL {
  if (!API_VERSIONED) return input;
  if (typeof input === 'string') {
    try {
      const parsed = new URL(input, typeof window !== 'undefined' ? window.location.origin : 'http://localhost');
      if (!parsed.pathname.startsWith('/api/') || parsed.pathname.startsWith('/api/v1/')) return input;
      parsed.pathname = versionedApiPath(parsed.pathname, true);
      return input.startsWith('http') ? parsed.toString() : `${parsed.pathname}${parsed.search}${parsed.hash}`;
    } catch {
      return input;
    }
  }
  if (input instanceof URL) {
    if (!input.pathname.startsWith('/api/') || input.pathname.startsWith('/api/v1/')) return input;
    const next = new URL(input.toString());
    next.pathname = versionedApiPath(next.pathname, true);
    return next;
  }
  // Raw Request objects are not used by the console; leave them untouched
  // rather than cloning a body that may already be consumed.
  return input;
}

export function apiFetch(input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> {
  const request = versionedInput(input);
  const withTimeout: RequestInit =
    init.signal != null ? init : { ...init, signal: AbortSignal.timeout(defaultTimeoutFor(request)) };
  if (API_VERSIONED) {
    const headers = new Headers(withTimeout.headers);
    if (!headers.has('Kubona-API-Version')) headers.set('Kubona-API-Version', '1');
    withTimeout.headers = headers;
  }
  return fetch(request, withCredentials(withTimeout)).then((res) => {
    if (res.status === 401) notifyUnauthorized();
    else if (res.status >= 500) notifyApiProblem(request, res.status, res.statusText || `HTTP ${res.status}`);
    return res;
  }).catch((err) => {
    // A 401/abort is already carried by its own state; report transport
    // failures so an empty surface cannot be mistaken for a real empty.
    if (!(err instanceof DOMException && err.name === 'AbortError')) {
      notifyApiProblem(request, null, err instanceof Error ? err.message : String(err));
    }
    throw err;
  });
}

// Exported for ledger helpers and any surface that must go through the
// authenticated bridge path (no raw unauthed fetch to /api/*).
export { authHeaders };
export function hasOperatorBearer(): boolean { return Boolean(CONSOLE_TOKEN || runtimeOperatorBearer); }

export {
  ApiFailureError,
  OperationError,
  apiFailureFrom,
  failedResult,
  type ApiFailure,
  type ApiFailureKind,
} from './api-errors';

export type ApiResult<T> = { ok: true; data: T } | { ok: false; error: string; failure: ApiFailure };

export type OperationRequestOptions = {
  params?: Record<string, string>;
  query?: Record<string, string | number | boolean | undefined>;
  body?: unknown;
  headers?: Record<string, string>;
};

/**
 * Typed request for a modeled operation. The generated path/method/response
 * mapping is the contract; callers supply only parameters and body.
 */
export async function requestOperation<K extends ApiOperationName>(
  name: K,
  { params = {}, query = {}, body, headers }: OperationRequestOptions = {},
): Promise<ApiOperationResponse[K]> {
  const operation = API_OPERATIONS[name];
  const path = operation.path.replace(/\{([^}]+)\}/g, (_, key: string) => {
    const value = params[key];
    if (!value) throw new OperationError(name, null, `missing path parameter ${key}`, operation.path);
    return encodeURIComponent(value);
  });
  const qs = new URLSearchParams();
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined) qs.set(key, String(value));
  }
  const url = `${API_BASE}${path}${qs.toString() ? `?${qs.toString()}` : ''}`;
  const method = operation.method.toUpperCase();
  const execute = async (): Promise<ApiOperationResponse[K]> => {
    const res = await apiFetch(url, {
      method,
      cache: 'no-store',
      headers: authHeaders(body === undefined ? headers : { 'Content-Type': 'application/json', ...headers }),
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    if (!res.ok) {
      let detail = '';
      let code: string | null = null;
      let details: Record<string, unknown> | null = null;
      try {
        const text = (await res.text()).trim();
        try {
          const body = JSON.parse(text) as { message?: unknown; error?: unknown; code?: unknown; details?: unknown };
          detail = String(body.message || body.error || text);
          code = typeof body.code === 'string' ? body.code : null;
          details = body.details && typeof body.details === 'object' ? (body.details as Record<string, unknown>) : null;
        } catch {
          detail = text;
        }
      } catch {
        /* no body */
      }
      const need = details && typeof details.need === 'object' ? (details.need as Need) : undefined;
      if (need) notifyApiProblem(url, res.status, detail || 'typed need refusal', need);
      throw new OperationError(
        name,
        res.status,
        (detail || `${method} ${operation.path} refused (HTTP ${res.status})`).slice(0, 280),
        operation.path,
        code,
        details,
      );
    }
    return contract(operation.response as ContractName, await res.json()) as ApiOperationResponse[K];
  };
  if (method !== 'GET' || !DEDUPED_GET_OPERATIONS.has(String(name))) return execute();
  const key = dedupKeyFor(url, { headers: authHeaders(body === undefined ? headers : { 'Content-Type': 'application/json', ...headers }) });
  const existing = operationInflight.get(key);
  if (existing) return existing as Promise<ApiOperationResponse[K]>;
  const pending = execute();
  operationInflight.set(key, pending);
  const cleanup = (): void => {
    if (operationInflight.get(key) === pending) operationInflight.delete(key);
  };
  pending.then(cleanup, cleanup);
  return pending;
}


export interface AccessState {
  mode: 'local_private' | 'multi_lab';
  role: 'local_researcher' | 'anonymous' | 'lab_admin' | 'operator';
  single_lab: boolean;
  single_lab_declared?: boolean;
  single_lab_mismatch?: boolean;
  anonymous_chat: boolean;
  llm_local: boolean;
  llm_active_provider?: string;
  llm_active_local?: boolean;
  cloud_llm_enabled?: boolean;
  campaign_create: boolean;
  auth_required: boolean;
  settings_write_allowed?: boolean;
}

export interface ExperimentSubmitResult {
  ok: boolean;
  job?: Job;
  error?: string;
}

/** Submit a VQE/PES/QAOA experiment. The Go job rail owns execution and the
 * result is read back through /api/jobs/{id}; this is not a fire-and-forget
 * client-side simulation. */
export async function runExperiment(
  sessionId: string,
  spec: Record<string, unknown>,
  requestId: string,
): Promise<ExperimentSubmitResult> {
  try {
    const res = await apiFetch(`${API_BASE}/api/experiments`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId, spec, request_id: requestId, budget_usd: 1.0 }),
    });
    if (!res.ok) {
      return { ok: false, error: (await res.text()).trim() || `experiment refused (HTTP ${res.status})` };
    }
    const data = contract('experiment.submit', (await res.json()) as Record<string, unknown>) as { job?: Job };
    return { ok: Boolean(data.job), job: data.job };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export interface DiscoveryPlanStep {
  kind: string;
  spec: Record<string, unknown>;
}

export interface DiscoveryPlan {
  ok: boolean;
  goal: string;
  planned_by: string;
  steps: DiscoveryPlanStep[];
}

export interface DiscoveryProtocolResult {
  ok: boolean;
  protocol_id: string;
  goal: string;
  planned_by: string;
  steps_requested: number;
  steps_completed: number;
  steps_failed: number;
  measured_results: number;
  claimable_results: number;
  stopped_on_failure: boolean;
  results: Array<{ job_id?: string; kind: string; status: string; result?: Record<string, unknown>; error?: string }>;
}

export async function planDiscovery(goal: string): Promise<DiscoveryPlan> {
  const res = await apiFetch(`${API_BASE}/api/discovery/plan`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ goal }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `plan refused (HTTP ${res.status})`);
  return contract('discovery.plan', (await res.json()) as Record<string, unknown>) as unknown as DiscoveryPlan;
}

export async function runDiscoveryProtocol(
  sessionId: string,
  goal: string,
  requestId: string,
): Promise<DiscoveryProtocolResult> {
  const res = await apiFetch(`${API_BASE}/api/discovery/run`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ session_id: sessionId, goal, request_id: requestId, step_timeout_s: 120 }),
  });
  if (!res.ok) throw new Error((await res.text()).trim() || `protocol refused (HTTP ${res.status})`);
  return contract('discovery.run', (await res.json()) as Record<string, unknown>) as unknown as DiscoveryProtocolResult;
}

export interface HardwarePrepareResult {
  binding: string;
  spec: Record<string, unknown>;
  pricing?: Record<string, unknown>;
}

export interface FrontierQemOptions {
  cdrMode?: 'global' | 'per_group';
  ansatzFamily?: 'givens' | 'lucj' | 'hea';
  liveReadoutCal?: boolean;
  symmetryVerification?: boolean;
  qwcGrouping?: boolean;
  enforcePowerGate?: boolean;
  mitigationScales?: number[];
}

function buildMitigationPayload(
  mitigation: boolean | string | undefined,
  options?: FrontierQemOptions,
): Record<string, unknown> {
  const method = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation === true ? 'ZNE' : '');
  const out: Record<string, unknown> = {};
  if (method && method !== 'NONE' && method !== 'OFF') {
    out.mitigation = method;
    if (method === 'ZNE' || method === 'VNCDR' || method === 'PEA') {
      out.mitigation_scales = options?.mitigationScales?.length ? options.mitigationScales : [1, 3, 5];
    }
  }
  if (options?.cdrMode && (method === 'CDR' || method === 'VNCDR' || method === 'AUTO')) {
    out.cdr_mode = options.cdrMode;
  }
  if (options?.ansatzFamily) out.ansatz_family = options.ansatzFamily;
  if (typeof options?.liveReadoutCal === 'boolean') out.live_readout_cal = options.liveReadoutCal;
  if (typeof options?.symmetryVerification === 'boolean') out.symmetry_verification = options.symmetryVerification;
  if (typeof options?.qwcGrouping === 'boolean') out.qwc_grouping = options.qwcGrouping;
  if (typeof options?.enforcePowerGate === 'boolean') out.enforce_power_gate = options.enforcePowerGate;
  return out;
}

export async function preparePESHardware(
  sessionId: string,
  sourceJobId: string,
  backend: string,
  shots: number,
  mitigation: boolean | string,
): Promise<HardwarePrepareResult> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/pes/hardware/prepare`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, backend, shots,
      ...(mitMethod && mitMethod !== 'NONE'
        ? { mitigation: mitMethod, ...(mitMethod === 'ZNE' || mitMethod === 'VNCDR' ? { mitigation_scales: [1, 3, 5] } : {}) }
        : {}),
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `hardware PES prepare refused (HTTP ${res.status})`).slice(0, 280));
  const checked = contract('hardware.prepare', body) as { binding?: string; spec?: Record<string, unknown> };
  return { binding: String(checked.binding || ''), spec: checked.spec || {}, pricing: (checked as { pricing?: Record<string, unknown> }).pricing };
}

export async function launchPESHardware(
  sessionId: string, sourceJobId: string, mandateRef: string, backend: string,
  shots: number, budgetUsd: number, requestId: string, jurisdiction: string,
  mitigation: boolean | string,
): Promise<Job | null> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/pes/hardware`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, mandate_ref: mandateRef,
      backend, shots, budget_usd: budgetUsd, request_id: requestId,
      ...(mitMethod && mitMethod !== 'NONE'
        ? { mitigation: mitMethod, ...(mitMethod === 'ZNE' || mitMethod === 'VNCDR' ? { mitigation_scales: [1, 3, 5] } : {}) }
        : {}),
      caller_jurisdictions: [jurisdiction], caller_export_class: 'public', export_reviewed: true,
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `hardware PES launch refused (HTTP ${res.status})`).slice(0, 280));
  return ((contract('hardware.launch', body) as { job?: Job }).job) || null;
}

export async function prepareSpinChainHardware(
  sessionId: string,
  sourceJobId: string,
  backend: string,
  shots: number,
  mitigation?: boolean | string,
): Promise<HardwarePrepareResult> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/spin-chain/hardware/prepare`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId,
      source_job_id: sourceJobId,
      backend,
      shots,
      ...(mitMethod && mitMethod !== 'NONE' ? { mitigation: mitMethod } : {}),
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `hardware prepare refused (HTTP ${res.status})`).slice(0, 280));
  const checked = contract('hardware.prepare', body) as { binding?: string; spec?: Record<string, unknown> };
  return { binding: String(checked.binding || ''), spec: checked.spec || {}, pricing: (checked as { pricing?: Record<string, unknown> }).pricing };
}

export async function launchSpinChainHardware(
  sessionId: string,
  sourceJobId: string,
  mandateRef: string,
  backend: string,
  shots: number,
  budgetUsd: number,
  requestId: string,
  jurisdiction: string,
  mitigation?: boolean | string,
): Promise<Job | null> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/spin-chain/hardware`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, mandate_ref: mandateRef,
      backend, shots, budget_usd: budgetUsd, request_id: requestId,
      ...(mitMethod && mitMethod !== 'NONE' ? { mitigation: mitMethod } : {}),
      caller_jurisdictions: [jurisdiction], caller_export_class: 'public', export_reviewed: true,
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `hardware launch refused (HTTP ${res.status})`).slice(0, 280));
  return ((contract('hardware.launch', body) as { job?: Job }).job) || null;
}

export async function prepareVQEHardware(
  sessionId: string,
  sourceJobId: string,
  backend: string,
  shots: number,
  loop: boolean,
  mitigation: boolean | string = false,
  options?: FrontierQemOptions,
): Promise<HardwarePrepareResult> {
  const res = await apiFetch(`${API_BASE}/api/experiments/vqe/hardware/prepare`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, backend, shots, loop, max_iterations: 8,
      ...buildMitigationPayload(mitigation, options),
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `VQE hardware prepare refused (HTTP ${res.status})`).slice(0, 280));
  const checked = contract('hardware.prepare', body) as { binding?: string; spec?: Record<string, unknown> };
  return { binding: String(checked.binding || ''), spec: checked.spec || {}, pricing: (checked as { pricing?: Record<string, unknown> }).pricing };
}

export async function launchVQEHardware(
  sessionId: string, sourceJobId: string, mandateRef: string, backend: string,
  shots: number, budgetUsd: number, requestId: string, jurisdiction: string, loop: boolean,
  mitigation: boolean | string = false,
  options?: FrontierQemOptions,
): Promise<Job | null> {
  const res = await apiFetch(`${API_BASE}/api/experiments/vqe/hardware`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, mandate_ref: mandateRef,
      backend, shots, budget_usd: budgetUsd, request_id: requestId, loop, max_iterations: 8,
      ...buildMitigationPayload(mitigation, options),
      caller_jurisdictions: [jurisdiction], caller_export_class: 'public', export_reviewed: true,
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `VQE hardware launch refused (HTTP ${res.status})`).slice(0, 280));
  return ((contract('hardware.launch', body) as { job?: Job }).job) || null;
}

export async function prepareQAOAHardware(
  sessionId: string, sourceJobId: string, backend: string, shots: number, loop: boolean,
  mitigation?: boolean | string,
): Promise<HardwarePrepareResult> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/qaoa/hardware/prepare`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, backend, shots, loop, max_iterations: 8,
      ...(mitMethod && mitMethod !== 'NONE' ? { mitigation: mitMethod } : {}),
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `QAOA hardware prepare refused (HTTP ${res.status})`).slice(0, 280));
  const checked = contract('hardware.prepare', body) as { binding?: string; spec?: Record<string, unknown> };
  return { binding: String(checked.binding || ''), spec: checked.spec || {}, pricing: (checked as { pricing?: Record<string, unknown> }).pricing };
}

export async function launchQAOAHardware(
  sessionId: string, sourceJobId: string, mandateRef: string, backend: string,
  shots: number, budgetUsd: number, requestId: string, jurisdiction: string, loop: boolean,
  mitigation?: boolean | string,
): Promise<Job | null> {
  const mitMethod = typeof mitigation === 'string'
    ? mitigation.trim().toUpperCase()
    : (mitigation ? 'ZNE' : '');
  const res = await apiFetch(`${API_BASE}/api/experiments/qaoa/hardware`, {
    method: 'POST', cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: sessionId, source_job_id: sourceJobId, mandate_ref: mandateRef,
      backend, shots, budget_usd: budgetUsd, request_id: requestId, loop, max_iterations: 8,
      ...(mitMethod && mitMethod !== 'NONE' ? { mitigation: mitMethod } : {}),
      caller_jurisdictions: [jurisdiction], caller_export_class: 'public', export_reviewed: true,
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `QAOA hardware launch refused (HTTP ${res.status})`).slice(0, 280));
  return ((contract('hardware.launch', body) as { job?: Job }).job) || null;
}

export interface IBMStatusBackend {
  name: string;
  num_qubits?: number;
  operational?: boolean;
  pending_jobs?: number;
  status_msg?: string;
}

export interface IBMStatusPayload {
  ok: boolean;
  configured?: boolean;
  credential_state?: string;
  active_instance?: string;
  plan?: string;
  is_free_plan?: boolean;
  per_second_usd?: number;
  usage_consumed_seconds?: number | null;
  usage_limit_seconds?: number | null;
  usage_remaining_seconds?: number | null;
  backends?: IBMStatusBackend[];
  error?: string;
}

export async function fetchIBMStatus(backend?: string): Promise<IBMStatusPayload | null> {
  try {
    const qs = backend ? `?backend=${encodeURIComponent(backend)}` : '';
    const res = await apiFetch(`${API_BASE}/api/quantum/ibm/status${qs}`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    return contract('quantum.ibm.status', await res.json()) as IBMStatusPayload;
  } catch {
    return null;
  }
}

export interface HardwarePreflightResult {
  success?: boolean;
  dry_run?: boolean;
  backend?: string;
  num_circuits?: number;
  shots?: number;
  isa_two_qubit_gates?: number;
  isa_depth?: number;
  physical_layout?: number[];
  estimated_seconds?: number;
  estimated_usd?: number;
  usage_remaining_seconds?: number | null;
  plan?: string;
  error?: string;
}

export async function runHardwarePreflight(params: {
  session_id: string;
  source_job_id?: string;
  qasm?: string;
  backend?: string;
  shots?: number;
  seed?: number;
}): Promise<HardwarePreflightResult> {
  const res = await apiFetch(`${API_BASE}/api/experiments/hardware/preflight`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify(params),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) {
    throw new Error(String(body.message || body.error || `hardware preflight refused (HTTP ${res.status})`).slice(0, 280));
  }
  return contract('experiments.hardware.preflight', body) as unknown as HardwarePreflightResult;
}

export interface QECHardwareParams {
  sessionId: string;
  sourceJobId?: string;
  codeName: string;
  n: number;
  k: number;
  d: number;
  rounds: number;
  decoder?: string;
  qasm?: string;
  backend: string;
  shots: number;
  deferred?: boolean;
}

export async function prepareQECHardware(params: QECHardwareParams): Promise<HardwarePrepareResult> {
  const res = await apiFetch(`${API_BASE}/api/experiments/qec/hardware/prepare`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: params.sessionId,
      source_job_id: params.sourceJobId,
      code_name: params.codeName,
      n: params.n,
      k: params.k,
      d: params.d,
      rounds: params.rounds,
      decoder: params.decoder ?? 'pymatching',
      ...(params.qasm ? { qasm: params.qasm } : {}),
      backend: params.backend,
      shots: params.shots,
      ...(params.deferred ? { deferred: true } : {}),
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `QEC hardware prepare refused (HTTP ${res.status})`).slice(0, 280));
  const checked = contract('hardware.prepare', body) as { binding?: string; spec?: Record<string, unknown> };
  return { binding: String(checked.binding || ''), spec: checked.spec || {}, pricing: (checked as { pricing?: Record<string, unknown> }).pricing };
}

export async function launchQECHardware(
  params: QECHardwareParams & {
    mandateRef: string;
    budgetUsd: number;
    requestId: string;
    jurisdiction: string;
  },
): Promise<Job | null> {
  const res = await apiFetch(`${API_BASE}/api/experiments/qec/hardware`, {
    method: 'POST',
    cache: 'no-store',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({
      session_id: params.sessionId,
      source_job_id: params.sourceJobId,
      code_name: params.codeName,
      n: params.n,
      k: params.k,
      d: params.d,
      rounds: params.rounds,
      decoder: params.decoder ?? 'pymatching',
      ...(params.qasm ? { qasm: params.qasm } : {}),
      backend: params.backend,
      shots: params.shots,
      budget_usd: params.budgetUsd,
      mandate_ref: params.mandateRef,
      request_id: params.requestId,
      ...(params.deferred ? { deferred: true } : {}),
      caller_jurisdictions: [params.jurisdiction],
      caller_export_class: 'public',
      export_reviewed: true,
    }),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) throw new Error(String(body.message || body.error || `QEC hardware launch refused (HTTP ${res.status})`).slice(0, 280));
  return ((contract('hardware.launch', body) as { job?: Job }).job) || null;
}

export async function fetchAccess(): Promise<AccessState | null> {
  try {
    const raw = await dedupedGet<Record<string, unknown>>(`${API_BASE}/api/access`, {
      headers: authHeaders(),
    });
    const data = contract('access', raw) as unknown as AccessState;
    if (data.mode !== 'local_private' && data.mode !== 'multi_lab') return null;
    setMultiLabAuthRequired(data.mode === 'multi_lab');
    return data;
  } catch (err) {
    console.error('Failed to fetch access posture:', err);
    return null;
  }
}

/** Probe an explicit operator bearer without mutating module auth state. */
export async function probeOperatorAccess(token: string): Promise<AccessState | null> {
  const bearer = token.trim();
  if (!bearer) return null;
  try {
    const raw = await dedupedGet<Record<string, unknown>>(`${API_BASE}/api/access`, {
      cache: 'no-store',
      headers: { Authorization: `Bearer ${bearer}` },
    });
    return contract('access', raw) as unknown as AccessState;
  } catch {
    return null;
  }
}

export interface SessionListParams {
  limit?: number;
  offset?: number;
  q?: string;
  status?: string;
}

// E-14: the server already supports limit/offset/q/status; the console sent
// none, so a large workspace loaded everything and filtered 50 rows locally.
export async function fetchSessionsResult(
  params: SessionListParams = {},
): Promise<
  | { ok: true; sessions: Session[]; total: number; hasMore: boolean }
  | { ok: false; error: string; failure: ApiFailure }
> {
  try {
    const qs = new URLSearchParams();
    if (params.limit !== undefined) qs.set('limit', String(params.limit));
    if (params.offset) qs.set('offset', String(params.offset));
    if (params.q && params.q.trim()) qs.set('q', params.q.trim());
    if (params.status) qs.set('status', params.status);
    const suffix = qs.toString();
    const data = await dedupedGet<{ sessions?: Session[]; total?: number; has_more?: boolean }>(
      `${API_BASE}/api/sessions${suffix ? `?${suffix}` : ''}`,
      { headers: authHeaders() },
    );
    contract('sessions.list', data);
    const sessions = data.sessions || [];
    return {
      ok: true,
      sessions,
      total: typeof data.total === 'number' ? data.total : sessions.length,
      hasMore: data.has_more === true,
    };
  } catch (err) {
    const failure = failedResult(err, '/api/sessions');
    if (failure.failure.status !== 401) {
      console.error('Failed to fetch sessions:', err);
    }
    return failure;
  }
}

export async function fetchSessions(): Promise<Session[]> {
  const result = await fetchSessionsResult();
  return result.ok ? result.sessions : [];
}

export async function fetchSession(sessionId: string): Promise<Session | null> {
  try {
    return (await requestOperation('fetchSession', { params: { id: sessionId } })) as Session;
  } catch (err) {
    console.error('Failed to fetch session:', err);
    return null;
  }
}

export async function createSession(
  title: string,
  spendLimitUSD: number = 100,
  targetMolecule?: string,
  fresh?: boolean,
  researchGoal?: string
): Promise<Session | null> {
  try {
    return (await requestOperation('createSession', {
      body: {
        title,
        spend_limit_usd: spendLimitUSD,
        target_molecule: targetMolecule,
        ...(researchGoal?.trim() ? { research_goal: researchGoal.trim() } : {}),
        fresh: fresh ?? false,
      },
    })) as unknown as Session;
  } catch (err) {
    console.error('Failed to create session:', err);
    return null;
  }
}

export type DeleteSessionResult =
  | { ok: true; receiptFailed?: string }
  | { ok: false; error: string; blockers: string[]; code: string | null; status: number | null };

export async function deleteSession(
  sessionId: string,
  opts: { acknowledgePublicationLoss?: boolean } = {},
): Promise<DeleteSessionResult> {
  try {
    const data = await requestOperation('deleteSession', {
      params: { id: sessionId },
      ...(opts.acknowledgePublicationLoss ? { query: { acknowledge_publication_loss: '1' } } : {}),
    });
    if (data.deleted !== true) {
      return { ok: false, error: 'backend did not confirm the deletion', blockers: [], code: null, status: null };
    }
    return { ok: true, receiptFailed: data.receipt === 'failed' ? data.receipt_error || 'audit receipt failed' : undefined };
  } catch (err) {
    console.error('Failed to delete session:', err);
    const operation = err instanceof OperationError ? err : null;
    const raw = operation?.details?.blockers;
    const blockers = Array.isArray(raw) ? raw.filter((item): item is string => typeof item === 'string') : [];
    return {
      ok: false,
      error: err instanceof Error ? err.message : String(err),
      blockers,
      code: operation?.code ?? null,
      status: operation?.status ?? null,
    };
  }
}

export async function fetchToolObservation(
  sessionId: string,
  observationId: string,
): Promise<{ ok: true; tool: string; data: unknown } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/observations/${encodeURIComponent(observationId)}`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('observations.detail', payload) as Record<string, unknown>;
    return { ok: true, tool: String(checked.tool ?? ''), data: checked.data };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function fetchMessages(sessionId: string): Promise<ChatMessage[]> {
  try {
    const data = await requestOperation('fetchMessages', { params: { id: sessionId } });
    return (data.messages || []) as unknown as ChatMessage[];
  } catch (err) {
    console.error('Failed to fetch messages:', err);
    return [];
  }
}

export async function sendChatMessage(sessionId: string, content: string, requestId?: string, agentId?: string): Promise<{ user: ChatMessage; assistant: ChatMessage; followUps?: Array<{ label: string; prompt: string; kind?: string }> } | null> {
  try {
    const data = (await requestOperation('sendChatMessage', {
      query: { session_id: sessionId },
      body: { session_id: sessionId, role: 'user', content, ...(requestId ? { request_id: requestId } : {}), ...(agentId ? { agent_id: agentId } : {}) },
    })) as unknown as {
      user?: ChatMessage;
      user_message?: ChatMessage;
      assistant?: ChatMessage;
      assistant_message?: ChatMessage;
      model?: string;
      duration_ms?: number;
      follow_ups?: Array<{ label: string; prompt: string; kind?: string }>;
    };
    const assistant = data.assistant || data.assistant_message;
    if (assistant && data.model && !assistant.model) assistant.model = data.model;
    if (assistant && data.duration_ms != null && assistant.duration_ms == null) {
      assistant.duration_ms = data.duration_ms;
    }
    const user = data.user || data.user_message;
    return user && assistant ? { user, assistant, followUps: data.follow_ups } : null;
  } catch (err) {
    console.error('Failed to send chat message:', err);
    return null;
  }
}

export interface StreamDone {
  user: ChatMessage;
  assistant: ChatMessage;
  proposal?: unknown;
  campaign?: import('@/types').CampaignState;
  model?: string;
  duration_ms?: number;
  usage?: Record<string, number>;
}

// StreamAcceptedError means the server already stored this prompt (it sent
// `started`) and the stream then failed before `done`. A unary retry would
// insert a second user row. The caller re-answers the stored turn instead.
export class StreamAcceptedError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'StreamAcceptedError';
  }
}

// Streaming twin of sendChatMessage: tokens arrive live via SSE
// (token events), then a done event carries the stored records.
// Throws on transport failure so the caller can fall back to unary.
// A failure after `started` throws StreamAcceptedError.
export interface StreamToolEvent {
  type: 'tool_start' | 'tool_result';
  id?: string;
  observation_id?: string;
  tool: string;
  round?: number;
  ok?: boolean;
  error?: string;
  preview?: string;
}

export async function streamChatMessage(
  sessionId: string,
  content: string,
  onToken: (text: string) => void,
  signal?: AbortSignal,
  requestId?: string,
  onToolEvent?: (ev: StreamToolEvent) => void,
  agentId?: string,
): Promise<StreamDone> {
  const res = await apiFetch(`${API_BASE}/api/chat/stream?session_id=${encodeURIComponent(sessionId)}`, {
    method: 'POST',
    headers: authHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ session_id: sessionId, role: 'user', content, ...(requestId ? { request_id: requestId } : {}), ...(agentId ? { agent_id: agentId } : {}) }),
    signal,
  });
  if (!res.ok || !res.body) throw new Error(`stream refused (HTTP ${res.status})`);
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  let done: StreamDone | null = null;
  let accepted = false;
  const fail = (message: string): never => {
    throw accepted ? new StreamAcceptedError(message) : new Error(message);
  };
  let lastFrameAt = Date.now();
  const readWithStallTimeout = async (ms: number): Promise<ReadableStreamReadResult<Uint8Array>> => {
    let timer: ReturnType<typeof setTimeout> | null = null;
    try {
      return await Promise.race([
        reader.read(),
        new Promise<never>((_, reject) => {
          timer = setTimeout(() => {
            reject(accepted ? new StreamAcceptedError('stream stalled — retry') : new Error('stream stalled — retry'));
            void reader.cancel().catch(() => undefined);
          }, ms);
          if (typeof (timer as unknown as { unref?: unknown }).unref === 'function') {
            (timer as unknown as { unref(): void }).unref();
          }
        }),
      ]);
    } finally {
      if (timer !== null) clearTimeout(timer);
    }
  };
  for (;;) {
    const remaining = STREAM_STALL_MS - (Date.now() - lastFrameAt);
    if (remaining <= 0) {
      void reader.cancel().catch(() => undefined);
      fail('stream stalled — retry');
    }
    const { value, done: readerDone } = await readWithStallTimeout(remaining);
    // Bytes arriving at all proves the transport is alive (server comment
    // heartbeats carry no data: frames); parsed frames refresh it too.
    // Only a fully silent socket trips the stall detector.
    if (value) {
      lastFrameAt = Date.now();
      buf += decoder.decode(value, { stream: true });
    }
    let idx: number;
    while ((idx = buf.indexOf('\n\n')) !== -1) {
      const frame = buf.slice(0, idx);
      buf = buf.slice(idx + 2);
      const event = /event:\s*(\S+)/.exec(frame)?.[1] || '';
      const dataRaw = frame
        .split('\n')
        .filter((l) => l.startsWith('data:'))
        .map((l) => l.slice(5).trim())
        .join('\n');
      if (!dataRaw) continue;
      if (event === 'token') {
        try {
          onToken((JSON.parse(dataRaw) as { text: string }).text || '');
        } catch {
          /* partial frame — next read completes it */
        }
      } else if (event === 'tool_start' || event === 'tool_result') {
        try {
          const parsed = JSON.parse(dataRaw) as Omit<StreamToolEvent, 'type'>;
          onToolEvent?.({ ...parsed, type: event });
        } catch {
          /* partial frame */
        }
      } else if (event === 'started') {
        accepted = true;
      } else if (event === 'done') {
        const d = JSON.parse(dataRaw) as StreamDone;
        if (d.assistant && d.model && !d.assistant.model) d.assistant.model = d.model;
        done = d;
      } else if (event === 'error') {
        fail((JSON.parse(dataRaw) as { error: string }).error || 'stream error');
      }
    }
    if (readerDone) break;
  }
  if (!done) return fail('stream ended without done event');
  return contract('chat.stream.done', done);
}

export async function runTribunal(
  sessionId: string,
  prompt: string
): Promise<{ tribunal: import('@/types').TribunalResult; assistant_message: ChatMessage; campaign?: import('@/types').CampaignState } | null> {
  try {
    return (await requestOperation('runTribunal', {
      body: { session_id: sessionId, prompt },
    })) as unknown as {
      tribunal: import('@/types').TribunalResult;
      assistant_message: ChatMessage;
      campaign?: import('@/types').CampaignState;
    };
  } catch (err) {
    console.error('Failed to run tribunal:', err);
    return null;
  }
}

export async function streamTribunal(
  sessionId: string,
  prompt: string,
  callbacks: {
    onStart?: (roles: string[]) => void;
    onTurn?: (turn: import('@/types').TribunalTurn) => void;
  } = {},
): Promise<{ tribunal: import('@/types').TribunalResult; assistant_message?: ChatMessage; campaign?: import('@/types').CampaignState } | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/chat/tribunal`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Accept: 'text/event-stream',
        ...authHeaders(),
      },
      body: JSON.stringify({ session_id: sessionId, prompt, stream: true }),
    });
    if (!res.ok) {
      const txt = await res.text().catch(() => '');
      throw new Error(txt || `Tribunal failed (HTTP ${res.status})`);
    }
    const contentType = res.headers.get('content-type') || '';
    if (!contentType.includes('text/event-stream') || !res.body) {
      const json = (await res.json()) as {
        tribunal: import('@/types').TribunalResult;
        assistant_message?: ChatMessage;
        campaign?: import('@/types').CampaignState;
      };
      if (json?.tribunal?.turns) {
        for (const t of json.tribunal.turns) callbacks.onTurn?.(t);
      }
      return json;
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let donePayload: {
      tribunal: import('@/types').TribunalResult;
      assistant_message?: ChatMessage;
      campaign?: import('@/types').CampaignState;
    } | null = null;
    let streamError: string | null = null;

    const handleFrame = (frame: string) => {
      let event = 'message';
      const dataLines: string[] = [];
      for (const line of frame.split(/\r?\n/)) {
        if (line.startsWith('event:')) event = line.slice(6).trim();
        else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
      }
      if (dataLines.length === 0) return;
      const raw = dataLines.join('\n');
      let parsed: Record<string, unknown>;
      try {
        parsed = JSON.parse(raw) as Record<string, unknown>;
      } catch {
        return;
      }
      if (event === 'start' && Array.isArray(parsed.roles)) {
        callbacks.onStart?.(parsed.roles.map(String));
      } else if (event === 'turn') {
        callbacks.onTurn?.(parsed as unknown as import('@/types').TribunalTurn);
      } else if (event === 'done') {
        donePayload = parsed as unknown as {
          tribunal: import('@/types').TribunalResult;
          assistant_message?: ChatMessage;
          campaign?: import('@/types').CampaignState;
        };
      } else if (event === 'error') {
        streamError = String(parsed.error || 'Tribunal stream error');
      }
    };

    for (;;) {
      const { value, done } = await reader.read();
      if (value) {
        buffer += decoder.decode(value, { stream: !done });
        const parts = buffer.split(/\r?\n\r?\n/);
        buffer = parts.pop() ?? '';
        for (const frame of parts) {
          if (frame.trim()) handleFrame(frame);
        }
      }
      if (done) {
        if (buffer.trim()) handleFrame(buffer);
        break;
      }
    }
    if (streamError) throw new Error(streamError);
    return donePayload
      ? (contract('tribunal.run', donePayload) as unknown as {
          tribunal: import('@/types').TribunalResult;
          assistant_message?: ChatMessage;
          campaign?: import('@/types').CampaignState;
        })
      : null;
  } catch (err) {
    console.error('Failed to stream tribunal:', err);
    throw err;
  }
}

// T-16: resume a tribunal from an exported turn bundle (R4 flow). The
// route exists with no surface yet — this client is the future console
// flow's calling convention (session-scoped, bearer-or-cookie like
// runTribunal). Refusals surface verbatim, never null-swallowed.
export async function resumeTribunal(
  sessionId: string,
  prompt: string,
  bundle: unknown
): Promise<{ tribunal: import('@/types').TribunalResult; assistant_message: ChatMessage; campaign?: import('@/types').CampaignState } | { error: string } | null> {
  try {
    return (await requestOperation('resumeTribunal', {
      body: { session_id: sessionId, prompt, bundle },
    })) as unknown as {
      tribunal: import('@/types').TribunalResult;
      assistant_message: ChatMessage;
      campaign?: import('@/types').CampaignState;
    };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to resume tribunal:', err);
    return null;
  }
}

/** B1: launch names a server-minted proposal; it never re-states the plan. */
export interface ProposalRef {
  proposalId: string;
  digest: string;
}

export interface MintedProposal {
  id: string;
  session_id: string;
  message_id?: string;
  digest: string;
  body: {
    source: string;
    target: string;
    qasm: string;
    backend: string;
    shots: number;
    seed: number;
    max_cost_usd: number;
    classical_anchor?: string;
    spend_estimate?: string;
    designed_by?: string;
  };
  basis_campaign_rev: number;
  basis_calibration_digest?: string;
  status: 'offered' | 'launched' | 'failed' | 'dismissed' | string;
  launched_job_id?: string;
  created_at: string;
}

export type MintProposalResult =
  | { ok: true; proposal: MintedProposal }
  | { ok: false; error: string; failure?: ApiFailure };

export async function mintProposal(
  sessionId: string,
  source: 'campaign' | 'message',
  options: { messageId?: string; downgrade?: 'simulator' } = {},
): Promise<MintProposalResult> {
  try {
    const data = (await requestOperation('mintProposal', {
      body: {
        session_id: sessionId,
        source,
        ...(options.messageId ? { message_id: options.messageId } : {}),
        ...(options.downgrade ? { downgrade: options.downgrade } : {}),
      },
    })) as unknown as { proposal: MintedProposal };
    if (!data?.proposal?.id || !data.proposal.digest) {
      return { ok: false, error: 'proposal mint returned no identity' };
    }
    return { ok: true, proposal: data.proposal };
  } catch (err) {
    return failedResult(err, '/api/proposals');
  }
}

export interface ProposalRecord {
  id: string;
  session_id: string;
  message_id?: string;
  digest: string;
  body: import('@/types').Proposal;
  status: string;
  launched_job_id?: string;
  created_at: string;
}

export async function fetchProposals(sessionId: string): Promise<ProposalRecord[]> {
  try {
    const res = await apiFetch(`${API_BASE}/api/proposals?session_id=${encodeURIComponent(sessionId)}`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const data = contract('proposals.list', (await res.json()) as Record<string, unknown>) as unknown as {
      proposals?: ProposalRecord[];
    };
    return data.proposals ?? [];
  } catch (err) {
    console.error('Failed to fetch proposal history:', err);
    return [];
  }
}

export async function dismissProposal(
  proposalId: string,
  reason = '',
): Promise<{ ok: boolean; error?: string; status?: string }> {
  try {
    const data = (await requestOperation('dismissProposal', {
      params: { id: proposalId },
      body: { reason },
    })) as unknown as {
      status?: string;
    };
    return { ok: true, status: data.status };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface LaunchProposalOptions {
  mandateRef?: string;
  /** C11: launch under a signed run allowance instead of a per-job mandate. */
  runAllowanceId?: string;
  requestId?: string;
  grantChain?: string[];
  inputLabels?: string[];
  callerJurisdictions?: string[];
  callerExportClass?: string;
  exportReviewed?: boolean;
}

export type LaunchProposalResult =
  | { job: Job; loop: Loop }
  | { error: string }
  | { outcome: 'unknown'; requestId?: string };

export async function launchProposal(
  sessionId: string,
  ref: ProposalRef,
  options: LaunchProposalOptions = {},
): Promise<LaunchProposalResult> {
  try {
    return (await requestOperation('launchProposal', {
      body: {
        session_id: sessionId,
        proposal_id: ref.proposalId,
        digest: ref.digest,
        ...(options.mandateRef !== undefined ? { mandate_ref: options.mandateRef } : {}),
        ...(options.runAllowanceId !== undefined ? { run_allowance_id: options.runAllowanceId } : {}),
        ...(options.requestId !== undefined ? { request_id: options.requestId } : {}),
        ...(options.grantChain !== undefined ? { grant_chain: options.grantChain } : {}),
        ...(options.inputLabels !== undefined ? { input_labels: options.inputLabels } : {}),
        ...(options.callerJurisdictions !== undefined ? { caller_jurisdictions: options.callerJurisdictions } : {}),
        ...(options.callerExportClass !== undefined ? { caller_export_class: options.callerExportClass } : {}),
        ...(options.exportReviewed !== undefined ? { export_reviewed: options.exportReviewed } : {}),
      },
    })) as unknown as { job: Job; loop: Loop };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to launch proposal:', err);
    return { outcome: 'unknown', ...(options.requestId ? { requestId: options.requestId } : {}) };
  }
}

export async function steerLoop(
  loopId: string,
  text: string,
): Promise<{ ok: true; steer: import('@/types').LoopSteer } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('steerLoop', { params: { id: loopId }, body: { text } })) as unknown as {
      steer: import('@/types').LoopSteer;
    };
    return { ok: true, steer: data.steer };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchLoopSteers(loopId: string): Promise<import('@/types').LoopSteer[]> {
  try {
    const res = await apiFetch(`${API_BASE}/api/loops/${encodeURIComponent(loopId)}/steers`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const data = contract('loop.steers', (await res.json()) as Record<string, unknown>) as unknown as {
      steers?: import('@/types').LoopSteer[];
    };
    return data.steers ?? [];
  } catch (err) {
    console.error('Failed to fetch queued steers:', err);
    return [];
  }
}

export async function updateLoopSteer(
  loopId: string,
  steerId: string,
  text: string,
): Promise<{ ok: true; steer: import('@/types').LoopSteer } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/loops/${encodeURIComponent(loopId)}/steers/${encodeURIComponent(steerId)}`,
      {
        method: 'PATCH',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ text }),
      },
    );
    if (!res.ok) return { ok: false, error: `steer edit refused (${res.status})` };
    const data = contract('loop.steer.update', (await res.json()) as Record<string, unknown>) as unknown as {
      steer: import('@/types').LoopSteer;
    };
    return { ok: true, steer: data.steer };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function cancelLoopSteer(
  loopId: string,
  steerId: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/loops/${encodeURIComponent(loopId)}/steers/${encodeURIComponent(steerId)}`,
      { method: 'DELETE', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return { ok: false, error: `steer cancel refused (${res.status})` };
    contract('loop.steer.cancel', (await res.json()) as Record<string, unknown>);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface RunAllowanceView {
  id: string;
  tenant_id: string;
  session_id: string;
  campaign_id?: string;
  backend: string;
  job_types: string[];
  max_per_job_usd: number;
  max_total_usd: number;
  remaining_usd: number;
  max_jobs: number;
  jobs_used: number;
  shots_cap: number;
  status: 'active' | 'suspended' | 'exhausted' | 'expired' | 'revoked' | string;
  suspended_reason?: string;
  issued_at: string;
  expires_at: string;
  signer_pubkey_hex: string;
  scope_digest: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
}

export async function fetchRunAllowances(
  sessionId: string,
): Promise<{ ok: true; allowances: RunAllowanceView[] } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('fetchRunAllowances', { query: { session_id: sessionId } })) as unknown as {
      allowances?: RunAllowanceView[];
    };
    return { ok: true, allowances: data.allowances ?? [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function mintRunAllowance(payload: {
  session_id: string;
  campaign_id?: string;
  backend: string;
  job_types?: string[];
  max_per_job_usd: number;
  max_total_usd: number;
  max_jobs: number;
  shots_cap: number;
  expires_at: string;
  nonce: string;
  signer_pubkey_hex: string;
  signature_hex: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}): Promise<{ ok: true; allowance: RunAllowanceView } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('mintRunAllowance', { body: payload })) as unknown as {
      allowance: RunAllowanceView;
    };
    return { ok: true, allowance: data.allowance };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function revokeRunAllowance(
  id: string,
  sessionId: string,
  reason: string,
): Promise<{ ok: boolean; error?: string }> {
  try {
    await requestOperation('revokeRunAllowance', {
      params: { id },
      body: { session_id: sessionId, reason },
    });
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchLoopParts(loopId: string): Promise<ApiResult<import('@/types').LoopPart[]>> {
  try {
    const data = await requestOperation('fetchLoopParts', { params: { id: loopId } });
    return { ok: true, data: (data.parts || []) as import('@/types').LoopPart[] };
  } catch (err) {
    return failedResult(err, `/api/loops/${loopId}/parts`);
  }
}

export async function fetchTasksResult(sessionId: string): Promise<ApiResult<import('@/types').Task[]>> {
  try {
    const data = await requestOperation('fetchTasksResult', { query: { session_id: sessionId } });
    return { ok: true, data: (data.tasks || []) as import('@/types').Task[] };
  } catch (err) {
    return failedResult(err, `/api/tasks?session_id=${sessionId}`);
  }
}

export async function createTask(
  sessionId: string,
  title: string,
  sourceDomain = '',
  sourceId = '',
  requestId?: string,
): Promise<{ ok: true; task: import('@/types').Task } | { ok: false; error: string; unknown: boolean }> {
  try {
    const task = (await requestOperation('createTask', {
      body: { session_id: sessionId, title, source_domain: sourceDomain, source_id: sourceId, ...(requestId ? { request_id: requestId } : {}) },
    })) as import('@/types').Task;
    return { ok: true, task };
  } catch (err) {
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

/** C8: create a plan's tasks in one idempotent batch (order preserved). */
export async function createTasksBatch(
  sessionId: string,
  tasks: Array<{ title: string; source_domain?: string; source_id?: string; order?: number }>,
  requestId?: string,
): Promise<{ ok: true; tasks: import('@/types').Task[] } | { ok: false; error: string; unknown: boolean }> {
  try {
    const data = (await requestOperation('createTasksBatch', {
      body: {
        session_id: sessionId,
        tasks,
        ...(requestId ? { request_id: requestId } : {}),
      },
    })) as unknown as { tasks?: import('@/types').Task[] };
    return { ok: true, tasks: data.tasks ?? [] };
  } catch (err) {
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function updateTaskStatus(
  taskId: string,
  sessionId: string,
  status: 'open' | 'done',
  requestId?: string,
): Promise<{ ok: true; task: import('@/types').Task } | { ok: false; error: string; unknown: boolean }> {
  try {
    const task = (await requestOperation('updateTaskStatus', {
      params: { id: taskId }, body: { session_id: sessionId, status, ...(requestId ? { request_id: requestId } : {}) },
    })) as import('@/types').Task;
    return { ok: true, task };
  } catch (err) {
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function fetchLoopsResult(sessionId?: string | null): Promise<ApiResult<Loop[]>> {
  try {
    // K2: session-scoped when a session is active — the header counts
    // this session's loops, not the fleet's. Unset keeps the global view.
    const data = await requestOperation('fetchLoopsResult', {
      query: { session_id: sessionId || undefined },
    });
    return { ok: true, data: (data.loops || []) as Loop[] };
  } catch (err) {
    console.error('Failed to fetch loops:', err);
    return failedResult(err, '/api/loops');
  }
}

export async function fetchLoops(sessionId?: string | null): Promise<Loop[]> {
  const result = await fetchLoopsResult(sessionId);
  return result.ok ? result.data : [];
}

export async function fetchEventsResult(sessionId?: string, beforeId?: number): Promise<ApiResult<LedgerEvent[]>> {
  if (!sessionId) return { ok: true, data: [] };
  try {
    const data = await requestOperation('fetchEventsResult', { query: { session_id: sessionId, ...(beforeId ? { before_id: beforeId } : {}) } });
    return { ok: true, data: (data.events || []) as LedgerEvent[] };
  } catch (err) {
    console.error('Failed to fetch events:', err);
    return failedResult(err, '/api/events');
  }
}

export async function fetchMolecularADMET(smiles: string): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchMolecularADMET', { query: { smiles } })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch ADMET profile:', err);
    return null;
  }
}

export async function evaluateDiscoveryPipeline(
  target: string,
  candidates: Array<{ name: string; smiles: string }>
): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('evaluateDiscoveryPipeline', {
      body: { target, candidates },
    })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to evaluate discovery pipeline:', err);
    return null;
  }
}

export interface ExperimentExportEnvelope {
  ok: boolean;
  payload: {
    export_version: string;
    session_id: string;
    exported_at: string;
    campaign: import('@/types').CampaignState;
    jobs: Array<Record<string, unknown>>;
  };
  envelope: {
    algorithm: string;
    domain: string;
    payload_sha256: string;
    signed: boolean;
    signature: string;
    signer_pubkey: string;
    note: string;
  };
}

export async function fetchExperimentExport(sessionId: string): Promise<ExperimentExportEnvelope> {
  const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/experiment-export`, {
    cache: 'no-store',
    headers: authHeaders(),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) {
    throw new Error(String(body.message || body.error || `experiment export refused (HTTP ${res.status})`).slice(0, 280));
  }
  return contract('experiment.export', body) as unknown as ExperimentExportEnvelope;
}

export async function fetchSessionROCrate(sessionId: string): Promise<Record<string, unknown>> {
  const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/rocrate`, {
    cache: 'no-store',
    headers: authHeaders(),
  });
  const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  if (!res.ok) {
    throw new Error(String(body.message || body.error || `RO-Crate export refused (HTTP ${res.status})`).slice(0, 280));
  }
  return contract('session.rocrate', body) as unknown as Record<string, unknown>;
}

export async function fetchCampaignResult(sessionId: string): Promise<ApiResult<import('@/types').CampaignState | null>> {
  const pathTemplate = '/api/sessions/{id}/campaign';
  const path = pathTemplate.replace('{id}', encodeURIComponent(sessionId));
  try {
    const data = await dedupedGet<import('@/types').CampaignState>(
      `${API_BASE}${path}`,
      { headers: authHeaders() },
    );
    return { ok: true, data: contract('campaign', data) };
  } catch (err) {
    console.error('Failed to fetch campaign state:', err);
    return failedResult(err, path);
  }
}

export async function fetchCampaignState(sessionId: string): Promise<import('@/types').CampaignState | null> {
  const result = await fetchCampaignResult(sessionId);
  return result.ok ? result.data : null;
}

export async function synthesizeCampaign(sessionId: string, prompt: string): Promise<import('@/types').CampaignState | null> {
  // Refusal (HTTP !ok) returns null so the caller renders "refused".
  // Transport failure throws so the caller can distinguish it from refusal.
  try {
    return (await requestOperation('synthesizeCampaign', {
      params: { id: sessionId },
      body: { prompt },
    })) as unknown as import('@/types').CampaignState;
  } catch (err) {
    if (err instanceof OperationError && err.status !== null) return null;
    throw err;
  }
}

export async function fetchAutoresearchHarnesses(): Promise<{ harnesses: import('@/types').AutoresearchHarness[]; docker_runner: Record<string, unknown> | null }> {
  try {
    return (await requestOperation('fetchAutoresearchHarnesses')) as unknown as {
      harnesses: import('@/types').AutoresearchHarness[];
      docker_runner: Record<string, unknown> | null;
    };
  } catch (err) {
    console.error('Failed to fetch autoresearch harnesses:', err);
    return { harnesses: [], docker_runner: null };
  }
}

export async function startAutoresearchLoop(
  harnessId: string,
  maxIterations: number = 20,
  initialArtifact?: string,
  sessionId?: string
): Promise<import('@/types').AutoresearchLoop | null> {
  try {
    return (await requestOperation('startAutoresearchLoop', {
      body: {
        session_id: sessionId || '',
        harness_id: harnessId,
        max_iterations: maxIterations,
        initial_artifact: initialArtifact || '',
      },
    })) as unknown as import('@/types').AutoresearchLoop;
  } catch (err) {
    console.error('Failed to start autoresearch loop:', err);
    return null;
  }
}

export async function steerAutoresearchLoop(
  loopId: string,
  text: string,
): Promise<{ ok: true; steer: import('@/types').LoopSteer } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/autoresearch/loops/${encodeURIComponent(loopId)}/steer`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ text }),
    });
    if (!res.ok) {
      const detail = await res.text().catch(() => '');
      return { ok: false, error: detail.slice(0, 280) || `steer refused (${res.status})` };
    }
    const data = contract('autoresearch.steer', (await res.json()) as Record<string, unknown>) as unknown as {
      steer: import('@/types').LoopSteer;
    };
    return { ok: true, steer: data.steer };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export type ApprovalPlan = {
  id: string;
  statement: string;
  risk?: string;
  risk_categories?: string[];
  method?: string;
  observable?: string;
  acceptance_metric?: string;
  tolerance?: number;
  stop_rule?: string;
  budget_usd?: number;
  spec?: string;
  created_at?: string;
  deferred_until?: string;
  defer_reason?: string;
  review_feedback?: string;
  reviewed_at?: string;
};

export type PlanEdits = {
  statement?: string;
  method?: string;
  observable?: string;
  acceptance_metric?: string;
  tolerance?: number;
  stop_rule?: string;
  budget_usd?: number;
  spec?: Record<string, unknown>;
};

export type ToolApproval = {
  id: string;
  tool: string;
  args: string;
  args_truncated?: boolean;
  status: 'pending' | 'approved' | 'denied' | 'used' | string;
  reason?: string;
  requested_at: string;
  decided_at?: string;
  expires_at?: string;
  used_at?: string;
  expired?: boolean;
};

export async function fetchApprovals(sessionId: string): Promise<{ pending: ApprovalPlan[]; deferred: ApprovalPlan[] } | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/approvals`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const body = contract('approval.inbox', (await res.json()) as Record<string, unknown>) as unknown as {
      pending: ApprovalPlan[];
      deferred: ApprovalPlan[];
    };
    return { pending: body.pending || [], deferred: body.deferred || [] };
  } catch {
    return null;
  }
}

export async function decideApproval(
  sessionId: string,
  planId: string,
  decision: 'approve' | 'reject' | 'defer',
  options: { reason?: string; deferredUntil?: string; feedback?: string; edits?: PlanEdits } = {},
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const body: Record<string, unknown> = { decision };
    if (options.reason) body.reason = options.reason;
    if (options.deferredUntil) body.deferred_until = options.deferredUntil;
    if (options.feedback) body.feedback = options.feedback;
    if (options.edits && Object.keys(options.edits).length > 0) body.edits = options.edits;
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/approvals/${encodeURIComponent(planId)}`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const raw = await res.text();
    if (!res.ok) {
      let detail = raw;
      try {
        const parsed = JSON.parse(raw) as { message?: string; error?: string };
        detail = parsed.message || parsed.error || raw;
      } catch { /* raw */ }
      return { ok: false, error: String(detail || `approval refused (${res.status})`).slice(0, 280) };
    }
    contract('approval.decision', raw ? (JSON.parse(raw) as Record<string, unknown>) : {});
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchToolApprovals(sessionId: string): Promise<{ pending: ToolApproval[]; recent: ToolApproval[] } | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/tool-approvals`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const body = contract('tool_approval.inbox', (await res.json()) as Record<string, unknown>) as unknown as {
      pending: ToolApproval[];
      recent: ToolApproval[];
    };
    return { pending: body.pending || [], recent: body.recent || [] };
  } catch {
    return null;
  }
}

export async function decideToolApproval(
  sessionId: string,
  approvalId: string,
  decision: 'approve' | 'deny',
  reason?: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/tool-approvals/${encodeURIComponent(approvalId)}`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ decision, ...(reason ? { reason } : {}) }),
      },
    );
    const raw = await res.text();
    if (!res.ok) {
      let detail = raw;
      try {
        const parsed = JSON.parse(raw) as { message?: string; error?: string };
        detail = parsed.message || parsed.error || raw;
      } catch { /* raw */ }
      return { ok: false, error: String(detail || `tool approval refused (${res.status})`).slice(0, 280) };
    }
    contract('tool_approval.decision', raw ? (JSON.parse(raw) as Record<string, unknown>) : {});
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export type AgenticDigestEntry = {
  plan_id: string;
  job_id?: string;
  accepted?: boolean;
  status?: string;
  auto_approved?: boolean;
  notify?: boolean;
  risk?: string;
  at?: string;
};

export type AgenticDigest = {
  hours: number;
  entries: AgenticDigestEntry[];
  counts: { total: number; accepted: number; notify: number };
};

export async function fetchAgenticDigest(sessionId: string, hours = 24): Promise<AgenticDigest | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/agentic/digest?hours=${Math.max(1, Math.min(168, Math.round(hours)))}`,
      { cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    return contract('agentic.digest', (await res.json()) as Record<string, unknown>) as unknown as AgenticDigest;
  } catch {
    return null;
  }
}

export type SessionAgenticState = {
  session_id: string;
  agentic_enabled: boolean;
  agentic_locked: boolean;
  stages: Record<string, string>;
  max_act_budget_usd: number;
  source?: string;
};

/** Session-level agentic master switch (not the operator stage policy). */
export async function fetchSessionAgentic(sessionId: string): Promise<SessionAgenticState | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/agentic`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const raw = (await res.json()) as Record<string, unknown>;
    contract('session.agentic', raw);
    const body = raw as Partial<SessionAgenticState>;
    return {
      session_id: sessionId,
      agentic_enabled: body.agentic_enabled === true,
      agentic_locked: body.agentic_locked === true,
      stages: (body.stages || {}) as Record<string, string>,
      max_act_budget_usd: Number(body.max_act_budget_usd || 0),
      source: body.source,
    };
  } catch {
    return null;
  }
}

export async function setSessionAgentic(
  sessionId: string,
  enabled: boolean,
): Promise<{ ok: true; state: SessionAgenticState; paused_loops: number } | { ok: false; error: string; code?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/agentic`, {
      method: 'PUT',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ enabled }),
    });
    const raw = await res.text();
    let body: Record<string, unknown> = {};
    try {
      body = raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
    } catch {
      /* non-JSON refusal */
    }
    if (!res.ok) {
      return {
        ok: false,
        error: String(body.message || body.error || raw || `agentic update refused (${res.status})`).slice(0, 280),
        code: typeof body.code === 'string' ? body.code : undefined,
      };
    }
    contract('session.agentic.update', body);
    const policy = (body.policy || {}) as Record<string, unknown>;
    return {
      ok: true,
      state: {
        session_id: sessionId,
        agentic_enabled: body.agentic_enabled === true,
        agentic_locked: body.agentic_locked === true,
        stages: (policy.stages || {}) as Record<string, string>,
        max_act_budget_usd: Number(policy.max_act_budget_usd || 0),
      },
      paused_loops: Number(body.paused_loops || 0),
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchAutoresearchLoops(sessionId?: string): Promise<import('@/types').AutoresearchLoop[]> {
  try {
    if (sessionId) {
      const res = await apiFetch(
        `${API_BASE}/api/autoresearch/loops?session_id=${encodeURIComponent(sessionId)}`,
        { method: 'GET', cache: 'no-store', headers: authHeaders() },
      );
      if (!res.ok) return [];
      const data = (await res.json().catch(() => ({}))) as { loops?: unknown[] };
      return (data.loops || []) as unknown as import('@/types').AutoresearchLoop[];
    }
    const data = await requestOperation('fetchAutoresearchLoops');
    return (data.loops || []) as unknown as import('@/types').AutoresearchLoop[];
  } catch (err) {
    console.error('Failed to fetch autoresearch loops:', err);
    return [];
  }
}

export async function stepAutoresearchLoop(loopId: string): Promise<{ step: import('@/types').IterationRecord; state: import('@/types').AutoresearchLoop } | null> {
  try {
    return (await requestOperation('stepAutoresearchLoop', {
      params: { id: loopId },
      body: {},
    })) as unknown as { step: import('@/types').IterationRecord; state: import('@/types').AutoresearchLoop };
  } catch (err) {
    console.error('Failed to step autoresearch loop:', err);
    return null;
  }
}

export async function pauseAutoresearchLoop(loopId: string): Promise<import('@/types').AutoresearchLoop | null> {
  try {
    return (await requestOperation('pauseAutoresearchLoop', { params: { id: loopId }, body: {} })) as unknown as import('@/types').AutoresearchLoop;
  } catch (err) {
    console.error('Failed to pause autoresearch loop:', err);
    return null;
  }
}

export async function resumeAutoresearchLoop(loopId: string): Promise<import('@/types').AutoresearchLoop | null> {
  try {
    return (await requestOperation('resumeAutoresearchLoop', { params: { id: loopId }, body: {} })) as unknown as import('@/types').AutoresearchLoop;
  } catch (err) {
    console.error('Failed to resume autoresearch loop:', err);
    return null;
  }
}

export async function wakeAutoresearchLoop(loopId: string, requestId?: string): Promise<import('@/types').AutoresearchLoop | null> {
  try {
    return (await requestOperation('wakeAutoresearchLoop', {
      params: { id: loopId },
      body: requestId ? { request_id: requestId } : {},
    })) as unknown as import('@/types').AutoresearchLoop;
  } catch (err) {
    console.error('Failed to wake autoresearch loop:', err);
    return null;
  }
}

export async function stopAutoresearchLoop(loopId: string): Promise<import('@/types').AutoresearchLoop | null> {
  try {
    return (await requestOperation('stopAutoresearchLoop', { params: { id: loopId }, body: {} })) as unknown as import('@/types').AutoresearchLoop;
  } catch (err) {
    console.error('Failed to stop autoresearch loop:', err);
    return null;
  }
}

export async function fetchMetasearchProposals(): Promise<import('@/types').MetaProposal[]> {
  try {
    const data = await requestOperation('fetchMetasearchProposals');
    return (data.proposals || []) as unknown as import('@/types').MetaProposal[];
  } catch (err) {
    console.error('Failed to fetch metasearch proposals:', err);
    return [];
  }
}

export async function approveMetasearchProposal(
  proposalId: string,
  signer: string = 'console-operator'
): Promise<{ ok: true; success?: boolean; proposal?: unknown; message?: string } | { error: string } | null> {
  try {
    const data = await requestOperation('approveMetasearchProposal', { body: { proposal_id: proposalId, signer } });
    return { ok: true, ...data };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to approve proposal:', err);
    return null;
  }
}

export async function rejectMetasearchProposal(
  proposalId: string,
  signer: string = 'console-operator'
): Promise<{ ok: true; success?: boolean; proposal?: unknown; message?: string } | { error: string } | null> {
  try {
    const data = await requestOperation('rejectMetasearchProposal', { body: { proposal_id: proposalId, signer } });
    return { ok: true, ...data };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to reject proposal:', err);
    return null;
  }
}

export async function applyMetasearchProposal(
  proposalId: string
): Promise<{ ok: true; success?: boolean; proposal?: unknown; message?: string } | { error: string } | null> {
  try {
    const data = await requestOperation('applyMetasearchProposal', { body: { proposal_id: proposalId } });
    return { ok: true, ...data };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to apply proposal:', err);
    return null;
  }
}

export async function fetchFleet(): Promise<Record<string, unknown>> {
  try {
    return (await requestOperation('fetchFleet')) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch fleet:', err);
    return {
      backends: [],
      refused: true,
      refuse_reason: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function refreshCalibration(backend: string): Promise<{ ok: boolean; queue?: Record<string, unknown>; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/fleet/calibration/refresh`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ backend }),
    });
    const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('fleet.calibration', body);
    if (!res.ok) return { ok: false, error: String(checked.message || checked.error || `HTTP ${res.status}`).slice(0, 280) };
    return { ok: true, queue: (checked.queue as Record<string, unknown>) || undefined };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchRadar(): Promise<Record<string, unknown>> {
  try {
    return (await requestOperation('fetchRadar')) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch radar:', err);
    return { radar_endpoints: [], refused: true, refuse_reason: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchNotebooks(sessionId: string): Promise<{ ok: true; notebooks: import('@/types').SystematicNotebook[] } | { ok: false; error: string }> {
  try {
    const data = await requestOperation('fetchNotebooks', { query: { session_id: sessionId } });
    return { ok: true, notebooks: data.notebooks as unknown as import('@/types').SystematicNotebook[] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface CapabilitiesPayload {
  catalog_digest: string;
  signer_pubkey_hex?: string;
  tools?: unknown;
  disk?: Record<string, unknown>;
  harnesses?: string[];
  budget?: Record<string, number>;
  flags?: Record<string, boolean>;
  dependency_graph?: DependencyReadinessGraph;
}

export interface DependencyReadinessNode {
  id: string;
  kind: string;
  available?: boolean | null;
  status: string;
  detail: string;
  remediation: string;
  [key: string]: unknown;
}

export interface DependencyReadinessCapability {
  id: string;
  label: string;
  available: boolean;
  status: string;
  requires: string[];
  missing: string[];
  remediation: string[];
}

export interface DependencyReadinessGraph {
  schema: string;
  generated_at: string;
  probe_policy: string;
  nodes: DependencyReadinessNode[];
  capabilities: DependencyReadinessCapability[];
}

export async function fetchCanvasLayout(sessionId: string): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchCanvasLayout', {
      query: { session_id: sessionId },
    })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch canvas layout:', err);
    return null;
  }
}

export async function fetchWorkbenchLayout(sessionId: string): Promise<{ revision: number; document: Record<string, unknown> } | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/workbench/layout?session_id=${encodeURIComponent(sessionId)}`, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) return null;
    const data = (await res.json()) as { revision?: unknown; document?: unknown };
    if (typeof data.revision !== 'number' || !data.document || typeof data.document !== 'object') return null;
    contract('workbench.layout', data);
    return { revision: data.revision, document: data.document as Record<string, unknown> };
  } catch {
    return null;
  }
}

export async function saveWorkbenchLayout(
  sessionId: string,
  revision: number,
  document: Record<string, unknown>,
  requestId?: string,
): Promise<{ ok: boolean; revision?: number; conflict?: boolean; currentRevision?: number; unknown?: boolean; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/workbench/layout?session_id=${encodeURIComponent(sessionId)}`, {
      method: 'PUT',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ revision, document, ...(requestId ? { request_id: requestId } : {}) }),
    });
    if (res.status === 409) {
      const data = (await res.json().catch(() => ({}))) as { current_revision?: unknown };
      return {
        ok: false,
        conflict: true,
        currentRevision: typeof data.current_revision === 'number' ? data.current_revision : undefined,
        error: 'Layout changed elsewhere — reload to keep both.',
      };
    }
    if (!res.ok) return { ok: false, error: `HTTP ${res.status}` };
    const data = (await res.json()) as { revision?: unknown };
    if (typeof data.revision === 'number') {
      contract('workbench.save', data);
      return { ok: true, revision: data.revision };
    }
    return { ok: false, unknown: true, error: 'layout save receipt did not carry the new revision' };
  } catch (err) {
    return { ok: false, unknown: true, error: String(err) };
  }
}

export async function fetchWorkbenchView(
  sessionId: string,
): Promise<{ view_revision: number; view: Record<string, unknown> } | null> {
  try {
    const data = await dedupedGet<{ session_id?: unknown; view_revision?: unknown; view?: unknown }>(
      `${API_BASE}/api/workbench/view?session_id=${encodeURIComponent(sessionId)}`,
      { headers: authHeaders() },
    );
    if (
      typeof data.session_id === 'string' &&
      typeof data.view_revision === 'number' &&
      data.view &&
      typeof data.view === 'object'
    ) {
      contract('workbench.view', data);
      return { view_revision: data.view_revision, view: data.view as Record<string, unknown> };
    }
    return null;
  } catch {
    return null;
  }
}

export async function saveWorkbenchView(
  sessionId: string,
  viewRevision: number,
  view: Record<string, unknown>,
  requestId?: string,
): Promise<{
  ok: boolean;
  view_revision?: number;
  unchanged?: boolean;
  conflict?: boolean;
  currentViewRevision?: number;
  unknown?: boolean;
  error?: string;
}> {
  try {
    const res = await apiFetch(`${API_BASE}/api/workbench/view?session_id=${encodeURIComponent(sessionId)}`, {
      method: 'PUT',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ view_revision: viewRevision, view, ...(requestId ? { request_id: requestId } : {}) }),
    });
    if (res.status === 409) {
      const data = (await res.json().catch(() => ({}))) as { current_view_revision?: unknown };
      return {
        ok: false,
        conflict: true,
        currentViewRevision: typeof data.current_view_revision === 'number' ? data.current_view_revision : undefined,
        error: 'Viewport changed elsewhere — synced latest view.',
      };
    }
    if (!res.ok) return { ok: false, error: `HTTP ${res.status}` };
    const data = (await res.json()) as { view_revision?: unknown; unchanged?: unknown };
    if (typeof data.view_revision === 'number') {
      contract('workbench.view.save', data);
      return {
        ok: true,
        view_revision: data.view_revision,
        unchanged: data.unchanged === true,
      };
    }
    return { ok: false, unknown: true, error: 'view save receipt did not carry the new view_revision' };
  } catch (err) {
    return { ok: false, unknown: true, error: String(err) };
  }
}

export async function saveCanvasLayout(sessionId: string, layout: Record<string, unknown>): Promise<{ ok: boolean; error?: string }> {
  try {
    await requestOperation('saveCanvasLayout', { query: { session_id: sessionId }, body: layout });
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}
export async function fetchCapabilities(): Promise<CapabilitiesPayload | null> {
  try {
    return (await requestOperation('fetchCapabilities')) as unknown as CapabilitiesPayload;
  } catch (err) {
    console.error('Failed to fetch capabilities:', err);
    return null;
  }
}

export interface SkillSummary {
  name: string;
  description: string;
  role: string;
  tools: string[];
  source: 'seed' | 'user';
  enabled: boolean;
}

export interface SkillFault {
  code: string;
  skill: string;
  detail: string;
}

export interface SkillsCatalog {
  skills: SkillSummary[];
  faults: SkillFault[];
  limits: { max_skills: number; max_skill_bytes: number; max_description: number };
}

export async function toggleSkill(
  name: string,
  enabled: boolean,
): Promise<{ ok: true; enabled: boolean } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/skills/${encodeURIComponent(name)}`, {
      method: 'PUT',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ enabled }),
    });
    if (!res.ok) return { ok: false, error: `skill toggle refused (${res.status})` };
    const data = contract('skills.toggle', (await res.json()) as Record<string, unknown>) as unknown as {
      enabled: boolean;
    };
    return { ok: true, enabled: data.enabled };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function installSkill(
  name: string,
  content: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/skills`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ name, content }),
    });
    if (!res.ok) {
      const detail = await res.text().catch(() => '');
      return { ok: false, error: detail.slice(0, 280) || `install refused (${res.status})` };
    }
    contract('skills.install', (await res.json()) as Record<string, unknown>);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function removeSkill(name: string): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/skills/${encodeURIComponent(name)}`, {
      method: 'DELETE',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return { ok: false, error: `remove refused (${res.status})` };
    contract('skills.remove', (await res.json()) as Record<string, unknown>);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface SkillBody {
  name: string;
  body: string;
  sections: string[];
}

// A-07: the catalogue is body-free on purpose; Edit/View load the real body
// through this operator-authorized route so saving cannot destroy it.
export async function fetchSkillBody(
  name: string,
): Promise<{ ok: true; body: SkillBody } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/skills/${encodeURIComponent(name)}`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return { ok: false, error: `skill body refused (${res.status})` };
    const data = contract('skills.body', (await res.json()) as Record<string, unknown>) as unknown as SkillBody;
    return { ok: true, body: data };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchSkills(): Promise<SkillsCatalog | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/skills`, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) return null;
    const catalog = contract('skills', (await res.json()) as Record<string, unknown>) as unknown as SkillsCatalog;
    // Fail closed on a drifted catalogue: the settings panel renders arrays and
    // numeric limits, so a malformed payload must reach its "unavailable" state
    // instead of throwing into the surface error boundary.
    if (
      !catalog ||
      !Array.isArray(catalog.skills) ||
      !Array.isArray(catalog.faults) ||
      !catalog.limits ||
      typeof catalog.limits.max_skills !== 'number' ||
      typeof catalog.limits.max_skill_bytes !== 'number' ||
      typeof catalog.limits.max_description !== 'number'
    ) {
      console.warn('[skills] catalogue drifted; treating as unavailable');
      return null;
    }
    return catalog;
  } catch (err) {
    console.error('Failed to fetch skills:', err);
    return null;
  }
}

export interface LLMEvalStatus {
  role: string;
  provider: string;
  model: string;
  status: 'evaluated' | 'unevaluated' | 'stale';
  evaluated: number;
  total: number;
  unscored: number;
  evaluated_at: string | null;
  fixtures_sha256: string;
  brier: number | null;
  ece: number | null;
  labels: string[];
}

export async function fetchLLMEvalStatus(
  role: string,
  provider: string,
  model: string,
): Promise<LLMEvalStatus | null> {
  try {
    const qs = new URLSearchParams({ role, provider, model });
    const res = await apiFetch(`${API_BASE}/api/evals/llm?${qs.toString()}`, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) return null;
    return contract('llm.eval.status', (await res.json()) as Record<string, unknown>) as unknown as LLMEvalStatus;
  } catch (err) {
    console.error('Failed to fetch eval status:', err);
    return null;
  }
}

export interface LLMEvalBootstrapInput {
  role?: string;
  provider: string;
  model: string;
  max_tokens?: number;
  timeout_s?: number;
  budget_usd?: number;
  reasoning_effort?: string;
  structured_output?: boolean;
  confirm: true;
  restart?: boolean;
}

export interface LLMEvalBootstrapReport {
  role: string;
  provider: string;
  model: string;
  fixtures_sha256: string;
  evaluated_at: string;
  total: number;
  unscored: number;
  brier: number;
  ece: number;
  labels: string[];
}

export interface LLMEvalBootstrapRun {
  run_id: string;
  role: string;
  provider: string;
  model: string;
  status: 'running' | 'completed' | 'failed' | 'cancelled' | 'cancelling' | string;
  total: number;
  completed: number;
  completed_fixtures: string[];
  current_fixture: string;
  calls: number;
  spent_usd: number;
  max_tokens: number;
  timeout_s: number;
  budget_usd: number;
  reasoning_effort?: string;
  structured_output?: boolean;
  started_at: string;
  finished_at: string;
  error: string;
  resumable: boolean;
  report?: LLMEvalBootstrapReport;
}

export interface LLMEvalBootstrapResponse {
  ok: boolean;
  active?: boolean;
  run: LLMEvalBootstrapRun | null;
}

export async function startLLMEvalBootstrap(
  input: LLMEvalBootstrapInput,
): Promise<{ ok: true; data: LLMEvalBootstrapResponse } | { ok: false; error: string; status: number }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/evals/llm/bootstrap`, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(input),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`), status: res.status };
    return { ok: true, data: contract('llm.eval.bootstrap', payload) as unknown as LLMEvalBootstrapResponse };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err), status: 0 };
  }
}

export async function fetchLLMEvalBootstrap(
  runId?: string,
): Promise<{ ok: true; data: LLMEvalBootstrapResponse } | { ok: false; error: string; status: number }> {
  try {
    const qs = runId ? `?run_id=${encodeURIComponent(runId)}` : '';
    const res = await apiFetch(`${API_BASE}/api/evals/llm/bootstrap${qs}`, { cache: 'no-store', headers: authHeaders() });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`), status: res.status };
    return { ok: true, data: contract('llm.eval.bootstrap', payload) as unknown as LLMEvalBootstrapResponse };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err), status: 0 };
  }
}

export async function cancelLLMEvalBootstrap(
  runId?: string,
): Promise<{ ok: true; data: LLMEvalBootstrapResponse } | { ok: false; error: string; status: number }> {
  try {
    const qs = runId ? `?run_id=${encodeURIComponent(runId)}` : '';
    const res = await apiFetch(`${API_BASE}/api/evals/llm/bootstrap${qs}`, { method: 'DELETE', cache: 'no-store', headers: authHeaders() });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`), status: res.status };
    return { ok: true, data: contract('llm.eval.bootstrap', payload) as unknown as LLMEvalBootstrapResponse };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err), status: 0 };
  }
}

export async function fetchFidelity(device: string, depth: number, twoQubitGates: number): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchFidelity', {
      query: { device, depth, two_qubit_gates: twoQubitGates },
    })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch fidelity:', err);
    return null;
  }
}

export async function fetchEpistemics(sessionId?: string | null): Promise<Record<string, unknown>> {
  try {
    return (await requestOperation('fetchEpistemics', {
      query: { session_id: sessionId || undefined },
    })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch epistemics:', err);
    return {};
  }
}

import type {
  CodesignBudgetEntry,
  CodesignBudgetResult,
  CodesignBudgetRow,
  CodesignFrontierEntry,
  CodesignFrontierResult,
  CodesignTQResult,
  CodesignVerifiedComponent,
  CodesignVerifiedResult,
  CodesignFamilyOffer,
  CodesignFamiliesResult,
  CodesignPack,
  CodesignPacksResult,
  CodesignRerunResult,
  CostSummary,
} from '@/types';

export type {
  CodesignBudgetEntry,
  CodesignBudgetResult,
  CodesignBudgetRow,
  CodesignFrontierEntry,
  CodesignFrontierResult,
  CodesignTQResult,
  CodesignVerifiedComponent,
  CodesignVerifiedResult,
  CodesignFamilyOffer,
  CodesignFamiliesResult,
  CodesignPack,
  CodesignPacksResult,
  CodesignRerunResult,
  CostSummary,
};


// Server-sealed Table-S4 union bound (replaces the cockpit's local estimate;
// single math source stays Python-owned behind the Go rail).
export async function scoreCodesignBudget(
  entries: CodesignBudgetEntry[]
): Promise<{ ok: true; result: CodesignBudgetResult } | { ok: false; error: string }> {
  try {
    const data = await requestOperation('scoreCodesignBudget', { body: { entries } });
    return { ok: true, result: data as unknown as CodesignBudgetResult };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// Versioned verified-results document (G4): numbers served, never verdicts.
// Shapes live in @/types (single source); this module only fetches.
export async function fetchCodesignVerified(): Promise<
  | { ok: true; result: CodesignVerifiedResult }
  | { ok: false; error: string }
> {
  try {
    return { ok: true, result: (await requestOperation('fetchCodesignVerified')) as unknown as CodesignVerifiedResult };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function evaluateCodesignArtifact(
  body: Record<string, unknown>
): Promise<{ ok: true; spec_kind: string; result: Record<string, unknown>; run_id?: string; session_id?: string } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('evaluateCodesignArtifact', { body })) as {
      ok?: boolean;
      spec_kind?: unknown;
      result?: unknown;
      run_id?: unknown;
      session_id?: unknown;
    };
    if (data.ok !== true) return { ok: false, error: 'codesign evaluator refused without a reason' };
    return {
      ok: true,
      spec_kind: String(data.spec_kind ?? ''),
      result: (data.result ?? {}) as Record<string, unknown>,
      ...(typeof data.run_id === 'string' && data.run_id ? { run_id: data.run_id } : {}),
      ...(typeof data.session_id === 'string' && data.session_id ? { session_id: data.session_id } : {}),
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchCodesignRuns(
  sessionId: string
): Promise<{ ok: true; runs: Array<Record<string, unknown>> } | { ok: false; error: string }> {
  const sid = sessionId.trim();
  if (!sid) return { ok: true, runs: [] };
  try {
    const res = await apiFetch(`${API_BASE}/api/codesign/runs?session_id=${encodeURIComponent(sid)}`, {
      headers: authHeaders(),
    });
    if (!res.ok) return { ok: false, error: `HTTP ${res.status}` };
    const data = contract('codesign.runs', (await res.json()) as Record<string, unknown>) as {
      runs?: unknown;
    };
    return { ok: true, runs: Array.isArray(data.runs) ? (data.runs as Array<Record<string, unknown>>) : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// Read-only LLM spend summary (G10): server-sealed aggregates, heuristic.
// Pack registry (ux-plan slice 4): served live, never hand-typed.
// Promotion stays a privileged op; this rail is read-only.
export async function evaluateCodesignBatch(
  body: Record<string, unknown>
): Promise<{ ok: true; spec_kind: string; frontier: Record<string, unknown>; details: Array<Record<string, unknown>> } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('evaluateCodesignBatch', { body })) as {
      ok?: boolean;
      spec_kind?: unknown;
      frontier?: unknown;
      details?: unknown;
    };
    if (data.ok !== true) return { ok: false, error: 'codesign batch refused without a reason' };
    return {
      ok: true,
      spec_kind: String(data.spec_kind ?? ''),
      frontier: (data.frontier ?? {}) as Record<string, unknown>,
      details: Array.isArray(data.details) ? (data.details as Array<Record<string, unknown>>) : [],
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchCodesignPacks(): Promise<
  { ok: true; result: CodesignPacksResult } | { ok: false; error: string }
> {
  try {
    return { ok: true, result: (await requestOperation('fetchCodesignPacks')) as unknown as CodesignPacksResult };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// Evaluated family search (ux-plan slice 3): tracks mature separately,
// elites cross-pollinate, widen-nudge names the most stagnant track.
export async function runFamilySearch(
  body: Record<string, unknown>
): Promise<{ ok: true; result: CodesignFamiliesResult } | { ok: false; error: string }> {
  try {
    const data = (await requestOperation('runFamilySearch', { body })) as CodesignFamiliesResult & { ok?: boolean };
    if (data.ok !== true) return { ok: false, error: 'family search refused without a reason' };
    return { ok: true, result: data };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// C5b governed rerun: the Go rail owns the loop, BYOK estimate, and
// sealed receipt. `request_id` is required; reuse it to replay the same
// receipt after a transient failure (never mint a new id to "retry").
export async function rerunCodesignProposal(
  body: Record<string, unknown>
): Promise<{ ok: true; result: CodesignRerunResult } | { ok: false; error: string; unknown?: boolean }> {
  try {
    const data = (await requestOperation('rerunCodesignProposal', { body })) as CodesignRerunResult & { ok?: boolean };
    if (data.ok !== true) return { ok: false, error: 'codesign rerun refused without a reason' };
    return { ok: true, result: data };
  } catch (err) {
    const message = String(err instanceof Error ? err.message : err).slice(0, 280);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: err instanceof OperationError && err.status === 401 ? `login required — ${message}` : message,
    };
  }
}

export async function fetchCostSummary(): Promise<
  { ok: true; result: CostSummary } | { ok: false; error: string; failure: ApiFailure }
> {
  try {
    return { ok: true, result: (await requestOperation('fetchCostSummary')) as CostSummary };
  } catch (err) {
    return failedResult(err, '/api/cost/summary');
  }
}

export async function fetchLLMSettings(): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchLLMSettings')) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch LLM settings:', err);
    return null;
  }
}

// Quantum provider selection (human surface). Secrets are never accepted
// here — credentials live in the daemon environment (KUBONA_* / Bao) and
// surface only as credential_state. The backend validates provider IDs
// and refuses unknown ones; the UI mirrors the refusal verbatim.
export interface QuantumBackendInfo {
  provider: string;
  display_name: string;
  modality: string;
  device: string;
  credential_env: string;
  credential_state: 'ready' | 'credentialless' | 'unavailable' | string;
  telemetry: 'measured' | 'declared' | string;
  executable_now: boolean;
  dispatch_ready?: boolean;
  admission_ready?: boolean;
  calibration_fresh?: boolean | null;
  live_verified?: boolean;
  integration_status?: 'live_wired' | 'local_only' | 'catalog_not_wired' | string;
  input_format?: 'qasm' | 'qubo' | string;
}

export async function fetchQuantumBackends(): Promise<QuantumBackendInfo[]> {
  try {
    const data = await requestOperation('fetchQuantumBackends');
    return (Array.isArray(data.backends) ? data.backends : []) as unknown as QuantumBackendInfo[];
  } catch (err) {
    console.error('Failed to fetch quantum backends:', err);
    return [];
  }
}

export async function fetchQuantumSettings(): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchQuantumSettings')) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch quantum settings:', err);
    return null;
  }
}

export interface QuantumCanaryResult {
  ok: boolean;
  results?: Record<string, unknown>;
  cached?: boolean;
  error?: string;
}

export async function runQuantumCanary(
  providers?: string[],
  maxSeconds?: number,
  allowHardware = false,
): Promise<QuantumCanaryResult> {
  try {
    if (allowHardware) {
      const params = new URLSearchParams();
      if (providers && providers.length > 0) params.set('providers', providers.join(','));
      if (maxSeconds) params.set('max_seconds', String(maxSeconds));
      params.set('allow_hardware', 'true');
      const res = await apiFetch(`${API_BASE}/api/quantum/canary?${params.toString()}`, {
        cache: 'no-store',
        headers: authHeaders(),
      });
      const data = (await res.json().catch(() => ({}))) as { results?: Record<string, unknown>; cached?: boolean; message?: string; error?: string };
      if (!res.ok) {
        return { ok: false, error: data.message || data.error || `HTTP ${res.status}` };
      }
      return { ok: true, results: (data.results ?? {}) as Record<string, unknown>, cached: data.cached };
    }
    const data = await requestOperation('runQuantumCanary', {
      query: {
        providers: providers && providers.length > 0 ? providers.join(',') : undefined,
        max_seconds: maxSeconds || undefined,
      },
    });
    return { ok: true, results: (data.results ?? {}) as Record<string, unknown>, cached: data.cached };
  } catch (err) {
    console.error('Failed to run quantum canary:', err);
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}
export async function saveQuantumSettings(
  settings: Record<string, unknown>
): Promise<{ ok: boolean; error?: string; unknown?: boolean }> {
  try {
    await requestOperation('saveQuantumSettings', { body: settings });
    return { ok: true };
  } catch (err) {
    console.error('Failed to save quantum settings:', err);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err),
    };
  }
}
export interface QuantumJobSubmit {
  session_id?: string;
  qasm: string;
  provider: string;
  shots?: number;
  idempotency_key: string;
  dry_run?: boolean;
  mandate_ref?: string;
  caller_jurisdictions?: string[];
  caller_export_class?: string;
  require_review?: boolean;
  mitigation?: string;
  enforce_power_gate?: boolean;
}

export async function submitQuantumJob(
  job: QuantumJobSubmit
): Promise<{ ok: boolean; admitted?: boolean; reason?: string; job_id?: string; queued?: boolean; dry_run?: boolean; estimate?: Record<string, unknown>; fidelity?: Record<string, unknown>; session_id?: string; unknown?: boolean; error?: string }> {
  try {
    return (await requestOperation('submitQuantumJob', { body: job })) as {
      ok: boolean;
      admitted?: boolean;
      reason?: string;
      job_id?: string;
      queued?: boolean;
      dry_run?: boolean;
      estimate?: Record<string, unknown>;
      fidelity?: Record<string, unknown>;
      session_id?: string;
    };
  } catch (err) {
    console.error('Failed to submit quantum job:', err);
    return { ok: false, unknown: !(err instanceof OperationError) || err.status === null, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface JobAnnotationRecord {
  annotation_id: string;
  session_id: string;
  job_id: string;
  author: string;
  body: string;
  status: string;
  created_at: string;
  updated_at?: string;
}

export async function fetchJobAnnotations(sessionId: string, jobId: string): Promise<JobAnnotationRecord[]> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/jobs/${encodeURIComponent(jobId)}/annotations`,
      { cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return [];
    const data = contract('jobs.annotations.list', await res.json()) as { annotations?: JobAnnotationRecord[] };
    return Array.isArray(data.annotations) ? data.annotations : [];
  } catch {
    return [];
  }
}

export async function createJobAnnotation(
  sessionId: string,
  jobId: string,
  body: string,
  author = 'researcher',
): Promise<{ ok: true; annotation: JobAnnotationRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/jobs/${encodeURIComponent(jobId)}/annotations`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ body, author, status: 'open' }),
      },
    );
    const data = (await res.json().catch(() => ({}))) as { annotation?: JobAnnotationRecord; message?: string; error?: string };
    if (!res.ok || !data.annotation) {
      return { ok: false, error: String(data.message ?? data.error ?? `HTTP ${res.status}`) };
    }
    const checked = contract('jobs.annotations.create', data) as { annotation: JobAnnotationRecord };
    return { ok: true, annotation: checked.annotation };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchQuantumJob(jobId: string): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('fetchQuantumJob', { params: { id: jobId } })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch quantum job:', err);
    return null;
  }
}

export async function cancelQuantumJob(jobId: string, reason?: string): Promise<{ ok: boolean; error?: string; unknown?: boolean; provider_recall_attempted?: boolean; provider_recall_status?: string }> {
  try {
    const data = await requestOperation('cancelQuantumJob', { params: { id: jobId }, body: { reason: reason ?? '' } });
    return { ok: data.ok === true, provider_recall_attempted: data.provider_recall_attempted, provider_recall_status: data.provider_recall_status };
  } catch (err) {
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function saveLLMSettings(
  settings: Record<string, unknown>
): Promise<{ ok: boolean; error?: string; unknown?: boolean; conflict?: boolean; evalGate?: boolean }> {
  const body: Record<string, unknown> = { ...settings };
  // The revision on a GET snapshot is the precondition. A 409 is a refusal:
  // callers reload and re-apply; they do not resend the stale document.
  if (body.expected_revision === undefined && typeof body.revision === 'number') {
    body.expected_revision = body.revision;
  }
  try {
    await requestOperation('saveLLMSettings', { body });
    return { ok: true };
  } catch (err) {
    console.error('Failed to save LLM settings:', err);
    const message = String(err instanceof Error ? err.message : err);
    const status = err instanceof OperationError ? err.status : null;
    const evalGate = status === 409 && /unevaluated/i.test(message);
    return {
      ok: false,
      evalGate,
      conflict: status === 409 && !evalGate,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: message,
    };
  }
}

// setLLMAirGap writes only the air-gap flag. It does not send the rest of
// the settings document, so it cannot clobber a provider, role, or model
// that changed after the switch was drawn.
export async function setLLMAirGap(
  airGapped: boolean,
): Promise<{ ok: boolean; error?: string; unknown?: boolean; changed?: boolean; settings?: Record<string, unknown> }> {
  try {
    const data = await requestOperation('setLLMAirGap', { body: { air_gapped: airGapped } });
    const settings = data.settings && typeof data.settings === 'object' ? (data.settings as Record<string, unknown>) : undefined;
    return { ok: true, changed: data.changed === true, settings };
  } catch (err) {
    console.error('Failed to set air-gap:', err);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err),
    };
  }
}
export async function fetchLLMModels(provider: string = 'omlx'): Promise<Record<string, unknown>> {
  try {
    return (await requestOperation('fetchLLMModels', { query: { provider } })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to fetch LLM models:', err);
    return { models: [], error: err instanceof Error ? err.message : String(err) };
  }
}

export interface DiscoveredLocalServer {
  provider: string;
  name: string;
  wire: string;
  base_url: string;
  port: number;
  models: string[];
  context_window?: number;
  context_warning?: string;
  source: string;
}

export interface DiscoveredLocalProbe {
  host: string;
  port: number;
  source: string;
  reachable: boolean;
  http_status?: number;
  reason?: string;
}

export interface VerifyProviderResult {
  ok: boolean;
  provider: string;
  wire: string;
  key_status: string;
  fault?: string;
  error?: string;
  latency_ms: number;
  models: Array<Record<string, unknown>>;
  check_generation: number;
}

export async function verifyLLMProvider(
  provider: string,
  opts?: { api_key?: string; base_url?: string; wire?: string; check_generation?: number },
): Promise<{
  ok: boolean;
  verification?: VerifyProviderResult;
  settings?: Record<string, unknown>;
  error?: string;
}> {
  try {
    const res = await apiFetch(`${API_BASE}/api/llm/providers/${encodeURIComponent(provider)}/verify`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(opts ?? {}),
      cache: 'no-store',
    });
    const text = await res.text();
    let parsed: Record<string, unknown> | null = null;
    try {
      parsed = text ? (JSON.parse(text) as Record<string, unknown>) : null;
    } catch {
      /* ignore non-JSON body */
    }
    if (!res.ok) {
      return {
        ok: false,
        error:
          (parsed?.message as string | undefined) ||
          (parsed?.error as string | undefined) ||
          text ||
          `HTTP ${res.status}`,
      };
    }
    if (!parsed) {
      return { ok: false, error: 'empty verify response' };
    }
    const checked = contract('llm.verify', parsed) as {
      verification?: VerifyProviderResult;
      settings?: Record<string, unknown>;
    };
    return {
      ok: Boolean(checked.verification?.ok),
      verification: checked.verification,
      settings: checked.settings,
      error: checked.verification?.error,
    };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function discoverLocalLLMProviders(): Promise<{
  servers: DiscoveredLocalServer[];
  ports_scanned: number[];
  probes: DiscoveredLocalProbe[];
  checked_at: string;
  error?: string;
}> {
  try {
    const res = await apiFetch(`${API_BASE}/api/llm/discover`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) {
      const text = await res.text().catch(() => '');
      return { servers: [], ports_scanned: [], probes: [], checked_at: '', error: text || `HTTP ${res.status}` };
    }
    const data = contract('llm.discover', (await res.json()) as Record<string, unknown>) as {
      servers?: DiscoveredLocalServer[];
      ports_scanned?: number[];
      probes?: DiscoveredLocalProbe[];
      checked_at?: string;
    };
    return {
      servers: Array.isArray(data.servers) ? data.servers : [],
      ports_scanned: Array.isArray(data.ports_scanned) ? data.ports_scanned : [],
      probes: Array.isArray(data.probes) ? data.probes : [],
      checked_at: typeof data.checked_at === 'string' ? data.checked_at : '',
    };
  } catch (err) {
    return {
      servers: [],
      ports_scanned: [],
      probes: [],
      checked_at: '',
      error: err instanceof Error ? err.message : String(err),
    };
  }
}

export async function clearLLMProviderKey(
  provider: string,
): Promise<{ ok: boolean; settings?: Record<string, unknown>; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/llm/providers/${encodeURIComponent(provider)}/key`, {
      method: 'DELETE',
      headers: authHeaders(),
      cache: 'no-store',
    });
    const text = await res.text();
    let parsed: { message?: string; error?: string; settings?: Record<string, unknown> } | null = null;
    try {
      parsed = text ? (JSON.parse(text) as { message?: string; error?: string; settings?: Record<string, unknown> }) : null;
    } catch {
      /* ignore non-JSON body */
    }
    if (!res.ok) {
      return {
        ok: false,
        error: parsed?.message || parsed?.error || text || `HTTP ${res.status}`,
      };
    }
    const checked = parsed ? (contract('llm.key.delete', parsed) as { settings?: Record<string, unknown> }) : null;
    return { ok: true, settings: checked?.settings };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function testLLM(
  prompt: string,
  role: string = 'copilot',
  opts?: { provider?: string; model?: string },
): Promise<Record<string, unknown> | null> {
  try {
    return (await requestOperation('testLLM', {
      body: {
        role,
        prompt,
        ...(opts?.provider ? { provider: opts.provider } : {}),
        ...(opts?.model ? { model: opts.model } : {}),
      },
    })) as Record<string, unknown>;
  } catch (err) {
    console.error('Failed to test LLM:', err);
    return {
      success: false,
      error: err instanceof Error ? err.message : String(err),
    };
  }
}

// -----------------------------------------------------------------------------
// Hugging Face Hub & In-Platform Downloader API
// -----------------------------------------------------------------------------

export async function searchHFModels(
  query: string = '',
  library: string = 'gguf',
  limit: number = 15
): Promise<import('@/types').HFModelSummary[]> {
  try {
    const data = (await requestOperation('searchHFModels', {
      query: { q: query, library, limit },
    })) as { models?: import('@/types').HFModelSummary[] };
    return data.models || [];
  } catch (err) {
    if (err instanceof OperationError && err.status !== null) {
      throw new Error(`hub refused search (HTTP ${err.status}): no operator token or hub unreachable`);
    }
    console.error('Failed to search Hugging Face models:', err);
    return [];
  }
}

export async function getHFModelDetails(
  repoId: string
): Promise<import('@/types').HFModelSummary | null> {
  try {
    const data = (await requestOperation('getHFModelDetails', { params: { id: repoId } })) as {
      model?: import('@/types').HFModelSummary | null;
    };
    return data.model || null;
  } catch (err) {
    console.error('Failed to fetch HF model details:', err);
    return null;
  }
}

export async function startHFDownload(
  repoId: string,
  filename: string,
  sizeBytes?: number,
  confirmed?: boolean
): Promise<import('@/types').HFDownloadTask | null> {
  try {
    const data = (await requestOperation('startHFDownload', {
      body: {
        repo_id: repoId,
        filename,
        ...(typeof sizeBytes === 'number' && Number.isFinite(sizeBytes) ? { size_bytes: sizeBytes } : {}),
        ...(confirmed ? { confirmed: true } : {}),
      },
    })) as { task?: import('@/types').HFDownloadTask | null };
    return data.task || null;
  } catch (err) {
    console.error('Failed to start HF download:', err);
    return null;
  }
}

export async function listHFDownloads(): Promise<import('@/types').HFDownloadTask[]> {
  try {
    const data = (await requestOperation('listHFDownloads')) as {
      downloads?: import('@/types').HFDownloadTask[];
    };
    return data.downloads || [];
  } catch (err) {
    if (err instanceof OperationError && err.status !== null) {
      throw new Error(`hub refused download list (HTTP ${err.status}): no operator token or hub unreachable`);
    }
    console.error('Failed to list HF downloads:', err);
    return [];
  }
}

export async function cancelHFDownload(taskId: string): Promise<boolean> {
  try {
    const data = await requestOperation('cancelHFDownload', { params: { id: taskId } });
    return data.ok === true;
  } catch (err) {
    console.error('Failed to cancel HF download:', err);
    return false;
  }
}

export async function activateHFDownload(taskId: string): Promise<{ ok: true; runtime: string } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/hf/downloads/${encodeURIComponent(taskId)}/activate`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('hf.downloads.activate', payload) as Record<string, unknown>;
    return { ok: true, runtime: String(checked.runtime ?? 'local runtime') };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function deleteHFDownload(taskId: string): Promise<{ ok: boolean; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/hf/downloads/${encodeURIComponent(taskId)}/delete`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const data = (await res.json().catch(() => ({}))) as { ok?: boolean; error?: string; message?: string };
    if (!res.ok || data.ok === false) {
      return { ok: false, error: data.error || data.message || `HTTP ${res.status}` };
    }
    contract('hf.delete', data);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}
export interface SystemAgentRole {
  role: string;
  description: string;
  requires_human_ap2?: boolean;
}

export async function fetchSystemAgents(): Promise<SystemAgentRole[]> {
  try {
    const data = await requestOperation('fetchSystemAgents');
    return (Array.isArray(data.roles) ? data.roles : []) as unknown as SystemAgentRole[];
  } catch (err) {
    console.error('Failed to fetch system agents:', err);
    return [];
  }
}

export async function fetchCustomAgents(): Promise<import('@/types').CustomAgentManifest[]> {
  try {
    const data = await requestOperation('fetchCustomAgents');
    return (data.agents || []) as unknown as import('@/types').CustomAgentManifest[];
  } catch (err) {
    console.error('Failed to fetch custom agents:', err);
    return [];
  }
}

export async function createCustomAgent(
  manifest: import('@/types').CustomAgentManifest
): Promise<import('@/types').CustomAgentManifest> {
  try {
    const data = (await requestOperation('createCustomAgent', { body: manifest })) as {
      agent?: import('@/types').CustomAgentManifest;
    };
    if (!data.agent) throw new Error('agent registration returned no agent: nothing registered');
    return data.agent;
  } catch (err) {
    if (err instanceof OperationError) {
      throw new Error(`agent registration refused (HTTP ${err.status ?? 'transport'}): ${err.message.slice(0, 160)}`);
    }
    throw err;
  }
}

export async function deleteCustomAgent(agentId: string): Promise<{ ok: true } | { ok: false; error: string; unknown: boolean }> {
  try {
    const data = await requestOperation('deleteCustomAgent', { params: { id: agentId } });
    if (data.ok !== true) return { ok: false, unknown: false, error: 'delete refused without confirmation' };
    return { ok: true };
  } catch (err) {
    console.error('Failed to delete custom agent:', err);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function routeMultimodalPayload(
  payload: import('@/types').MultimodalPayload
): Promise<import('@/types').RoutingDecision | null> {
  try {
    const data = (await requestOperation('routeMultimodalPayload', { body: payload })) as {
      decision?: import('@/types').RoutingDecision;
    };
    return data.decision || null;
  } catch (err) {
    console.error('Failed to route multimodal payload:', err);
    return null;
  }
}

export async function planWorkflow(payload: {
  session_id?: string;
  workflow: import('@/types').WorkflowDefinition;
  inputs?: Record<string, unknown>;
}): Promise<import('@/types').WorkflowPlanResponse> {
  try {
    return (await requestOperation('planWorkflow', { body: payload })) as unknown as import('@/types').WorkflowPlanResponse;
  } catch (err) {
    const status = err instanceof OperationError ? err.status : null;
    throw new Error(`workflow plan refused${status ? ` (HTTP ${status})` : ''}: ${String(err instanceof Error ? err.message : err).slice(0, 160)}`);
  }
}

export async function runWorkflow(payload: {
  session_id: string;
  workflow: import('@/types').WorkflowDefinition;
  inputs?: Record<string, unknown>;
  force?: boolean;
  approval_token?: string;
}): Promise<import('@/types').WorkflowRunResponse> {
  try {
    return (await requestOperation('runWorkflow', { body: payload })) as unknown as import('@/types').WorkflowRunResponse;
  } catch (err) {
    const status = err instanceof OperationError ? err.status : null;
    throw new Error(`workflow run refused${status ? ` (HTTP ${status})` : ''}: ${String(err instanceof Error ? err.message : err).slice(0, 160)}`);
  }
}


export async function approveWorkflow(payload: {
  session_id: string;
  workflow: import('@/types').WorkflowDefinition;
  ttl_seconds?: number;
}): Promise<{ ok: boolean; approval_token: string; workflow_sha256: string; expires_at: string }> {
  return (await requestOperation('approveWorkflow', { body: payload })) as unknown as {
    ok: boolean; approval_token: string; workflow_sha256: string; expires_at: string;
  };
}

// ==========================================
// AP2 SPEND MANDATE CLIENT METHODS
// ==========================================

export interface SpendMandateSignRequest {
  tenant_id: string;
  job_hash: string;
  max_budget_usd: number;
  ttl_seconds?: number;
}

export interface SpendMandateSignResponse {
  mandate: import('./mandates').SpendMandate;
  public_key: string;
  verified: boolean;
}

export interface SpendMandateVerifyResponse {
  valid: boolean;
  mandate?: import('./mandates').SpendMandate;
  receipt?: string;
  error?: string;
  verified_at?: string;
}

export async function requestServerSignedMandate(
  req: SpendMandateSignRequest
): Promise<SpendMandateSignResponse | null> {
  try {
    return (await requestOperation('requestServerSignedMandate', { body: req })) as unknown as SpendMandateSignResponse;
  } catch (err) {
    console.error('Failed to request server signed mandate:', err);
    return null;
  }
}

export async function verifySpendMandate(
  mandate: import('./mandates').SpendMandate
): Promise<SpendMandateVerifyResponse> {
  try {
    return (await requestOperation('verifySpendMandate', { body: mandate })) as unknown as SpendMandateVerifyResponse;
  } catch (err) {
    console.error('Failed to verify spend mandate:', err);
    return { valid: false, error: String(err instanceof Error ? err.message : err) };
  }
}






export async function fetchLabs(): Promise<Lab[]> {
  try {
    const data = await dedupedGet<{ tenants?: Lab[] }>(`${API_BASE}/api/tenants`, { headers: authHeaders() });
    contract('labs.list', data);
    return data.tenants || [];
  } catch (err) {
    console.error('Failed to fetch labs:', err);
    return [];
  }
}

export type LabMemberRole = 'owner' | 'admin' | 'reviewer' | 'researcher' | 'viewer';

export interface LabMember {
  member_id: string;
  tenant_id: string;
  pubkey_hex: string;
  role: LabMemberRole;
  status: 'active' | 'revoked';
  invited_by?: string;
  created_at: string;
  revoked_at?: string;
}

export async function fetchLabMembers(tenantId: string): Promise<{ ok: boolean; members: LabMember[]; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab-members?tenant_id=${encodeURIComponent(tenantId)}`, {
      cache: 'no-store', headers: authHeaders(),
    });
    const data = (await res.json().catch(() => ({}))) as { members?: LabMember[]; message?: string };
    if (!res.ok) return { ok: false, members: [], error: data.message || `HTTP ${res.status}` };
    const checked = contract('lab_members.list', data) as { members?: LabMember[] };
    return { ok: true, members: checked.members || [] };
  } catch (err) {
    return { ok: false, members: [], error: err instanceof Error ? err.message : String(err) };
  }
}

export async function addLabMember(tenantId: string, pubkeyHex: string, role: LabMemberRole): Promise<{ ok: boolean; member?: LabMember; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab-members`, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ tenant_id: tenantId, pubkey_hex: pubkeyHex, role }),
    });
    const data = (await res.json().catch(() => ({}))) as { member?: LabMember; message?: string };
    if (!res.ok) return { ok: false, error: data.message || `HTTP ${res.status}` };
    const checked = contract('lab_members.add', data) as { member?: LabMember };
    return { ok: true, member: checked.member };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function revokeLabMember(tenantId: string, memberId: string): Promise<{ ok: boolean; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab-members`, {
      method: 'DELETE', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ tenant_id: tenantId, member_id: memberId }),
    });
    const data = (await res.json().catch(() => ({}))) as { message?: string };
    if (!res.ok) return { ok: false, error: data.message || `HTTP ${res.status}` };
    contract('lab_members.revoke', data);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

// Ring-0 reflex intercept: settles every unsettled job in the session as
// failed and seals the abort in the ledger. Returns count + receipt.
export async function emergencyAbort(
  sessionId: string,
  reason = 'emergency abort from console'
): Promise<{ ok: true; aborted_count: number; abort_receipt: string } | { ok: false; error: string; unknown: boolean }> {
  try {
    const data = (await requestOperation('emergencyAbort', {
      body: { session_id: sessionId, reason },
    })) as { aborted_count: number; abort_receipt: string };
    return { ok: true, ...data };
  } catch (err) {
    console.error('Abort failed and nothing was settled:', err);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}

export async function searchLiterature(query: string, limit = 5): Promise<{ records: import('@/types').LiteratureRecord[]; cached: boolean }> {
  try {
    const data = (await requestOperation('searchLiterature', {
      query: { query, limit },
    })) as { records?: import('@/types').LiteratureRecord[]; cached?: boolean };
    return { records: data.records || [], cached: Boolean(data.cached) };
  } catch (err) {
    console.error('Failed to search literature:', err);
    return { records: [], cached: false };
  }
}

// Clear-history: deletes every chat message in the session. Session +
// campaign + ledger history survive; the erasure is sealed server-side.
export async function clearMessages(sessionId: string): Promise<number | null> {
  try {
    const data = await requestOperation('clearMessages', { params: { id: sessionId } });
    return typeof data.deleted === 'number' ? data.deleted : 0;
  } catch (err) {
    console.error('Failed to clear messages:', err);
    return null;
  }
}

// Regenerate: drops trailing assistant messages and re-answers the last
// user prompt (no duplicated user turn). Same envelope as chat POST.
export async function regenerateChat(
  sessionId: string
): Promise<{ assistant: ChatMessage; model?: string; duration_ms?: number } | null> {
  try {
    const data = (await requestOperation('regenerateChat', {
      body: { session_id: sessionId },
    })) as unknown as { assistant?: ChatMessage; assistant_message?: ChatMessage; model?: string; duration_ms?: number };
    const assistant = data.assistant || data.assistant_message;
    if (assistant && data.model && !assistant.model) assistant.model = data.model;
    if (assistant && data.duration_ms != null && assistant.duration_ms == null) {
      assistant.duration_ms = data.duration_ms;
    }
    return assistant ? { assistant, model: data.model, duration_ms: data.duration_ms } : null;
  } catch (err) {
    console.error('Failed to regenerate:', err);
    return null;
  }
}

export interface NotificationRow {
  key: string;
  kind: string;
  severity: 'info' | 'warning' | 'danger' | string;
  source: string;
  message: string;
  action: string;
  created_at: string;
  read_at: string;
  resolved_at: string;
}

export interface NotificationPreferences {
  quiet: boolean;
  muted_kinds: string[];
  updated_at?: string;
}

export interface NotificationsPayload {
  session_id: string;
  notifications: NotificationRow[];
  unread: number;
  preferences: NotificationPreferences;
  generated_at: string;
}

export async function fetchNotifications(sessionId: string): Promise<NotificationsPayload | null> {
  try {
    const raw = await dedupedGet<Record<string, unknown>>(
      `${API_BASE}/api/notifications?session_id=${encodeURIComponent(sessionId)}`,
      { headers: authHeaders() },
    );
    return contract('notifications.list', raw) as unknown as NotificationsPayload;
  } catch (err) {
    console.error('Failed to fetch notifications:', err);
    return null;
  }
}

export async function fetchNotificationPreferences(sessionId: string): Promise<NotificationPreferences> {
  const fallback: NotificationPreferences = { quiet: false, muted_kinds: [] };
  try {
    const res = await apiFetch(`${API_BASE}/api/notifications/preferences?session_id=${encodeURIComponent(sessionId)}`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return fallback;
    const data = contract('notifications.preferences', (await res.json()) as Record<string, unknown>) as unknown as {
      preferences?: NotificationPreferences;
    };
    return data.preferences ?? fallback;
  } catch (err) {
    console.error('Failed to fetch notification preferences:', err);
    return fallback;
  }
}

export async function saveNotificationPreferences(
  sessionId: string,
  quiet: boolean,
  mutedKinds: string[],
): Promise<NotificationPreferences | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/notifications/preferences`, {
      method: 'PUT',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId, quiet, muted_kinds: mutedKinds }),
    });
    if (!res.ok) return null;
    const data = contract('notifications.preferences', (await res.json()) as Record<string, unknown>) as unknown as {
      preferences?: NotificationPreferences;
    };
    return data.preferences ?? null;
  } catch (err) {
    console.error('Failed to save notification preferences:', err);
    return null;
  }
}

export async function markNotifications(
  sessionId: string,
  keys: string[],
  action: 'read' | 'resolve',
): Promise<boolean> {
  if (keys.length === 0) return true;
  try {
    const res = await apiFetch(`${API_BASE}/api/notifications`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId, keys, action }),
    });
    if (!res.ok) return false;
    const data = contract('notifications.state', (await res.json()) as Record<string, unknown>) as { ok?: boolean };
    return data.ok === true;
  } catch (err) {
    console.error('Failed to mark notifications:', err);
    return false;
  }
}

export interface ChatFeedbackRecord {
  message_id: string;
  session_id: string;
  vote: 'up' | 'down';
  reason: string;
  actor: string;
  created_at: string;
  updated_at: string;
}

/** Current votes for a session, so reloads do not forget them. */
export async function fetchChatFeedback(sessionId: string): Promise<ChatFeedbackRecord[]> {
  try {
    const res = await apiFetch(`${API_BASE}/api/chat/feedback?session_id=${encodeURIComponent(sessionId)}`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const data = contract('chat.feedback.list', (await res.json()) as Record<string, unknown>) as unknown as {
      feedback?: ChatFeedbackRecord[];
    };
    return data.feedback ?? [];
  } catch (err) {
    console.error('Failed to fetch feedback:', err);
    return [];
  }
}

// Feedback: records the current vote (or clears it with an empty vote) and
// returns the persisted state. The server owns actor and audit event.
export async function sendFeedback(
  sessionId: string,
  messageId: string,
  vote: 'up' | 'down' | '',
  reason = '',
): Promise<{ ok: true; vote: string; cleared: boolean } | { ok: false; error: string; unknown: boolean }> {
  try {
    const data = await requestOperation('sendFeedback', {
      body: { session_id: sessionId, message_id: messageId, vote, reason },
    });
    if (data.recorded !== true) return { ok: false, unknown: false, error: 'feedback not recorded' };
    return { ok: true, vote: data.vote, cleared: data.cleared === true };
  } catch (err) {
    console.error('Failed to send feedback:', err);
    return {
      ok: false,
      unknown: !(err instanceof OperationError) || err.status === null,
      error: String(err instanceof Error ? err.message : err).slice(0, 280),
    };
  }
}
export async function rewriteChat(
  sessionId: string,
  messageId: string,
  content: string
): Promise<ChatMessage | null> {
  try {
    const data = (await requestOperation('rewriteChat', {
      body: { session_id: sessionId, message_id: messageId, content },
    })) as { message?: ChatMessage | null };
    return data.message || null;
  } catch (err) {
    console.error('Failed to rewrite message:', err);
    return null;
  }
}

// Job status wire format (audit 2026-10-11): the backend marshals the
// proto int32 enum (1/2/3/4…), not names. Map both numeric wire values and
// DB/string forms (JOB_STATUS_COMPLETED) to canonical labels. Unknown
// values pass through verbatim — never invented.
export { isOutcomeUnknown, isTerminalJobStatus, jobStatusLabel } from './job-status';

// Jobs: session-scoped run list for inline launch tracking.
export interface JobsPage {
  jobs: Job[];
  /** Server-side total for the session; `jobs` is capped by the list route. */
  total: number;
}

export async function fetchJobsResult(sessionId: string): Promise<ApiResult<JobsPage>> {
  try {
    const data = await requestOperation('fetchJobsResult', { query: { session_id: sessionId } });
    const jobs = (data.jobs || []) as unknown as Job[];
    return {
      ok: true,
      data: { jobs, total: typeof data.total === 'number' ? data.total : jobs.length },
    };
  } catch (err) {
    console.error('Failed to fetch jobs:', err);
    return failedResult(err, '/api/jobs');
  }
}

export async function fetchJobs(sessionId: string): Promise<Job[]> {
  const result = await fetchJobsResult(sessionId);
  return result.ok ? result.data.jobs : [];
}

// Job detail: full params + result payloads for the click-through view.
// Unknown ids 404 → null (never an empty shell). sessionId is REQUIRED:
// the backend scopes jobs per tenant session and refuses unscopend reads
// (400) — the client never makes a call it knows will fail.
export interface ClaimRecord {
  id: string;
  session_id: string;
  turn_kind: string;
  statement: string;
  alpha: number;
  beta: number;
  gamma: number;
  verdict: string;
  evidence_json: string;
  created_at: string;
}

export interface ClaimReview {
  id: string;
  session_id: string;
  claim_id: string;
  decision: 'accepted' | 'contested' | 'reopened';
  reason: string;
  reviewer: string;
  evidence_json: string;
  created_at: string;
}

export async function fetchClaimProvenance(
  sessionId: string,
  claimId: string,
): Promise<import('@/types').ClaimProvenance | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/claims/${encodeURIComponent(claimId)}/provenance`,
      { cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const data = contract('claim.provenance', (await res.json()) as Record<string, unknown>) as unknown as import('@/types').ClaimProvenance;
    return data;
  } catch (err) {
    console.error('Failed to fetch claim provenance:', err);
    return null;
  }
}

export async function fetchClaimReviews(sessionId: string, claimId: string): Promise<ClaimReview[] | null> {
  if (!sessionId || !claimId) return null;
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/claims/${encodeURIComponent(claimId)}/reviews`,
      { cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const data = contract('claims.reviews', (await res.json()) as Record<string, unknown>) as { reviews?: ClaimReview[] };
    return Array.isArray(data.reviews) ? data.reviews : [];
  } catch (err) {
    console.error('Failed to fetch claim reviews:', err);
    return null;
  }
}

export async function reviewClaim(
  sessionId: string,
  claimId: string,
  decision: ClaimReview['decision'],
  reason: string,
): Promise<ClaimReview | null> {
  if (!sessionId || !claimId || !reason.trim()) return null;
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/claims/${encodeURIComponent(claimId)}/review`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ decision, reason: reason.trim() }),
      },
    );
    if (!res.ok) return null;
    const data = contract('claims.review', (await res.json()) as Record<string, unknown>) as { review?: ClaimReview };
    return data.review ?? null;
  } catch (err) {
    console.error('Failed to review claim:', err);
    return null;
  }
}

export interface ClaimPage {
  claims: ClaimRecord[];
  offset: number;
  limit: number;
  next_offset: number;
  has_more: boolean;
}

/** Read one newest-first page of immutable claim history for a session. */
export async function fetchClaimsPage(
  sessionId: string,
  limit = 50,
  offset = 0,
): Promise<ClaimPage | null> {
  if (!sessionId) return null;
  const boundedLimit = Math.min(Math.max(limit, 1), 200);
  const boundedOffset = Math.max(0, offset);
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/claims?limit=${boundedLimit}&offset=${boundedOffset}`,
      { cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const data = contract('claims.page', (await res.json()) as Record<string, unknown>) as {
      claims?: ClaimRecord[];
      offset?: number;
      limit?: number;
      next_offset?: number;
      has_more?: boolean;
    };
    const claims = Array.isArray(data.claims) ? data.claims : [];
    return {
      claims,
      offset: typeof data.offset === 'number' ? data.offset : boundedOffset,
      limit: typeof data.limit === 'number' ? data.limit : boundedLimit,
      next_offset: typeof data.next_offset === 'number' ? data.next_offset : boundedOffset + claims.length,
      has_more: data.has_more === true,
    };
  } catch (err) {
    console.error('Failed to fetch claims:', err);
    return null;
  }
}

export async function fetchJob(jobId: string, sessionId: string): Promise<Job | null> {
  if (!sessionId) return null;
  try {
    const data = await requestOperation('fetchJob', {
      params: { id: jobId },
      query: { session_id: sessionId },
    });
    return (data.job || null) as unknown as Job | null;
  } catch (err) {
    console.error('Failed to fetch job:', err);
    return null;
  }
}

export interface MemorySnippet {
  content: string;
  bank: string;
  similarity: number | null;
  created_at: string;
}

export async function fetchMemoryRecall(
  sessionId: string,
  query: string,
  opts?: { bank?: string; limit?: number }
): Promise<{ snippets: MemorySnippet[]; tenant: string } | null> {
  try {
    return (await requestOperation('fetchMemoryRecall', {
      query: { session_id: sessionId, q: query, bank: opts?.bank, limit: opts?.limit },
    })) as unknown as { snippets: MemorySnippet[]; tenant: string };
  } catch (err) {
    console.error('Failed to recall memory:', err);
    return null;
  }
}

export async function retainMemory(
  sessionId: string,
  content: string,
  opts?: { bank?: string; importance?: number }
): Promise<{ id: string; bank: string; importance: number } | null> {
  try {
    return (await requestOperation('retainMemory', {
      body: {
        session_id: sessionId,
        content,
        bank: opts?.bank || 'experiences',
        ...(opts?.importance !== undefined ? { importance: opts.importance } : {}),
      },
    })) as unknown as { id: string; bank: string; importance: number };
  } catch (err) {
    console.error('Failed to retain memory:', err);
    return null;
  }
}

export interface QirCompileReceipt {
  num_qubits: number;
  depth: number;
  gate_count: number;
  t_count: number;
  qir_profile: string;
  llvm_ir?: string;
  compiler_used: string;
  fallback_estimate: boolean;
}

export async function fetchQirCompile(qasm: string): Promise<QirCompileReceipt | null> {
  // Refusal (HTTP !ok) returns null so the caller renders "refused".
  // Transport failure throws so the caller can distinguish it from refusal.
  try {
    return (await requestOperation('fetchQirCompile', { body: { qasm } })) as unknown as QirCompileReceipt;
  } catch (err) {
    if (err instanceof OperationError && err.status !== null) return null;
    throw err;
  }
}

export interface SessionContext {
  session_id: string;
  turns: number;
  turn_cap: number;
  history_chars: number;
  history_chars_cap: number;
  would_drop: number;
  pressure_pct: number;
  prompt_tokens: number;
  completion_tokens: number;
  model?: string;
  estimated_tokens?: number;
  context_window?: number;
  compaction_stage?: number | string;
  thresholds?: {
    stage1_mask?: number;
    stage2_fold?: number;
    stage3_restart?: number;
  };
  checkpoints?: Array<{
    event_id?: number;
    timestamp?: string;
    payload?: Record<string, unknown>;
  }>;
}

// S8a: measured transcript pressure against the server's real truncation
// rule (BudgetHistory caps) — never a vendor window. Null when the
// backend is unreachable (the readout hides; data failures stay loud in
// the Go tests, not in the composer).
export async function fetchSessionContext(sessionId: string): Promise<SessionContext | null> {
  try {
    return (await requestOperation('fetchSessionContext', {
      query: { session_id: sessionId },
    })) as SessionContext;
  } catch (err) {
    console.error('Failed to fetch session context:', err);
    return null;
  }
}

// Ledger append via the authenticated bridge path (no raw fetch). Surfaces
// the backend refusal body via res.text() on !ok; throws on transport
// failure so callers can separate transport-null from refusal.
export async function appendLedgerEvent(
  sessionId: string,
  eventType: string,
  payload: Record<string, unknown>
): Promise<{ ok: boolean; record_hash?: string; event_id?: string | number; error?: string }> {
  try {
    const data = (await requestOperation('appendLedgerEvent', {
      body: { session_id: sessionId, event_type: eventType, payload },
    })) as { ok?: boolean; record_hash?: string; event_id?: string | number; error?: string };
    if (!data?.ok || !data?.record_hash) {
      return { ok: false, error: data?.error || 'ledger returned no record hash' };
    }
    return { ok: true, record_hash: data.record_hash, event_id: data.event_id };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface BackendStatus {
  reachable: boolean;
  ready: boolean;
  service?: string;
  version?: string;
  commit?: string;
  builtAt?: string;
  diskLevel?: string;
  diskReason?: string;
  message?: string;
}

// Backend liveness for the status banner (U1-a). Three states, never
// conflated: unreachable (transport failed — surfaces may be showing
// cached/empty data), degraded (health 200 but ready 503 — the reason
// rides along), healthy. Distinguishes "empty" from "backend down".
export async function fetchBackendStatus(): Promise<BackendStatus> {
  let health: Record<string, unknown>;
  try {
    const res = await apiFetch(`${API_BASE}/api/health`, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) return { reachable: false, ready: false };
    health = (await res.json()) as Record<string, unknown>;
  } catch {
    return { reachable: false, ready: false };
  }
  let ready = true;
  let message: string | undefined;
  try {
    const res = await apiFetch(`${API_BASE}/api/ready`, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) {
      ready = false;
      try {
        const body = (await res.json()) as { message?: unknown; code?: unknown };
        message =
          typeof body.message === 'string'
            ? body.message
            : typeof body.code === 'string'
              ? body.code
              : `HTTP ${res.status}`;
      } catch {
        message = `HTTP ${res.status}`;
      }
    }
  } catch {
    return { reachable: false, ready: false };
  }
  const str = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined);
  return {
    reachable: true,
    ready,
    service: str(health.service),
    version: str(health.version),
    commit: str(health.commit),
    builtAt: str(health.built_at),
    diskLevel: str(health.disk_level),
    diskReason: str(health.disk_reason),
    message,
  };
}

export type LoopAction = 'pause' | 'resume' | 'kill';

// U1-c: loop override (watch-and-interrupt). POSTs the supervisor action;
// refusals carry the backend reason as text (unknown id, illegal
// transition), transport failure returns null so the caller can tell
// "refused" from "unreachable".
export async function loopAction(
  loopId: string,
  action: LoopAction
): Promise<{ ok: true } | { error: string } | null> {
  try {
    await requestOperation('loopAction', { params: { id: loopId, action } });
    return { ok: true };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error(`Failed loop ${action}:`, err);
    return null;
  }
}
export interface TenantWriteResult {
  ok: true;
  tenant: import('@/types').Lab;
}

export interface TenantWriteError {
  error: string;
}

// Shared POST helper for the bearer-gated, admin-enveloped tenant
// mutations (U1-b). Refusals carry the backend reason verbatim
// (not-admin, expired, suspended, rate-limited…); transport failure
// returns null so the UI can tell "refused" from "unreachable".
async function postTenantMutation(
  operation: 'setTenantCeiling' | 'setTenantStatus' | 'setTenantAutonomy' | 'revokeTenantAutonomy' | 'refundTenantSpend' | 'registerTenantAdminKey',
  body: Record<string, unknown>,
  operatorToken?: string,
): Promise<TenantWriteResult | TenantWriteError | null> {
  try {
    const token = (operatorToken ?? '').trim();
    const data = await requestOperation(operation, {
      body,
      headers: token ? { Authorization: `Bearer ${token}` } : undefined,
    });
    return { ok: true, tenant: data as import('@/types').Lab };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error(`Tenant mutation ${operation} failed:`, err);
    return null;
  }
}

// U1-b: tenant ceiling / suspend-resume / refund / admin-key rotation.
// Each takes a minted AdminAction envelope (see lib/adminAction) — the
// bearer token (or lab session cookie) proves operator possession, the
// envelope proves lab-admin authority over the exact parameters. First-admin
// bootstrap (set_admin_key while the lab has no registered admin) is atomic
// first-write-wins and needs no operator token; once an admin key exists,
// rotation requires authority plus the current admin's envelope.
export function setTenantCeiling(
  tenantId: string,
  ceilingUsd: number,
  action?: import('./adminAction').AdminAction
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('setTenantCeiling', {
    tenant_id: tenantId,
    ceiling_usd: ceilingUsd,
    ...(action ? { action } : {}),
  });
}

export function setTenantStatus(
  tenantId: string,
  status: 'active' | 'suspended',
  action?: import('./adminAction').AdminAction
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('setTenantStatus', {
    tenant_id: tenantId,
    status,
    ...(action ? { action } : {}),
  });
}

export function refundTenantSpend(
  tenantId: string,
  amountUsd: number,
  reason: string,
  action?: import('./adminAction').AdminAction
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('refundTenantSpend', {
    tenant_id: tenantId,
    amount_usd: amountUsd,
    reason,
    ...(action ? { action } : {}),
  });
}

export function registerTenantAdminKey(
  tenantId: string,
  newAdminPubkeyHex: string,
  action?: import('./adminAction').AdminAction,
  operatorToken?: string,
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('registerTenantAdminKey', {
    tenant_id: tenantId,
    new_admin_pubkey_hex: newAdminPubkeyHex,
    ...(action ? { action } : {}),
  }, operatorToken);
}

export async function createLab(
  id: string,
  displayName: string,
  adminPubkeyHex?: string,
): Promise<{ ok: true; tenant: Lab } | { ok: false; error: string; unknown?: boolean }> {
  try {
    const adminKey = adminPubkeyHex?.trim();
    const tenant = (await requestOperation('createLab', {
      body: {
        id,
        display_name: displayName,
        ...(adminKey ? { admin_pubkey_hex: adminKey } : {}),
      },
    })) as unknown as Lab;
    return { ok: true, tenant };
  } catch (err) {
    return { ok: false, unknown: !(err instanceof OperationError) || err.status === null, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function refundSessionSpend(
  sessionId: string,
  amountUsd: number,
  reason: string,
  action?: import('./adminAction').AdminAction,
): Promise<{ ok: true } | { ok: false; error: string; unknown?: boolean }> {
  try {
    await requestOperation('refundSessionSpend', {
      body: {
        session_id: sessionId, amount_usd: amountUsd, reason,
        ...(action ? { action } : {}),
      },
    });
    return { ok: true };
  } catch (err) {
    return { ok: false, unknown: !(err instanceof OperationError) || err.status === null, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export function setTenantAutonomy(
  tenantId: string,
  level: 'L0' | 'L1' | 'L2' | 'L3',
  action?: import('./adminAction').AdminAction,
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('setTenantAutonomy', {
    tenant_id: tenantId,
    level,
    ...(action ? { action } : {}),
  });
}

export function revokeTenantAutonomy(
  tenantId: string,
  reason: string,
  action?: import('./adminAction').AdminAction,
): Promise<TenantWriteResult | TenantWriteError | null> {
  return postTenantMutation('revokeTenantAutonomy', {
    tenant_id: tenantId,
    reason,
    ...(action ? { action } : {}),
  });
}

export interface TenantGrantRow {
  grant_id: string;
  source_tenant: string;
  target_tenant: string;
  scopes: string[];
  expiry: string;
  revoked: boolean;
}

export async function fetchTenantGrants(): Promise<TenantGrantRow[]> {
  try {
    const res = await apiFetch(`${API_BASE}/api/tenant-grants`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const parsed = contract('grants.list', payload) as unknown as { grants?: TenantGrantRow[] };
    return Array.isArray(parsed.grants) ? parsed.grants : [];
  } catch {
    return [];
  }
}

export async function issueTenantGrant(body: Record<string, unknown>): Promise<{ ok: true; grant: Record<string, unknown> } | { ok: false; error: string; unknown?: boolean }> {
  try {
    const data = await requestOperation('issueTenantGrant', { body });
    return { ok: true, grant: data as unknown as Record<string, unknown> };
  } catch (err) {
    return { ok: false, unknown: !(err instanceof OperationError) || err.status === null, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function revokeTenantGrant(body: Record<string, unknown>): Promise<{ ok: boolean; error?: string; unknown?: boolean }> {
  try {
    const data = await requestOperation('revokeTenantGrant', { body });
    return { ok: data.ok === true };
  } catch (err) {
    return { ok: false, unknown: !(err instanceof OperationError) || err.status === null, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface ObligationRow {
  id: string;
  subject_kind: string;
  subject_id: string;
  owner: string;
  disposition: string;
  required_cases: string[];
  required_authorities: string[];
  /** Blocking unknown ids, kept for older readers. */
  unknowns?: string[];
  /** Blocking unknowns with their verbatim descriptions (the reason a row is stuck). */
  unknowns_detail?: Array<{ id: string; description: string }>;
  /** ISO timestamp, or null when the row carries no readable clock. */
  created_at?: string | null;
  /** ISO timestamp, or null when the row carries no readable clock. */
  updated_at?: string | null;
  close_ready: boolean;
  close_reasons: string[];
}

export async function fetchOpenObligations(): Promise<{ ok: true; obligations: ObligationRow[] } | { ok: false; error: string; failure: ApiFailure }> {
  try {
    const data = await requestOperation('fetchOpenObligations');
    return { ok: true, obligations: data.obligations as unknown as ObligationRow[] };
  } catch (err) {
    return failedResult(err, '/api/obligations/open');
  }
}

export async function closeObligation(id: string): Promise<{ ok: boolean; error?: string; reasons?: string[]; closed?: boolean }> {
  try {
    const data = await requestOperation('closeObligation', { params: { id }, body: {} });
    return { ok: true, closed: data.closed === true, reasons: data.reasons };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface VaultLease {
  lease_id: string;
  scope: string;
  ttl_seconds: number;
  lease_signature: string;
  issued_at: string;
  expires_at: string;
  session_id?: string;
  tenant_id?: string;
}

export async function fetchVaultLeases(sessionId?: string): Promise<VaultLease[]> {
  try {
    const qs = sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : '';
    const res = await apiFetch(`${API_BASE}/api/vault/leases${qs}`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const parsed = contract('vault.leases.list', payload) as unknown as { leases?: VaultLease[] };
    return Array.isArray(parsed.leases) ? parsed.leases : [];
  } catch {
    return [];
  }
}

export async function updateSession(
  sessionId: string,
  patch: { title?: string; spend_limit_usd?: number; status?: 'active' | 'archived'; research_goal?: string },
): Promise<{ ok: true; session: import('@/types').Session } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}`, {
      method: 'PATCH',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(patch),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    }
    return { ok: true, session: contract('sessions.update', payload) as unknown as import('@/types').Session };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function issueVaultLease(scope: string, ttlSeconds: number, sessionId?: string): Promise<{ ok: true; lease: VaultLease } | { ok: false; error: string }> {
  try {
    const data = await requestOperation('issueVaultLease', {
      body: { scope, ttl_seconds: ttlSeconds, ...(sessionId ? { session_id: sessionId } : {}) },
    });
    return { ok: true, lease: data as unknown as VaultLease };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function revokeVaultLease(leaseId: string): Promise<{ ok: boolean; error?: string }> {
  try {
    const data = await requestOperation('revokeVaultLease', { body: { lease_id: leaseId } });
    return { ok: data.revoked === true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}
export async function verifyLedger(sessionId?: string): Promise<{ ok: boolean; fault_count?: number; faults?: unknown[]; error?: string }> {
  try {
    return (await requestOperation('verifyLedger', {
      query: { session_id: sessionId || undefined },
    })) as { ok: boolean; fault_count?: number; faults?: unknown[] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface SessionExport {
  ok: true;
  manifest: unknown;
}

export interface SessionImportResult {
  ok: true;
  session_id: string;
  replayed: boolean;
}

// U2-a: session export/import + ledger export (FlightRecorder home).
// Export returns the manifest for client-side download; import posts a
// parsed manifest (unknown ids 404, invalid manifests 400 — reasons
// verbatim); ledger export returns JSON events or a markdown rendering
// (cross-tenant selections refuse whole, never redacted).
export async function exportSession(sessionId: string): Promise<SessionExport | { error: string } | null> {
  try {
    const manifest = await requestOperation('exportSession', { body: { session_id: sessionId } });
    return { ok: true, manifest: manifest as unknown };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to export session:', err);
    return null;
  }
}

export async function importSession(manifest: unknown): Promise<SessionImportResult | { error: string } | null> {
  try {
    const data = await requestOperation('importSession', { body: { manifest } });
    return { ok: true, session_id: data.session_id, replayed: data.replayed === true };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to import session:', err);
    return null;
  }
}

export async function exportLedger(
  sessionId: string,
  format: LedgerExportFormat
): Promise<{ ok: true; events?: unknown[]; markdown?: string } | { error: string } | null> {
  try {
    const data = await requestOperation('exportLedger', { body: { session_id: sessionId, format } });
    return { ok: true, events: data.events, markdown: data.markdown };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to export ledger:', err);
    return null;
  }
}

export type LedgerExportFormat = 'json' | 'markdown';

// Client-side download for exports (U2-a). DOM-guarded: returns false
// when there is no document (non-browser runtimes) so callers can fall
// back to inline display instead of crashing.
export function downloadFile(filename: string, text: string, mime: string): boolean {
  if (typeof document === 'undefined') return false;
  try {
    const blob = new Blob([text], { type: mime });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    return true;
  } catch {
    return false;
  }
}

export interface AuthChallenge {
  nonce: string;
  message: string;
  expires_at: string;
}

export interface AuthSession {
  authenticated: boolean;
  tenant_id?: string;
  pubkey_fp?: string;
}

export interface AuthServerSession {
  id: string;
  pubkey_fp: string;
  created_at: string;
  expires_at: string;
}

// Session auth (A3/A4): challenge-response login bound to a lab admin key.
// Transport failures return null (unreachable); refusals carry the backend
// reason. The session cookie is httpOnly — JS never sees the token;
// whoami is how the UI learns who it is.

export async function authChallenge(): Promise<AuthChallenge | { error: string } | null> {
  try {
    return (await requestOperation('authChallenge', { body: {} })) as unknown as AuthChallenge;
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to fetch auth challenge:', err);
    return null;
  }
}

export async function authLogin(
  tenantId: string,
  pubkeyHex: string,
  nonce: string,
  signatureHex: string,
  dual?: { alg?: string[]; kid?: string; mldsa_pubkey_hex?: string; dual_signature?: unknown },
): Promise<{ ok: true; tenant_id: string; pubkey_fp: string } | { error: string } | null> {
  try {
    const data = (await requestOperation('authLogin', {
      body: {
        tenant_id: tenantId, pubkey_hex: pubkeyHex, nonce, signature_hex: signatureHex,
        ...(dual?.dual_signature ? {
          alg: dual.alg, kid: dual.kid, mldsa_pubkey_hex: dual.mldsa_pubkey_hex,
          dual_signature: dual.dual_signature,
        } : {}),
      },
    })) as unknown as { ok: true; tenant_id: string; pubkey_fp: string };
    authenticatedSession = true;
    setAuthPhase('authenticated');
    if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
      window.dispatchEvent(new CustomEvent(AUTH_CHANGED_EVENT));
    }
    return data;
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to log in:', err);
    return null;
  }
}

export async function authLogout(): Promise<boolean> {
  try {
    const data = await requestOperation('authLogout');
    if (data.ok === true) {
      authenticatedSession = false;
      setAuthPhase('anonymous');
      if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
        window.dispatchEvent(new CustomEvent(AUTH_CHANGED_EVENT));
      }
    }
    return data.ok === true;
  } catch (err) {
    console.error('Failed to log out:', err);
    return false;
  }
}

export async function authWhoami(): Promise<AuthSession | null> {
  try {
    const data = (await requestOperation('authWhoami')) as unknown as AuthSession;
    authenticatedSession = data.authenticated === true;
    setAuthPhase(data.authenticated === true ? 'authenticated' : 'anonymous');
    return data;
  } catch (err) {
    console.error('Failed to check session:', err);
    return null;
  }
}

export async function authSessions(): Promise<AuthServerSession[] | { error: string } | null> {
  try {
    const data = (await requestOperation('authSessions')) as { sessions?: AuthServerSession[] };
    return data.sessions || [];
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to list sessions:', err);
    return null;
  }
}

export async function authRevoke(id: string): Promise<{ ok: true } | { error: string } | null> {
  try {
    await requestOperation('authRevoke', { body: { id } });
    return { ok: true };
  } catch (err) {
    if (err instanceof OperationError) return { error: err.message };
    console.error('Failed to revoke session:', err);
    return null;
  }
}

// Same-origin rendering for Atlas lens bytes. The browser CSP stays
// img-src 'self'; the Next route forwards the session cookie to Go.
export function lensImageProxyUrl(url: string | null | undefined): string | null {
  if (!url) return null;
  if (!/^https?:\/\//i.test(url)) return url; // data:/blob: stays inline
  return `/api/lens-image?url=${encodeURIComponent(url)}`;
}

export async function requestObservatoryLens(params: {
  sessionId: string;
  targetSystem: string;
  prompt?: string;
  taskType?: string;
  imageUrl?: string;
  depthAssetId?: string;
  camera?: { position: number[]; orientation: number[] };
  voxelSize?: number;
  ephemeralPurge?: boolean;
}): Promise<{
  ok: boolean;
  operation_id?: string;
  watermark?: string;
  cost_usd?: number;
  idempotency_key?: string;
  error?: string;
}> {
  try {
    const idemKey =
      typeof crypto !== 'undefined' && 'randomUUID' in crypto
        ? crypto.randomUUID()
        : `lens-${Date.now()}-${Math.random().toString(36).slice(2)}`;
    return (await requestOperation('requestObservatoryLens', {
      headers: { 'Idempotency-Key': idemKey },
      body: {
        session_id: params.sessionId,
        target_system: params.targetSystem,
        prompt: params.prompt,
        task_type: params.taskType || 'images2PosedRGBD',
        ...(params.imageUrl ? { image_url: params.imageUrl } : {}),
        ...(params.depthAssetId ? { depth_asset_id: params.depthAssetId } : {}),
        ...(params.camera ? { camera: params.camera } : {}),
        ...(params.voxelSize ? { voxel_size: params.voxelSize } : {}),
        ...(params.ephemeralPurge ? { ephemeral_purge: true } : {}),
      },
    })) as {
      ok: boolean;
      operation_id?: string;
      watermark?: string;
      cost_usd?: number;
      idempotency_key?: string;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

/** Upload inline base64 media as an Atlas project asset (P1 rail). */
export async function uploadObservatoryAsset(params: {
  sessionId: string;
  dataBase64: string;
  displayName?: string;
}): Promise<{ ok: boolean; asset_id?: string; idempotency_key?: string; error?: string }> {
  try {
    return (await requestOperation('uploadObservatoryAsset', {
      body: {
        session_id: params.sessionId,
        data_base64: params.dataBase64,
        display_name: params.displayName,
      },
    })) as { ok: boolean; asset_id?: string; idempotency_key?: string };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

/** Resolve a lens operation to its terminal record (persists promptUsed). */
export async function resolveObservatoryLens(params: {
  sessionId: string;
  operationId: string;
}): Promise<{
  ok: boolean;
  done?: boolean;
  prompt_used?: string;
  asset_urls?: string[];
  local_paths?: string[];
  error?: unknown;
}> {
  try {
    return (await requestOperation('resolveObservatoryLens', {
      body: { session_id: params.sessionId, operation_id: params.operationId },
    })) as {
      ok: boolean;
      done?: boolean;
      prompt_used?: string;
      asset_urls?: string[];
      local_paths?: string[];
      error?: unknown;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

/** Per-session lens history from our own reservation ledger (rated
 * invoices stay on the billing dashboard — present as reservations). */
export interface LensHistoryOp {
  operation_id: string;
  task_type?: string;
  cost_usd?: number;
  prompt_used?: string;
  resolved?: boolean;
  ephemeral_purge?: boolean;
  local_paths?: string[];
}

export async function fetchLensHistory(sessionId: string): Promise<{
  ok: boolean;
  operations?: LensHistoryOp[];
  error?: string;
}> {
  try {
    return (await requestOperation('fetchLensHistory', {
      query: { session_id: sessionId },
    })) as unknown as { ok: boolean; operations?: LensHistoryOp[] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function fetchObservatoryLensStatus(operationId: string): Promise<Record<string, unknown>> {
  try {
    return (await requestOperation('fetchObservatoryLensStatus', {
      query: { operation_id: operationId },
    })) as Record<string, unknown>;
  } catch (err) {
    return { error: (err as Error).message || 'Network error' };
  }
}

// -----------------------------------------------------------------------------
// Vault pre-registration (P3): seal expectations before compute, evaluate
// measurements against them. All math lives server-side; the console only
// renders ledger-bound values (never invented).
// -----------------------------------------------------------------------------

export interface SealedPrediction {
  prediction_hash: string;
  target_system: string;
  method: string;
  quantity: string;
  expected_mean: number;
  expected_std: number;
  budget_cap_usd: number;
  author: string;
  p_correlated: number;
}

export interface PredictionEvaluation {
  prediction_hash: string;
  measured_value: number;
  surprise_z: number;
  surprise_ratio: number;
  brier_score: number;
  within_3sigma: boolean;
  level?: string;
}

export async function sealPrediction(params: {
  sessionId: string;
  targetSystem: string;
  method: string;
  quantity: string;
  expectedMean: number;
  expectedStd: number;
  budgetCapUsd?: number;
  author?: string;
  pCorrelated?: number;
}): Promise<{ ok: boolean; prediction_hash?: string; expected_std_used?: number; std_floor_applied?: boolean; error?: string }> {
  try {
    return (await requestOperation('sealPrediction', {
      body: {
        session_id: params.sessionId,
        target_system: params.targetSystem,
        method: params.method,
        quantity: params.quantity,
        expected_mean: params.expectedMean,
        expected_std: params.expectedStd,
        budget_cap_usd: params.budgetCapUsd ?? 0,
        author: params.author ?? 'console-operator',
        p_correlated: params.pCorrelated ?? 0.88,
      },
    })) as {
      ok: boolean;
      prediction_hash?: string;
      expected_std_used?: number;
      std_floor_applied?: boolean;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function evaluatePrediction(params: {
  sessionId: string;
  predictionHash: string;
  measuredValue: number;
  jobId?: string;
}): Promise<{
  ok: boolean;
  surprise_z?: number;
  surprise_ratio?: number;
  brier_score?: number;
  within_3sigma?: boolean;
  level?: string;
  error?: string;
}> {
  try {
    return (await requestOperation('evaluatePrediction', {
      body: {
        session_id: params.sessionId,
        prediction_hash: params.predictionHash,
        measured_value: params.measuredValue,
        ...(params.jobId ? { job_id: params.jobId } : {}),
      },
    })) as {
      ok: boolean;
      surprise_z?: number;
      surprise_ratio?: number;
      brier_score?: number;
      within_3sigma?: boolean;
      level?: string;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface PredictionAssertion {
  prediction_hash: string;
  rho: number;
  evidence_refs: string[];
}

export async function fetchLatestPrediction(sessionId: string): Promise<{
  ok: boolean;
  sealed?: SealedPrediction | null;
  evaluation?: PredictionEvaluation | null;
  assertion?: PredictionAssertion | null;
  error?: string;
}> {
  try {
    return (await requestOperation('fetchLatestPrediction', {
      query: { session_id: sessionId },
    })) as unknown as {
      ok: boolean;
      sealed?: SealedPrediction | null;
      evaluation?: PredictionEvaluation | null;
      assertion?: PredictionAssertion | null;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export async function assertPrediction(params: {
  sessionId: string;
  predictionHash: string;
  rho: number;
  evidenceRefs: string[];
}): Promise<{ ok: boolean; prediction_hash?: string; rho?: number; error?: string }> {
  try {
    return (await requestOperation('assertPrediction', {
      body: {
        session_id: params.sessionId,
        prediction_hash: params.predictionHash,
        rho: params.rho,
        evidence_refs: params.evidenceRefs,
      },
    })) as { ok: boolean; prediction_hash?: string; rho?: number };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface AuthorCalibration {
  sealed: number;
  evaluated: number;
  mean_brier_score?: number;
  mean_abs_z?: number;
}

export async function fetchCalibration(sessionId: string): Promise<{
  ok: boolean;
  authors?: Record<string, AuthorCalibration>;
  evaluations?: number;
  mean_brier_score?: number;
  mean_abs_z?: number;
  error?: string;
}> {
  try {
    return (await requestOperation('fetchCalibration', {
      query: { session_id: sessionId },
    })) as unknown as {
      ok: boolean;
      authors?: Record<string, AuthorCalibration>;
      evaluations?: number;
      mean_brier_score?: number;
      mean_abs_z?: number;
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

export interface HistoryPrediction {
  event_type?: string;
  prediction_hash?: string;
  expected_mean?: number;
  expected_std?: number;
  surprise_z?: number;
  level?: string;
  rho?: number;
  [key: string]: unknown;
}

export async function fetchPredictionHistory(
  sessionId: string,
  limit = 50,
): Promise<{ ok: boolean; count?: number; predictions?: HistoryPrediction[]; error?: string }> {
  try {
    return (await requestOperation('fetchPredictionHistory', {
      query: { session_id: sessionId, limit },
    })) as unknown as { ok: boolean; count?: number; predictions?: HistoryPrediction[] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// Ledger export for agent-player overlays (gaze trails) and replay.
// Returns newest-first records; callers filter by event_type / payload.
export async function fetchLedgerExport(
  sessionId: string,
): Promise<{ ok: boolean; events?: Array<Record<string, unknown>>; error?: string }> {
  try {
    const data = (await requestOperation('fetchLedgerExport', {
      body: { session_id: sessionId, format: 'json' },
    })) as unknown as { events?: Array<Record<string, unknown>> };
    return { ok: true, events: Array.isArray(data.events) ? data.events : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}

// ---------------------------------------------------------------------------
// Wave-3 data layer (append-only block; every line above is untouched by
// design — another workstream depends on this file's exact shape above).
// ---------------------------------------------------------------------------

// Single chokepoint for client-side error reporting. Today this logs via
// console.error only; it is the future Sentry hook — wire Sentry here once
// and every surface (incl. ErrorBoundary) reports through it, never via
// ad-hoc console.error at call sites.
// Future Sentry wiring (sketch — not a dependency, do not uncomment
// without adding @sentry/nextjs):
//   // Sentry.init({ dsn: process.env.NEXT_PUBLIC_SENTRY_DSN });
//   // Sentry.withScope((scope) => {
//   //   scope.setTag("context", context);
//   //   Sentry.captureException(err);
//   // });
export function reportError(context: string, err: unknown): void {
  console.error(`[kubona:${context}]`, err);
}

// Inflight GET coalescing keyed by URL + request headers. Concurrent
// identical GETs share one fetch promise; the entry is deleted on settle
// (fulfilled or rejected) so later calls re-fetch. Non-GET methods
// (POST/PUT/DELETE, incl. an explicit method in init) never coalesce —
// they always issue their own fetch.
const dedupInflight = new Map<string, Promise<unknown>>();
const operationInflight = new Map<string, Promise<unknown>>();
// Long-lived read projections that mount in multiple sibling panels are
// coalesced while in flight. Keep this allowlist narrow: one-shot surfaces
// (e.g. FleetRadar loading skeleton -> remount) must be able to retry after
// a pending request is abandoned.
const DEDUPED_GET_OPERATIONS = new Set(['fetchLoopParts', 'fetchSessionContext']);

function dedupHeaderKey(init?: RequestInit): string {
  const h = init?.headers;
  if (!h) return '';
  if (h instanceof Headers) {
    return JSON.stringify([...h.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
  }
  if (Array.isArray(h)) {
    return JSON.stringify([...h].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
  }
  return JSON.stringify(
    Object.entries(h as Record<string, string>).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  );
}

function dedupKeyFor(url: string, init?: RequestInit): string {
  return `${url}|${dedupHeaderKey(init)}`;
}

export function dedupedGet<T>(url: string, init?: RequestInit): Promise<T> {
  const method = (init?.method ?? 'GET').toUpperCase();
  if (method !== 'GET') {
    return apiFetch(url, init ?? {}).then(async (res) => ((await res.json()) as T));
  }
  const key = dedupKeyFor(url, init);
  const existing = dedupInflight.get(key);
  if (existing) return existing as Promise<T>;
  const pending: Promise<T> = apiFetch(url, { cache: 'no-store', ...init }).then(
    async (res) => {
      // A refused GET is not a payload. Parsing the error body as T was the
      // Wave-3 bug: a 401/404 JSON object could masquerade as data.
      if (!res.ok) {
        let detail = '';
        try { detail = (await res.text()).trim(); } catch { /* no body */ }
        let path = url;
        try { path = new URL(url, 'http://localhost').pathname; } catch { /* keep url */ }
        throw new OperationError('dedupedGet', res.status, detail ? `GET ${path} refused (HTTP ${res.status}): ${detail}` : `GET ${path} refused (HTTP ${res.status})`, path);
      }
      return (await res.json()) as T;
    },
  );
  dedupInflight.set(key, pending);
  const cleanup = (): void => {
    if (dedupInflight.get(key) === pending) dedupInflight.delete(key);
  };
  pending.then(cleanup, cleanup);
  return pending;
}

// Test-only: clears the inflight map between cases (module state must not
// leak across suites).
export function resetDedupForTests(): void {
  dedupInflight.clear();
  operationInflight.clear();
}


// ---------------------------------------------------------------------------
// Publication pipeline (R1/R4): manuscripts are server-owned evidence. The
// console only creates drafts from the stored campaign, asks for a build,
// signs off, and downloads artifacts; it never authors numbers.
// ---------------------------------------------------------------------------

export interface ManuscriptSummary {
  id: string;
  title: string;
  document_type?: string;
  state: 'draft' | 'reviewed' | 'signed' | 'built' | string;
  content_hash: string;
  build_hash?: string;
  created_at: string;
  updated_at: string;
}

export interface ManuscriptSection {
  slug: string;
  title: string;
  latex: string;
  position: number;
}

export interface ManuscriptArtifact {
  name: string;
  sha256: string;
  size: number;
  created_at: string;
}

export interface ManuscriptSignoff {
  signer_pubkey_hex: string;
  signature_hex: string;
  content_hash: string;
  expiry: string;
  signed_at: string;
  alg?: string[];
  kid?: string;
  mldsa_pubkey_hex?: string;
  dual_signature?: unknown;
}

export interface ManuscriptReviewRecord {
  id: string;
  reviewer: string;
  recommendation: 'ACCEPT' | 'REVISE' | 'REJECT' | string;
  acceptable: boolean;
  mean_score: number;
  hygiene: number;
  content_hash: string;
  created_at: string;
}

export interface StructuredAuthor {
  name: string;
  affiliation?: string;
  orcid?: string;
  credit_roles?: string[];
  corresponding?: boolean;
}

export interface ManuscriptCompletenessCheck {
  id: string;
  passed: boolean;
  severity: 'blocking' | 'warning' | string;
  detail: string;
}

export interface ManuscriptCompletenessReport {
  complete: boolean;
  hardware_jobs: number;
  hardware_circuits_bundled: number;
  supplement_files: number;
  blocking: string[];
  warnings: string[];
  checks: ManuscriptCompletenessCheck[];
}

export interface ManuscriptDiffSection {
  slug: string;
  status: 'unchanged' | 'added' | 'removed' | 'modified' | string;
  base_title: string;
  cur_title: string;
  base_chars: number;
  cur_chars: number;
  delta_chars: number;
  base_excerpt: string;
  cur_excerpt: string;
  unified_diff?: string;
}

export interface ManuscriptDiffReport {
  manuscript_id: string;
  against_id: string;
  title_changed: boolean;
  abstract_changed: boolean;
  hash_changed: boolean;
  sections_changed: number;
  sections: ManuscriptDiffSection[];
  title_diff?: { base: string; current: string };
  abstract_diff?: string;
  citations_added?: string[];
  citations_removed?: string[];
}

export interface Manuscript {
  id: string;
  session_id: string;
  title: string;
  subtitle?: string;
  document_type?: string;
  layout_profile?: string;
  review_track?: string;
  parent_manuscript_id?: string;
  authors?: string[];
  structured_authors?: StructuredAuthor[] | null;
  scholarly?: Record<string, string> | null;
  section_overrides?: Record<string, string> | null;
  abstract: string;
  state: string;
  content_hash: string;
  build_hash?: string;
  review: Record<string, unknown>;
  verification?: ManuscriptVerificationReport['report'] | null;
  source_date_epoch: number;
  created_at: string;
  updated_at: string;
  sections: ManuscriptSection[];
  citations: Array<{
    key: string;
    title: string;
    authors: string;
    year: string;
    doi: string;
    claim_id?: string;
    source_id?: string;
    verified?: boolean;
  }>;
  artifacts: ManuscriptArtifact[];
  signoff: ManuscriptSignoff | null;
}

export interface ManuscriptAnnotation {
  id: string;
  manuscript_id: string;
  author: string;
  anchor: string;
  body: string;
  status: 'open' | 'addressed' | 'dismissed' | string;
  content_hash: string;
  created_at: string;
  updated_at: string;
}

export interface ManuscriptDetail {
  manuscript: Manuscript;
  reviews: ManuscriptReviewRecord[];
  annotations: ManuscriptAnnotation[];
  open_annotations: number;
}

export type ManuscriptResult<T> =
  | { ok: true; data: T }
  | { ok: false; error: string; status: number; code?: string; details?: Record<string, unknown> };

function manuscriptFailure(res: Response, payload: Record<string, unknown>): ManuscriptResult<never> {
  const message = typeof payload.message === 'string'
    ? payload.message
    : typeof payload.error === 'string'
      ? payload.error
      : `manuscript request failed (${res.status})`;
  const code = typeof payload.code === 'string'
    ? payload.code
    : typeof payload.error_code === 'string'
      ? payload.error_code
      : undefined;
  const details = payload.details && typeof payload.details === 'object'
    ? (payload.details as Record<string, unknown>)
    : undefined;
  return { ok: false, error: message.slice(0, 1200), status: res.status, code, details };
}

export async function fetchManuscripts(sessionId: string): Promise<ManuscriptResult<{ manuscripts: ManuscriptSummary[] }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.list', payload) as unknown as { manuscripts: ManuscriptSummary[] } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function fetchManuscript(sessionId: string, id: string): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.detail', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}


export async function createManuscript(
  sessionId: string,
  body: {
    request_id?: string;
    title?: string;
    subtitle?: string;
    document_type?: 'academic_preprint' | 'white_paper' | 'discovery_dossier' | 'technical_report';
    layout_profile?: 'single' | 'twocolumn';
    review_track?: 'empirical_hardware' | 'empirical_simulation' | 'qec_code_study' | 'formal_proof';
    auto_figures?: boolean;
    authors?: string[];
    structured_authors?: StructuredAuthor[];
    abstract?: string;
    section_overrides?: Record<string, string>;
    parent_manuscript_id?: string;
    evidence_refs?: string[];
    proof_hash?: string;
    citations?: ManuscriptCitationInput[];
    figures?: Array<{ name: string; content_b64: string; caption?: string }>;
    scholarly?: Record<string, string>;
    build?: boolean;
  },
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.create', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function buildManuscript(
  sessionId: string,
  id: string,
  options?: { resyncTemplate?: boolean },
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/build`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        ...(options?.resyncTemplate ? { body: JSON.stringify({ resync_template: true }) } : {}),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.build', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function reviewManuscript(sessionId: string, id: string): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/reviews`,
      { method: 'POST', cache: 'no-store', headers: authHeaders({ 'Content-Type': 'application/json' }) },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.review', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function signoffManuscript(
  sessionId: string,
  id: string,
  contentHash: string,
  expiry?: string,
  custodySig?: {
    signer_pubkey_hex: string; signature_hex: string;
    alg?: string[]; kid?: string; mldsa_pubkey_hex?: string; dual_signature?: unknown;
  },
  options?: { acknowledgeUnverified?: boolean },
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/signoff`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          content_hash: contentHash,
          ...(expiry ? { expiry } : {}),
          ...(options?.acknowledgeUnverified ? { acknowledge_unverified: true } : {}),
          ...(custodySig ? {
            signer_pubkey_hex: custodySig.signer_pubkey_hex,
            signature_hex: custodySig.signature_hex,
            ...(custodySig.alg ? {
              alg: custodySig.alg,
              kid: custodySig.kid,
              mldsa_pubkey_hex: custodySig.mldsa_pubkey_hex,
              dual_signature: custodySig.dual_signature,
            } : {}),
          } : {}),
        }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.signoff', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function stageManuscriptDeposit(
  sessionId: string,
  id: string,
  track?: 'formal' | 'empirical',
): Promise<ManuscriptResult<{ ok: boolean; manifest: Record<string, unknown> }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/deposit`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: track ? JSON.stringify({ track }) : undefined,
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.deposit', payload) as unknown as { ok: boolean; manifest: Record<string, unknown> } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ManuscriptDepositValidationIssue {
  field: string;
  code: string;
  message: string;
}

export interface ManuscriptDepositValidation {
  ok: boolean;
  valid: boolean;
  dry_run: boolean;
  schema: string;
  datacite_rules: string;
  source: string;
  manuscript_id: string;
  session_id: string;
  metadata: Record<string, unknown>;
  errors: ManuscriptDepositValidationIssue[];
  warnings: string[];
  error_count: number;
  warning_count: number;
}

export interface ManuscriptDepositExecution {
  ok: boolean;
  state?: string;
  replayed?: boolean;
  already_published?: boolean;
  manuscript_id?: string;
  content_hash?: string;
  deposit_id?: string;
  doi?: string | null;
  record_url?: string;
  sandbox?: boolean;
  ledger_receipt?: string;
  no_new_upload?: boolean;
  error?: string;
  message?: string;
}

export async function validateManuscriptDeposit(
  sessionId: string,
  id: string,
  options?: { track?: 'formal' | 'empirical'; metadata?: Record<string, unknown> },
): Promise<ManuscriptResult<ManuscriptDepositValidation>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/deposit/validate`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          ...(options?.track ? { track: options.track } : {}),
          ...(options?.metadata ? { metadata: options.metadata } : {}),
        }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.depositValidate', payload) as unknown as ManuscriptDepositValidation };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function executeManuscriptDeposit(
  sessionId: string,
  id: string,
  options: {
    confirm: true;
    publish?: boolean;
    track?: 'formal' | 'empirical';
    metadata?: Record<string, unknown>;
    operatorToken: string;
  },
): Promise<ManuscriptResult<ManuscriptDepositExecution>> {
  try {
    const token = options.operatorToken.trim();
    if (!token) return { ok: false, error: 'operator bearer is required for external deposit execution', status: 0 };
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/deposit/execute`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: {
          ...authHeaders({ 'Content-Type': 'application/json' }),
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({
          confirm: options.confirm === true,
          ...(options.publish !== undefined ? { publish: options.publish } : {}),
          ...(options.track ? { track: options.track } : {}),
          ...(options.metadata ? { metadata: options.metadata } : {}),
        }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.depositExecute', payload) as unknown as ManuscriptDepositExecution };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export function manuscriptArtifactUrl(sessionId: string, id: string, name: string): string {
  // Keep the project's path separators: "sections/results.tex" is a route,
  // not a single encoded segment (pdfTeX project paths are nested).
  const encodedName = name.split('/').map((segment) => encodeURIComponent(segment)).join('/');
  return `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/artifacts/${encodedName}`;
}


export async function fetchManuscriptAnnotations(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<{ annotations: ManuscriptAnnotation[] }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/annotations`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.annotations', payload) as unknown as { annotations: ManuscriptAnnotation[] } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function createManuscriptAnnotation(
  sessionId: string,
  id: string,
  anchor: string,
  body: string,
): Promise<ManuscriptResult<{ annotation: ManuscriptAnnotation }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/annotations`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ anchor, body }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.annotation', payload) as unknown as { annotation: ManuscriptAnnotation } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function setManuscriptAnnotationStatus(
  sessionId: string,
  id: string,
  annotationId: string,
  status: 'open' | 'addressed' | 'dismissed',
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/annotations/${encodeURIComponent(annotationId)}`,
      {
        method: 'PATCH',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ status }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.detail', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}



/**
 * Download an artifact through the authenticated transport. A plain anchor
 * works with the session cookie but not a bearer-only console, so the bytes
 * are fetched with the same headers every other call uses.
 */
export async function downloadManuscriptArtifact(
  sessionId: string,
  id: string,
  name: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(manuscriptArtifactUrl(sessionId, id, name), {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) {
      const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
      const message = typeof payload.message === 'string'
        ? payload.message
        : `artifact download failed (${res.status})`;
      return { ok: false, error: message.slice(0, 280) };
    }
    const blob = await res.blob();
    const objectUrl = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = objectUrl;
    link.download = name.split('/').pop() || 'artifact';
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280) };
  }
}


export interface ManuscriptCitationInput {
  key: string;
  title: string;
  authors: string;
  year: string;
  doi?: string;
  claim_id?: string;
  source_id?: string;
}

/** Replace a draft's reference list; the server recomposes the document. */
export async function replaceManuscriptCitations(
  sessionId: string,
  id: string,
  citations: ManuscriptCitationInput[],
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/citations`,
      {
        method: 'PUT',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ citations }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.detail', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ManuscriptVerificationReport {
  report: {
    content_hash?: string;
    checked_at?: string;
    summary?: {
      status?: string;
      numbers_checked?: number;
      citations_checked?: number;
      blocking?: number;
      unverified?: number;
    };
    numbers?: Array<{
      text: string;
      value: number;
      unit?: string;
      status: string;
      matched_path?: string;
      source_id?: string;
    }>;
    citations?: Array<{
      key: string;
      title?: string;
      doi?: string;
      status: string;
      note?: string;
      error?: string;
    }>;
  } | null;
  status: string;
}

export async function verifyManuscript(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<ManuscriptVerificationReport>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/verify`,
      { method: 'POST', cache: 'no-store', headers: authHeaders({ 'Content-Type': 'application/json' }) },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.verify', payload) as unknown as ManuscriptVerificationReport };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function updateManuscriptDraft(
  sessionId: string,
  id: string,
  patch: {
    title?: string;
    subtitle?: string;
    abstract?: string;
    authors?: string[];
    structured_authors?: StructuredAuthor[];
    layout_profile?: 'single' | 'twocolumn';
    document_type?: 'academic_preprint' | 'white_paper' | 'discovery_dossier' | 'technical_report';
    review_track?: 'empirical_hardware' | 'empirical_simulation' | 'qec_code_study' | 'formal_proof';
    section_overrides?: Record<string, string>;
    scholarly?: Record<string, string>;
    figures?: Array<{ name: string; content_b64: string; caption?: string }>;
  },
): Promise<ManuscriptResult<ManuscriptDetail>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(patch),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.detail', payload) as unknown as ManuscriptDetail };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function deleteManuscript(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<{ ok: boolean; deleted?: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}`,
      { method: 'DELETE', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.delete', payload) as unknown as { ok: boolean; deleted?: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ManuscriptExportBundle {
  manuscript_id: string;
  session_id: string;
  content_hash: string;
  artifact_hashes: Record<string, string>;
  ro_crate_profile?: string;
  ro_crate: Record<string, unknown>;
  prov_json: Record<string, unknown>;
  credit: { version: string; contributors: Array<Record<string, unknown>> };
}

export async function exportManuscriptBundle(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<ManuscriptExportBundle>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/export`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.export', payload) as unknown as ManuscriptExportBundle };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

/**
 * Fetch an artifact blob through the authenticated transport for inline
 * rendering (HTML5 companion reader, PDF preview, figure lightbox).
 */
export interface ManuscriptDetachedSignature {
  schema: string;
  manuscript_id: string;
  session_id: string;
  content_hash: string;
  build_hash: string;
  manifest: Record<string, unknown>;
  manifest_sha256: string;
  signature_algorithm: string;
  signature_domain: string;
  signature: Record<string, unknown>;
  signer_ed25519_pubkey_hex: string;
  signer_mldsa65_pubkey_hex: string;
  kid: string;
  signed: boolean;
  trusted_signer: boolean;
}

export interface ManuscriptSignatureVerification {
  ok: boolean;
  verified: boolean;
  signature_verified: boolean;
  files_verified: boolean;
  manuscript_id: string;
  session_id: string;
  manifest_sha256: string;
  signature_domain?: string;
  kid?: string;
  signer_ed25519_pubkey_hex?: string;
  signer_mldsa65_pubkey_hex?: string;
  trusted_signer?: boolean;
  errors?: string[];
}

/** Fetch the detached Ed25519+ML-DSA-65 artifact signature manifest (E-06). */
export async function fetchManuscriptDetachedSignature(
  sessionId: string,
  id: string,
): Promise<{ ok: true; data: ManuscriptDetachedSignature } | { ok: false; error: string; status: number }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/detached-signature`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      const message = typeof payload.message === 'string' ? payload.message : `detached signature unavailable (${res.status})`;
      return { ok: false, error: message.slice(0, 400), status: res.status };
    }
    return { ok: true, data: contract('manuscripts.detachedSignature', payload) as unknown as ManuscriptDetachedSignature };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 400), status: 0 };
  }
}

/** Verify the detached artifact signature (optionally against tampered artifact hashes). */
export async function verifyManuscriptDetachedSignature(
  sessionId: string,
  id: string,
  body: Record<string, unknown> = {},
): Promise<{ ok: true; data: ManuscriptSignatureVerification } | { ok: false; error: string; status: number }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/verify-signature`,
      {
        method: 'POST', cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      const detail = Array.isArray(payload.details) ? '' : '';
      const errors = (payload.details as { errors?: unknown } | undefined)?.errors;
      const message = typeof payload.message === 'string'
        ? `${payload.message}${detail}${Array.isArray(errors) && errors.length ? `: ${errors.join('; ')}` : ''}`
        : `detached signature verification failed (${res.status})`;
      return { ok: false, error: message.slice(0, 400), status: res.status };
    }
    return { ok: true, data: contract('manuscripts.signatureVerification', payload) as unknown as ManuscriptSignatureVerification };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 400), status: 0 };
  }
}

export async function fetchManuscriptArtifactBlob(
  sessionId: string,
  id: string,
  name: string,
): Promise<{ ok: true; blob: Blob } | { ok: false; error: string }> {
  try {
    const url = `${manuscriptArtifactUrl(sessionId, id, name)}?disposition=inline`;
    const res = await apiFetch(url, { cache: 'no-store', headers: authHeaders() });
    if (!res.ok) {
      const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
      const message = typeof payload.message === 'string'
        ? payload.message
        : `artifact load failed (${res.status})`;
      return { ok: false, error: message.slice(0, 400) };
    }
    const blob = await res.blob();
    return { ok: true, blob };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 400) };
  }
}

export async function fetchManuscriptCompleteness(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<{ manuscript_id: string; session_id: string; completeness: ManuscriptCompletenessReport }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/completeness`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return {
      ok: true,
      data: contract('manuscripts.completeness', payload) as unknown as {
        manuscript_id: string;
        session_id: string;
        completeness: ManuscriptCompletenessReport;
      },
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function fetchManuscriptDiff(
  sessionId: string,
  id: string,
  againstId?: string,
): Promise<ManuscriptResult<ManuscriptDiffReport>> {
  try {
    const qs = againstId ? `?against=${encodeURIComponent(againstId)}` : '';
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/diff${qs}`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('manuscripts.diff', payload) as unknown as ManuscriptDiffReport };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function downloadManuscriptArchive(
  sessionId: string,
  id: string,
  kind: 'zip' | 'arxiv-tar' | 'deposit-zip',
): Promise<{ ok: true } | { ok: false; error: string }> {
  const path = kind === 'deposit-zip'
    ? `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/deposit/bundle.zip`
    : `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/manuscripts/${encodeURIComponent(id)}/export?format=${encodeURIComponent(kind)}`;
  const filename = kind === 'arxiv-tar'
    ? `${id}_arxiv.tar.gz`
    : kind === 'deposit-zip'
      ? `${id}_zenodo_deposit.zip`
      : `${id}_ro-crate.zip`;
  try {
    const res = await apiFetch(path, { method: 'GET', cache: 'no-store', headers: authHeaders() });
    if (!res.ok) {
      const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
      const message = typeof payload.message === 'string'
        ? payload.message
        : `archive download failed (${res.status})`;
      return { ok: false, error: message.slice(0, 400) };
    }
    const blob = await res.blob();
    const objectUrl = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = objectUrl;
    link.download = filename;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 400) };
  }
}

export interface FormalVerificationEntry {
  event_id?: number;
  event_type?: string;
  timestamp?: string;
  proof_hash?: string;
  theorem_names?: string[];
  axioms_used?: string[];
  verdict?: string;
  sorry_ax?: number;
  challenge?: string;
  toolchain?: string;
  kernel_isolated?: boolean;
  sandbox_isolated?: boolean;
  payload?: Record<string, unknown>;
}

function normalizeFormalVerificationEntry(raw: Record<string, unknown>): FormalVerificationEntry {
  const inner = (raw.payload && typeof raw.payload === 'object' && !Array.isArray(raw.payload))
    ? (raw.payload as Record<string, unknown>)
    : raw;
  const pickStrings = (...vals: unknown[]): string[] | undefined => {
    for (const v of vals) {
      if (Array.isArray(v)) return v.map((x) => String(x));
    }
    return undefined;
  };
  const eventId = typeof raw.id === 'number'
    ? raw.id
    : (typeof raw.event_id === 'number' ? raw.event_id : undefined);
  const sorryVal = typeof inner.sorry_ax === 'number'
    ? inner.sorry_ax
    : (typeof inner.sorry_count === 'number' ? inner.sorry_count : undefined);
  return {
    event_id: eventId,
    event_type: typeof raw.event_type === 'string' ? raw.event_type : undefined,
    timestamp: typeof raw.timestamp === 'string' ? raw.timestamp : undefined,
    proof_hash: typeof inner.proof_hash === 'string' ? inner.proof_hash : undefined,
    theorem_names: pickStrings(inner.theorem_names, inner.target_theorems, inner.theorems),
    axioms_used: pickStrings(inner.axioms_used, inner.axioms),
    verdict: typeof inner.verdict === 'string' ? inner.verdict : undefined,
    sorry_ax: sorryVal,
    challenge: typeof inner.challenge === 'string' ? inner.challenge : undefined,
    toolchain: typeof inner.toolchain === 'string' ? inner.toolchain : undefined,
    kernel_isolated: typeof inner.kernel_isolated === 'boolean' ? inner.kernel_isolated : undefined,
    sandbox_isolated: typeof inner.sandbox_isolated === 'boolean' ? inner.sandbox_isolated : undefined,
    payload: inner,
  };
}

export async function fetchFormalVerifications(
  sessionId: string,
): Promise<{ verifications: FormalVerificationEntry[] } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/formal-verifications`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('formal.list', payload) as unknown as {
      verifications: Array<Record<string, unknown>>;
    };
    return {
      verifications: (checked.verifications ?? []).map(normalizeFormalVerificationEntry),
    };
  } catch {
    return null;
  }
}

export async function submitFormalVerification(
  sessionId: string,
  body: { payload: Record<string, unknown>; signature_hex?: string; signature?: string; pubkey_hex: string },
): Promise<ManuscriptResult<{ ok: boolean; proof_hash?: string; event_id?: number; entry_hash?: string }>> {
  try {
    const wireBody = {
      payload: body.payload,
      signature_hex: body.signature_hex ?? body.signature ?? '',
      pubkey_hex: body.pubkey_hex,
    };
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/formal-verifications`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(wireBody),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('formal.record', payload) as unknown as { ok: boolean; proof_hash?: string; event_id?: number; entry_hash?: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface HypothesisRecord {
  id: string;
  statement: string;
  rationale?: string;
  falsifier?: string;
  experiment_kind?: string;
  experiment_hint?: string;
  novelty_status?: string;
  novelty_distance?: number | null;
  score: number;
  status: string;
  source?: string;
  claim_id?: string;
  created_at?: string;
}

export async function fetchHypotheses(sessionId: string): Promise<{ hypotheses: HypothesisRecord[] } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/hypotheses`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('hypotheses.list', payload) as unknown as { hypotheses: HypothesisRecord[] };
  } catch {
    return null;
  }
}

export async function generateHypotheses(
  sessionId: string,
  body: {
    goal?: string;
    count?: number;
    use_llm?: boolean;
    statement?: string;
    rationale?: string;
    falsifier?: string;
    experiment_kind?: string;
    experiment_hint?: string;
  },
): Promise<ManuscriptResult<{ hypotheses: HypothesisRecord[]; llm?: Record<string, unknown>; deduplicated?: number; message?: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/hypotheses`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('hypotheses.generate', payload) as unknown as { hypotheses: HypothesisRecord[]; llm?: Record<string, unknown>; deduplicated?: number; message?: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function runHypothesisTournament(
  sessionId: string,
): Promise<ManuscriptResult<{ hypotheses: HypothesisRecord[]; rounds?: number }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/hypotheses/tournament`,
      { method: 'POST', cache: 'no-store', headers: authHeaders({ 'Content-Type': 'application/json' }), body: JSON.stringify({}) },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('hypotheses.tournament', payload) as unknown as { hypotheses: HypothesisRecord[]; rounds?: number } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function setHypothesisStatus(
  sessionId: string,
  id: string,
  status: string,
): Promise<ManuscriptResult<{ ok: boolean; id: string; status: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/hypotheses/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ status }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('hypotheses.status', payload) as unknown as { ok: boolean; id: string; status: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function collapseHypothesis(
  sessionId: string,
  id: string,
  body: { plan_id?: string; claim_id?: string },
): Promise<ManuscriptResult<{ ok: boolean; hypothesis?: HypothesisRecord; claim?: Record<string, unknown> }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/hypotheses/${encodeURIComponent(id)}/collapse`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('hypotheses.collapse', payload) as unknown as { ok: boolean; hypothesis?: HypothesisRecord; claim?: Record<string, unknown> } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ExperimentPlanRecord {
  id: string;
  hypothesis_id?: string;
  statement: string;
  method: string;
  observable: string;
  acceptance_metric: string;
  tolerance: number;
  stop_rule: string;
  budget_usd: number;
  status: string;
  risk?: string;
  job_id?: string;
  spec?: string;
  result?: string;
  created_at?: string;
}

export async function fetchPlans(sessionId: string): Promise<{ plans: ExperimentPlanRecord[] } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/plans`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('plans.list', payload) as unknown as { plans: ExperimentPlanRecord[] };
  } catch {
    return null;
  }
}

export async function createPlan(
  sessionId: string,
  body: {
    hypothesis_id?: string;
    statement?: string;
    method?: string;
    observable: string;
    acceptance_metric: string;
    tolerance: number;
    stop_rule: string;
    budget_usd?: number;
    spec?: Record<string, unknown>;
    acknowledge_prior_negative?: boolean;
  },
): Promise<ManuscriptResult<{ plan: ExperimentPlanRecord }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/plans`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('plans.create', payload) as unknown as { plan: ExperimentPlanRecord } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function setPlanStatus(
  sessionId: string,
  id: string,
  status: 'approved' | 'rejected' | 'proposed',
): Promise<ManuscriptResult<{ ok: boolean; id: string; status: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/plans/${encodeURIComponent(id)}`,
      {
        method: 'PATCH',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ status }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('plans.status', payload) as unknown as { ok: boolean; id: string; status: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function executePlan(
  sessionId: string,
  id: string,
): Promise<ManuscriptResult<{ plan?: ExperimentPlanRecord; job_id?: string; status: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/plans/${encodeURIComponent(id)}/execute`,
      { method: 'POST', cache: 'no-store', headers: authHeaders({ 'Content-Type': 'application/json' }), body: JSON.stringify({}) },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('plans.execute', payload) as unknown as { plan?: ExperimentPlanRecord; job_id?: string; status: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ResearchGraphPayload {
  session_id: string;
  nodes?: Array<Record<string, unknown>>;
  edges?: Array<Record<string, unknown>>;
  summary?: Record<string, unknown>;
  counts?: Record<string, number>;
}

export async function fetchResearchGraph(sessionId: string): Promise<ResearchGraphPayload | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/research-graph`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('research_graph.detail', payload) as unknown as ResearchGraphPayload;
  } catch {
    return null;
  }
}

export interface LabKnowledgeEntry {
  id: string;
  kind: string;
  title: string;
  statement: string;
  session_id?: string;
  created_at?: string;
}

export async function fetchLabKnowledge(
  sessionId: string,
  query?: string,
): Promise<{ tenant_id: string; entries: LabKnowledgeEntry[] } | null> {
  try {
    const qs = query ? `?q=${encodeURIComponent(query)}` : '';
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/lab-knowledge${qs}`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('lab_knowledge.list', payload) as unknown as { tenant_id: string; entries: LabKnowledgeEntry[] };
  } catch {
    return null;
  }
}

export async function createLabKnowledge(
  sessionId: string,
  body: { kind: string; title: string; statement: string; evidence?: unknown },
): Promise<{ ok: true; entry: LabKnowledgeEntry } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/lab-knowledge`, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab_knowledge.create', payload) as { entry: LabKnowledgeEntry };
    return { ok: true, entry: checked.entry };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function retractLabKnowledge(
  sessionId: string,
  entryId: string,
): Promise<{ ok: true; entry: LabKnowledgeEntry } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/lab-knowledge/${encodeURIComponent(entryId)}`, {
      method: 'DELETE', cache: 'no-store', headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab_knowledge.retract', payload) as { entry: LabKnowledgeEntry };
    return { ok: true, entry: checked.entry };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface AutonomyPolicyRecord {
  stages: Record<string, string>;
  max_act_budget_usd: number;
  agentic_enabled?: boolean;
  agentic_locked: boolean;
  tool_permissions?: Record<string, string>;
  updated_at?: string;
}

export async function fetchAutonomyPolicy(
  sessionId: string,
): Promise<{ session_id?: string; policy: AutonomyPolicyRecord; source?: string } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/autonomy`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('autonomy.policy', payload) as unknown as { session_id?: string; policy: AutonomyPolicyRecord; source?: string };
  } catch {
    return null;
  }
}

export async function updateAutonomyPolicy(
  sessionId: string,
  body: {
    stages?: Record<string, string>;
    max_act_budget_usd?: number;
    agentic_enabled?: boolean;
    agentic_locked?: boolean;
    tool_permissions?: Record<string, string>;
  },
): Promise<ManuscriptResult<{ policy: AutonomyPolicyRecord; source?: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/autonomy`,
      {
        method: 'PUT',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('autonomy.policy', payload) as unknown as { policy: AutonomyPolicyRecord; source?: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function haltAutonomy(
  sessionId: string,
  reason: string,
): Promise<ManuscriptResult<{ policy: AutonomyPolicyRecord; cancelled_jobs?: number; paused_loops?: number }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/autonomy/halt`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ reason }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('autonomy.halt', payload) as unknown as { policy: AutonomyPolicyRecord; cancelled_jobs?: number; paused_loops?: number } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface AutonomyHistoryEntry {
  event_id: number;
  event_type: string;
  timestamp: string;
  rollbackable?: boolean;
  payload?: Record<string, unknown>;
}

export async function fetchAutonomyHistory(
  sessionId: string,
): Promise<{ session_id: string; entries: AutonomyHistoryEntry[] } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/autonomy/history`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const raw = contract('autonomy.history', payload) as unknown as {
      session_id: string;
      entries: Array<Record<string, unknown>>;
    };
    const entries: AutonomyHistoryEntry[] = (raw.entries ?? []).map((item) => {
      const eventId = Number(item.event_id ?? item.id ?? 0);
      const eventType = String(item.event_type ?? '');
      const rollbackable =
        typeof item.rollbackable === 'boolean'
          ? item.rollbackable
          : eventType === 'autonomy_policy_updated' || eventType === 'autonomy_halted';
      return {
        event_id: eventId,
        event_type: eventType,
        timestamp: String(item.timestamp ?? ''),
        rollbackable,
        payload:
          item.payload && typeof item.payload === 'object'
            ? (item.payload as Record<string, unknown>)
            : undefined,
      };
    });
    return { session_id: raw.session_id, entries };
  } catch {
    return null;
  }
}

export async function rollbackAutonomyPolicy(
  sessionId: string,
  eventId: number,
): Promise<ManuscriptResult<{ policy: AutonomyPolicyRecord; source_event_id?: number }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/autonomy/rollback`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({ event_id: eventId }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('autonomy.rollback', payload) as unknown as { policy: AutonomyPolicyRecord; source_event_id?: number } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export interface ActionReceipt {
  id: string;
  event_type: string;
  timestamp: string;
  summary?: string;
  undoable: boolean;
  reason?: string;
  undo_hint?: string;
}

export async function fetchSessionReceipts(
  sessionId: string,
): Promise<{ session_id: string; receipts: ActionReceipt[] } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/receipts`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const raw = contract('receipts.list', payload) as unknown as {
      session_id: string;
      receipts: Array<Record<string, unknown>>;
    };
    const receipts: ActionReceipt[] = (raw.receipts ?? []).map((item) => ({
      id: String(item.id ?? ''),
      event_type: String(item.event_type ?? ''),
      timestamp: String(item.timestamp ?? ''),
      summary: typeof item.summary === 'string' && item.summary ? item.summary : undefined,
      undoable: Boolean(item.undoable),
      reason: typeof item.reason === 'string' && item.reason ? item.reason : undefined,
      undo_hint:
        typeof item.undo_hint === 'string' && item.undo_hint
          ? item.undo_hint
          : typeof item.reason === 'string' && item.reason
            ? item.reason
            : undefined,
    }));
    return { session_id: raw.session_id, receipts };
  } catch {
    return null;
  }
}

export async function undoSessionReceipt(
  sessionId: string,
  receiptId: string,
): Promise<ManuscriptResult<{ ok: boolean; target_id: string; action: string }>> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/receipts/${encodeURIComponent(receiptId)}/undo`,
      { method: 'POST', cache: 'no-store', headers: authHeaders({ 'Content-Type': 'application/json' }), body: JSON.stringify({}) },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('receipts.undo', payload) as unknown as { ok: boolean; target_id: string; action: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function fetchScienceTelemetry(): Promise<Record<string, unknown> | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/ops/science`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('ops.science', payload) as unknown as Record<string, unknown>;
  } catch {
    return null;
  }
}

export async function fetchTenantAgenticDefault(
  tenantId: string,
): Promise<{ tenant_id: string; enabled: boolean | null; source: string } | null> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/tenants/agentic-default?tenant_id=${encodeURIComponent(tenantId)}`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return null;
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    return contract('tenants.agentic_default', payload) as unknown as { tenant_id: string; enabled: boolean | null; source: string };
  } catch {
    return null;
  }
}

export async function setTenantAgenticDefault(
  tenantId: string,
  enabled: boolean,
): Promise<ManuscriptResult<{ tenant_id: string; enabled: boolean; source: string }>> {
  try {
    const res = await apiFetch(`${API_BASE}/api/tenants/agentic-default`, {
      method: 'PUT',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ tenant_id: tenantId, enabled }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return manuscriptFailure(res, payload);
    return { ok: true, data: contract('tenants.agentic_default', payload) as unknown as { tenant_id: string; enabled: boolean; source: string } };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 280), status: 0 };
  }
}

export async function retractMemory(
  sessionId: string,
  memoryId: string,
  reason = 'retracted from console',
): Promise<{ ok: boolean; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/memory/retract`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId, memory_id: memoryId, reason }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return { ok: false, error: typeof payload.message === 'string' ? payload.message : `retract failed (${res.status})` };
    }
    contract('memory.retract', payload);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 200) };
  }
}

export async function settleSessionLoops(
  sessionId: string,
): Promise<{ ok: true; settled: string[] } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/loops/settle`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders(),
      },
    );
    const text = await res.text().catch(() => '');
    let payload: Record<string, unknown> = {};
    try {
      payload = text ? (JSON.parse(text) as Record<string, unknown>) : {};
    } catch {
      payload = {};
    }
    if (!res.ok) {
      const msg =
        typeof payload.message === 'string' && payload.message
          ? payload.message
          : typeof payload.error === 'string' && payload.error
            ? payload.error
            : text.trim() || `settle failed (${res.status})`;
      return { ok: false, error: msg };
    }
    const checked = contract('loops.settle', payload) as { settled: string[]; session_id: string };
    return { ok: true, settled: Array.isArray(checked.settled) ? checked.settled : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err).slice(0, 200) };
  }
}

// ---------------------------------------------------------------------------
// M1–M4 & Q4 Typed API Clients (modeled in responseContract.ts & OpenAPI)
// ---------------------------------------------------------------------------

export interface QecRunRecord {
  run_id: string;
  session_id?: string;
  campaign_id?: string;
  kind?: string;
  code_name?: string;
  code_canonical_hash: string;
  code_family: string;
  n: number;
  k: number;
  d_proved: number;
  d_kind?: string;
  d_circ?: number;
  schedule_id: string;
  noise_model: string;
  decoder: string;
  p_physical: number;
  rounds: number;
  basis: string;
  seeds: number[];
  shots: number;
  errors: number;
  logical_error_rate: number;
  ci_low: number;
  ci_high: number;
  ci_level: number;
  runtime_s?: number;
  artifact_manifest_hash?: string;
  execution_status: string;
  measurement_status: string;
  scientific_outcome: string;
  claimable?: boolean;
  claim_policy_version?: string;
  evidence_class?: string;
  limitations?: string;
  quarantine?: string;
  notes?: string;
  experiment_key: string;
  created_at?: string;
}

export interface HaveWeTriedResult {
  experiment_key: string;
  exact_matches?: QecRunRecord[];
  near_matches?: Array<{ run: QecRunRecord; diff_fields: string[] }>;
  text_matches?: QecRunRecord[];
}

export interface QecNotebookEntry {
  entry_id: string;
  campaign_id: string;
  session_id?: string;
  entry_type: 'decision' | 'observation' | 'question' | 'lesson-candidate' | string;
  author: string;
  body: string;
  evidence_run_ids?: string[];
  created_at?: string;
}

export interface LabClaimRecord {
  claim_id: string;
  session_id?: string;
  campaign_id?: string;
  subject: string;
  predicate: string;
  conditions: Record<string, unknown>;
  value?: number;
  has_value?: boolean;
  ci_low?: number;
  ci_high?: number;
  has_ci?: boolean;
  shots?: number;
  polarity: string;
  evidence_run_ids: string[];
  lineage_hash: string;
  corroboration_count: number;
  provenance_tier?: string;
  author?: string;
  status: string;
  valid_from: string;
  valid_to?: string;
  recorded_at: string;
  superseded_by?: string;
  retract_reason?: string;
}

export interface LabDisputeRecord {
  dispute_id: string;
  session_id?: string;
  campaign_id?: string;
  claim_a_id: string;
  claim_b_id: string;
  subject: string;
  predicate: string;
  reason: string;
  discriminating_spec?: Record<string, unknown>;
  status: string;
  resolution?: string;
  winning_claim_id?: string;
  resolved_by?: string;
  created_at: string;
  resolved_at?: string;
}

export interface BlackboardEnvelopeRecord {
  message_id: string;
  session_id?: string;
  campaign_id?: string;
  type: string;
  author: string;
  author_role?: string;
  target_id?: string;
  reason?: string;
  evidence_artifact_ids?: string[];
  blinded_first_pass?: boolean;
  trace_id?: string;
  body?: Record<string, unknown>;
  created_at: string;
}

export interface LabTaskRecord {
  task_id: string;
  campaign_id?: string;
  session_id?: string;
  task_type: string;
  payload: Record<string, unknown>;
  result?: Record<string, unknown>;
  status: string;
  lease_owner?: string;
  lease_expires_at?: string;
  attempt_count: number;
  max_attempts: number;
  priority: number;
  created_at: string;
}

export async function fetchQecRuns(params: {
  session_id?: string;
  campaign_id?: string;
  code_family?: string;
  q?: string;
  limit?: number;
} = {}): Promise<QecRunRecord[]> {
  try {
    const qs = new URLSearchParams();
    if (params.session_id) qs.set('session_id', params.session_id);
    if (params.campaign_id) qs.set('campaign_id', params.campaign_id);
    if (params.code_family) qs.set('code_family', params.code_family);
    if (params.q) qs.set('q', params.q);
    if (params.limit) qs.set('limit', String(params.limit));
    const qstr = qs.toString();
    const url = qstr ? `${API_BASE}/api/qec/runs?${qstr}` : `${API_BASE}/api/qec/runs`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('qec.runs.list', payload) as { runs: QecRunRecord[] };
    return Array.isArray(checked.runs) ? checked.runs : [];
  } catch {
    return [];
  }
}

export async function recordQecRun(
  rec: Partial<QecRunRecord>,
): Promise<{ ok: true; run: QecRunRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/runs`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(rec),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.run.record', payload) as { run: QecRunRecord };
    return { ok: true, run: checked.run };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface QecProofVerification {
  ok: boolean;
  run_id: string;
  proof_verified: boolean;
  status: string;
  proof_sha256: string | null;
  trimmed_proof_sha256?: string | null;
  cnf_sha256?: string | null;
  solver?: string | null;
  checker?: string | null;
  error?: string;
  limitations?: string;
  audit_record_id?: string;
  audit_record_hash?: string;
  audit_event_id?: number;
}

export async function verifyQecRunProof(
  runId: string,
  bundle: Record<string, unknown>,
  timeoutS = 30,
): Promise<{ ok: true; data: QecProofVerification } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/runs/${encodeURIComponent(runId)}/verify-proof`, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ bundle, timeout_s: timeoutS }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    return { ok: true, data: contract('qec.run.verify_proof', payload) as unknown as QecProofVerification };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface QecBenchmarkCard {
  schema: string;
  run_id: string;
  session_id: string;
  kind: string;
  code_name?: string;
  code_family?: string;
  code_canonical_hash?: string;
  n: number;
  k: number;
  d: number;
  d_proved: number;
  d_kind: string;
  d_circ?: number;
  noise_model?: string;
  decoder?: string;
  rounds?: number;
  shots: number;
  errors: number;
  ler: number | null;
  ci_low: number | null;
  ci_high: number | null;
  ci_level?: number;
  claimable: boolean;
  claim_policy_version: string;
  evidence_class: string;
  limitations: string;
  provenance_tier?: string;
  quarantine?: string;
  generated_at: string;
  card_sha256: string;
  signed: boolean;
  signature_algorithm?: string;
  signature_domain?: string;
  signer_pubkey_hex?: string;
  signature_hex?: string;
  signature_note?: string;
  proof_status?: string;
  proof_verified?: boolean;
  proof_sha256?: string | null;
  proof_obligation_sha256?: string | null;
  ledger_receipt?: string | null;
  result_receipt?: Record<string, unknown> | null;
  result_sha256?: string | null;
  [key: string]: unknown;
}

export async function fetchQecRunCard(
  runId: string,
): Promise<{ ok: true; card: QecBenchmarkCard } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/runs/${encodeURIComponent(runId)}/card`, {
      method: 'POST', cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({}),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.run.card', payload) as { ok: boolean; card: QecBenchmarkCard };
    return { ok: true, card: checked.card };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface QecProofToolsStatus {
  ok: boolean;
  schema?: string;
  solver_available: boolean;
  checker_available: boolean;
  proof_verification_available: boolean;
  solver?: string | null;
  checker?: string | null;
  status?: string;
  required?: string[];
  missing?: string[];
  remediation?: string;
  error?: string;
}

export async function fetchQecProofTools(
  sessionId?: string,
): Promise<{ ok: true; data: QecProofToolsStatus } | { ok: false; error: string }> {
  try {
    const qs = sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : '';
    const res = await apiFetch(`${API_BASE}/api/qec/runs/proof-tools${qs}`, {
      method: 'GET', cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    return { ok: true, data: contract('qec.proof_tools', payload) as unknown as QecProofToolsStatus };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function checkHaveWeTried(query: {
  session_id?: string;
  campaign_id?: string;
  code_canonical_hash: string;
  schedule_id: string;
  noise_model: string;
  decoder: string;
  p_physical: number;
  rounds: number;
  basis?: string;
  text_query?: string;
}): Promise<{ ok: true; result: HaveWeTriedResult } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/have-we-tried`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(query),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.have_we_tried', payload) as { result: HaveWeTriedResult };
    return { ok: true, result: checked.result };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchQecNotebook(
  campaignId: string,
  limit = 100,
  sessionId?: string,
): Promise<QecNotebookEntry[]> {
  try {
    const qs = new URLSearchParams();
    qs.set('campaign_id', campaignId);
    qs.set('limit', String(limit));
    if (sessionId) qs.set('session_id', sessionId);
    const res = await apiFetch(
      `${API_BASE}/api/qec/notebook?${qs.toString()}`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('qec.notebook.list', payload) as { entries: QecNotebookEntry[] };
    return Array.isArray(checked.entries) ? checked.entries : [];
  } catch {
    return [];
  }
}

export async function appendQecNotebook(entry: {
  campaign_id: string;
  session_id?: string;
  entry_type: string;
  author: string;
  body: string;
  evidence_run_ids?: string[];
}): Promise<{ ok: true; entry: QecNotebookEntry } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/notebook`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(entry),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.notebook.append', payload) as { entry: QecNotebookEntry };
    return { ok: true, entry: checked.entry };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface QecReportParsedClaim {
  line: number;
  kind: string;
  field: string;
  value: unknown;
  raw: string;
  run_id: string;
  verified: boolean;
  reason?: string;
}

export interface QecReportLintSuggestion {
  line: number;
  text: string;
  suggested: string;
}

export async function lintQecReport(reportMarkdown: string, sessionId?: string): Promise<{
  ok: boolean;
  claims_checked: number;
  violation_count: number;
  violations: Array<{ line: number; reason: string; text: string }>;
  warnings: string[];
  ignored_numeric_lines: number;
  parsed_claims: QecReportParsedClaim[];
  suggestions: QecReportLintSuggestion[];
  error?: string;
}> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/report-lint`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({
        report_markdown: reportMarkdown,
        ...(sessionId ? { session_id: sessionId } : {}),
      }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      return { ok: false, claims_checked: 0, violation_count: 0, violations: [], warnings: [], ignored_numeric_lines: 0, parsed_claims: [], suggestions: [], error: String(payload.message ?? `HTTP ${res.status}`) };
    }
    const checked = contract('qec.report_lint', payload) as {
      ok: boolean;
      claims_checked: number;
      violation_count: number;
      violations?: Array<{ line: number; reason: string; text: string }>;
      warnings?: string[];
      ignored_numeric_lines?: number;
      parsed_claims?: QecReportParsedClaim[];
      suggestions?: QecReportLintSuggestion[];
    };
    return {
      ok: checked.ok,
      claims_checked: checked.claims_checked,
      violation_count: checked.violation_count,
      violations: Array.isArray(checked.violations) ? checked.violations : [],
      parsed_claims: Array.isArray(checked.parsed_claims) ? checked.parsed_claims : [],
      suggestions: Array.isArray(checked.suggestions) ? checked.suggestions : [],
      warnings: Array.isArray(checked.warnings) ? checked.warnings.map(String) : [],
      ignored_numeric_lines: typeof checked.ignored_numeric_lines === 'number' ? checked.ignored_numeric_lines : 0,
    };
  } catch (err) {
    return { ok: false, claims_checked: 0, violation_count: 0, violations: [], warnings: [], ignored_numeric_lines: 0, parsed_claims: [], suggestions: [], error: String(err instanceof Error ? err.message : err) };
  }
}

export async function setLabClaimStatus(
  claimId: string,
  status: 'accepted' | 'reproduced' | 'contested' | 'superseded' | 'retracted',
  options: { reason?: string; supersededBy?: string; actor?: string } = {},
): Promise<{ ok: true; claim: LabClaimRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/claims/${encodeURIComponent(claimId)}/status`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({
        status,
        ...(options.reason ? { reason: options.reason } : {}),
        ...(options.supersededBy ? { superseded_by: options.supersededBy } : {}),
        ...(options.actor ? { actor: options.actor } : {}),
      }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.claims.status', payload) as { claim: LabClaimRecord };
    return { ok: true, claim: checked.claim };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function fetchLabClaims(params: {
  session_id?: string;
  campaign_id?: string;
  include_historical?: boolean;
  include_proposed?: boolean;
} = {}): Promise<LabClaimRecord[]> {
  try {
    const qs = new URLSearchParams();
    if (params.session_id) qs.set('session_id', params.session_id);
    if (params.campaign_id) qs.set('campaign_id', params.campaign_id);
    if (params.include_historical) qs.set('include_historical', '1');
    if (params.include_proposed) qs.set('include_proposed', '1');
    const qstr = qs.toString();
    const url = qstr ? `${API_BASE}/api/qec/claims?${qstr}` : `${API_BASE}/api/qec/claims`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('qec.claims.list', payload) as { claims: LabClaimRecord[] };
    return Array.isArray(checked.claims) ? checked.claims : [];
  } catch {
    return [];
  }
}

export async function recordLabClaim(
  claim: Partial<LabClaimRecord>,
): Promise<{ ok: true; result: { claim: LabClaimRecord; relation: string; dispute?: LabDisputeRecord; related_claim_id?: string } } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/claims`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(claim),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.claims.record', payload) as {
      result: { claim: LabClaimRecord; relation: string; dispute?: LabDisputeRecord; related_claim_id?: string };
    };
    return { ok: true, result: checked.result };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchLabDisputes(params: {
  session_id?: string;
  campaign_id?: string;
  status?: string;
} = {}): Promise<LabDisputeRecord[]> {
  try {
    const qs = new URLSearchParams();
    if (params.session_id) qs.set('session_id', params.session_id);
    if (params.campaign_id) qs.set('campaign_id', params.campaign_id);
    if (params.status) qs.set('status', params.status);
    const qstr = qs.toString();
    const url = qstr ? `${API_BASE}/api/qec/disputes?${qstr}` : `${API_BASE}/api/qec/disputes`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('qec.disputes.list', payload) as { disputes: LabDisputeRecord[] };
    return Array.isArray(checked.disputes) ? checked.disputes : [];
  } catch {
    return [];
  }
}

export async function resolveLabDispute(
  disputeId: string,
  body: { session_id?: string; resolution: string; winning_claim_id: string; resolved_by: string },
): Promise<{ ok: boolean; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/disputes/${encodeURIComponent(disputeId)}`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    contract('qec.disputes.resolve', payload);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchLabBoard(params: {
  session_id?: string;
  campaign_id?: string;
  type?: string;
  limit?: number;
} = {}): Promise<BlackboardEnvelopeRecord[]> {
  try {
    const qs = new URLSearchParams();
    if (params.session_id) qs.set('session_id', params.session_id);
    if (params.campaign_id) qs.set('campaign_id', params.campaign_id);
    if (params.type) qs.set('type', params.type);
    if (params.limit) qs.set('limit', String(params.limit));
    const qstr = qs.toString();
    const url = qstr ? `${API_BASE}/api/lab/board?${qstr}` : `${API_BASE}/api/lab/board`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('lab.board.list', payload) as { messages: BlackboardEnvelopeRecord[] };
    return Array.isArray(checked.messages) ? checked.messages : [];
  } catch {
    return [];
  }
}

export async function postLabBoardMessage(
  env: Partial<BlackboardEnvelopeRecord>,
): Promise<{ ok: true; message: BlackboardEnvelopeRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab/board`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(env),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab.board.post', payload) as { message: BlackboardEnvelopeRecord };
    return { ok: true, message: checked.message };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface LabWorkerHealthRecord {
  ok?: boolean;
  running?: boolean;
  registered_types?: string[];
  queued_tasks?: number;
  queued_by_type?: Record<string, number>;
  unsupported_queued?: number;
  oldest_queued_age_s?: number;
  worker?: Record<string, unknown>;
}

export async function fetchLabWorkerHealth(): Promise<LabWorkerHealthRecord | null> {
  try {
    const res = await apiFetch(`${API_BASE}/api/ops/lab-worker`, {
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return null;
    const data = contract('ops.lab_worker', await res.json()) as LabWorkerHealthRecord;
    return data && typeof data === 'object' ? data : null;
  } catch {
    return null;
  }
}

export async function fetchLabTasks(params: {
  session_id?: string;
  campaign_id?: string;
  status?: string;
  limit?: number;
} = {}): Promise<LabTaskRecord[]> {
  try {
    const qs = new URLSearchParams();
    if (params.session_id) qs.set('session_id', params.session_id);
    if (params.campaign_id) qs.set('campaign_id', params.campaign_id);
    if (params.status) qs.set('status', params.status);
    if (params.limit) qs.set('limit', String(params.limit));
    const qstr = qs.toString();
    const url = qstr ? `${API_BASE}/api/lab/tasks?${qstr}` : `${API_BASE}/api/lab/tasks`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('lab.tasks.list', payload) as { tasks: LabTaskRecord[] };
    return Array.isArray(checked.tasks) ? checked.tasks : [];
  } catch {
    return [];
  }
}

export async function enqueueLabTask(task: {
  campaign_id?: string;
  session_id?: string;
  task_type: string;
  payload?: Record<string, unknown>;
  priority?: number;
}): Promise<{ ok: true; task: LabTaskRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab/tasks`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(task),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab.tasks.enqueue', payload) as { task: LabTaskRecord };
    return { ok: true, task: checked.task };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function leaseLabTask(body: {
  session_id?: string;
  action: 'lease' | 'heartbeat' | 'complete';
  owner: string;
  task_id?: string;
  task_types?: string[];
  lease_seconds?: number;
  status?: string;
  result?: Record<string, unknown>;
}): Promise<{ ok: boolean; task?: LabTaskRecord | null; error?: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab/tasks/lease`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab.tasks.lease', payload) as { ok: boolean; task?: LabTaskRecord | null };
    return { ok: true, task: checked.task ?? null };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function runLabCycle(body: {
  session_id: string;
  campaign_id?: string;
  max_runs?: number;
  proposals: Array<Record<string, unknown>>;
}): Promise<{ ok: true; report: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/lab/cycle`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('lab.cycle', payload) as { report: Record<string, unknown> };
    return { ok: true, report: checked.report };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function runContextRestartDrill(
  sessionId: string,
  steps = 10,
): Promise<{ ok: true; report: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/context/restart-drill`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId, steps }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('context.restart_drill', payload) as { report: Record<string, unknown> };
    return { ok: true, report: checked.report };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function reconcileMemoryLessons(
  sessionId?: string,
): Promise<{ ok: true; retired: string[]; promoted: string[] } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/memory/lessons/reconcile`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ session_id: sessionId ?? '' }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('memory.lessons_reconcile', payload) as { retired?: string[]; promoted?: string[] };
    return {
      ok: true,
      retired: Array.isArray(checked.retired) ? checked.retired : [],
      promoted: Array.isArray(checked.promoted) ? checked.promoted : [],
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchSessionDiscoveryClaims(sessionId: string): Promise<Array<Record<string, unknown>>> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-claims`, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    if (!res.ok) return [];
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    const checked = contract('discovery_claims.list', payload) as { claims: Array<Record<string, unknown>> };
    return Array.isArray(checked.claims) ? checked.claims : [];
  } catch {
    return [];
  }
}

export async function createSessionDiscoveryClaim(
  sessionId: string,
  body: Record<string, unknown>,
): Promise<{ ok: true; claim: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-claims`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('discovery_claims.create', payload) as { claim: Record<string, unknown> };
    return { ok: true, claim: checked.claim };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function signSessionDiscoveryClaim(
  sessionId: string,
  claimId: string,
  body: {
    status?: string;
    operator_pubkey_hex?: string;
    operator_signature_hex?: string;
    alg?: string[];
    kid?: string;
    mldsa_pubkey_hex?: string;
    dual_signature?: unknown;
  },
): Promise<{ ok: true; claim: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-claims/${encodeURIComponent(claimId)}/sign`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('discovery_claims.sign', payload) as { claim: Record<string, unknown> };
    return { ok: true, claim: checked.claim };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function reverifySessionDiscoveryClaims(
  sessionId: string,
): Promise<{ ok: true; results: Array<Record<string, unknown>> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/discovery-claims/reverify`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({}),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('discovery_claims.reverify', payload) as { results: Array<Record<string, unknown>> };
    return { ok: true, results: checked.results };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function ingestQecSpool(body: {
  session_id: string;
  run_id: string;
  spool_path: string;
}): Promise<{ ok: true; receipt: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/qec/spool/ingest`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('qec.spool.ingest', payload) as { ok: boolean; receipt?: Record<string, unknown> };
    return { ok: true, receipt: checked.receipt ?? {} };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface MissionStepRecord {
  step_id?: string;
  index?: number;
  kind?: string;
  status?: string;
  summary?: string;
  reason?: string;
  job_id?: string;
  plan_id?: string;
  started_at?: string;
  finished_at?: string;
  ended_at?: string;
  budget_usd?: number;
  error?: string;
  evidence?: Record<string, unknown>;
  blame?: {
    layer?: string;
    action?: string;
    confidence?: number;
    should_mutate_code?: boolean;
    should_retry_identical?: boolean;
  };
  folded_card?: Record<string, unknown>;
}

export interface MissionCheckpointRecord {
  checkpoint_id: string;
  mission_id: string;
  parent_checkpoint_id?: string;
  step_index: number;
  branch_label: string;
  artifact_digest?: string;
  created_at: string;
}

export interface MissionRecord {
  mission_id: string;
  session_id?: string;
  objective: string;
  domain: string;
  status: string;
  novelty_class?: string;
  risk_level?: string;
  checkpoint?: number;
  lease_owner?: string;
  blocker?: string;
  spent_usd?: number | null;
  budget_committed_usd?: number;
  measured_spend_usd?: number | null;
  spend_basis?: string;
  oversight?: {
    approvals_required?: number;
    approvals_granted?: number;
    human_minutes?: number | null;
    measured?: boolean;
    autonomy_mode?: string;
  };
  steps?: MissionStepRecord[];
  checkpoints?: MissionCheckpointRecord[];
  evidence_basis?: string;
  cloned_from?: string;
  resumed_from_checkpoint?: string;
  report?: {
    signed?: boolean;
    verification_status?: string;
    measured_steps?: number;
    evidence_basis?: string;
    success?: string;
    report_sha256?: string;
    signer_pubkey_hex?: string;
  };
}

export async function fetchSessionMissions(sessionId: string): Promise<MissionRecord[]> {
  const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions`, {
    method: 'GET',
    cache: 'no-store',
    headers: authHeaders(),
  });
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    throw new Error(String(body.message ?? body.error ?? `HTTP ${res.status}`));
  }
  const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  const checked = contract('missions.list', payload) as { missions?: MissionRecord[] };
  return Array.isArray(checked.missions) ? checked.missions : [];
}

export async function saveSessionMission(
  sessionId: string,
  mission: Record<string, unknown>,
): Promise<{ ok: true; mission_id: string } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ mission }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('missions.save', payload) as { ok: boolean; mission_id: string };
    return { ok: true, mission_id: checked.mission_id };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function runMissionAction(
  sessionId: string,
  missionId: string,
  action: 'start' | 'pause' | 'resume' | 'stop' | 'complete' | 'run' | 'approve' | 'step' | 'checkpoint' | 'clone' | 'retry',
  body?: Record<string, unknown>,
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions/${encodeURIComponent(missionId)}/${action}`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(body ?? {}),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('missions.action', payload) as Record<string, unknown>;
    return { ok: true, data: checked };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function cloneSessionMission(
  sessionId: string,
  missionId: string,
  options?: { missionId?: string; fromCheckpoint?: string },
): Promise<{ ok: true; mission_id: string; status: string } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions/${encodeURIComponent(missionId)}/clone`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify({
          ...(options?.missionId ? { mission_id: options.missionId } : {}),
          ...(options?.fromCheckpoint ? { from_checkpoint: options.fromCheckpoint } : {}),
        }),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('missions.action', payload) as { mission_id?: string; status?: string };
    return {
      ok: true,
      mission_id: String(checked.mission_id ?? ''),
      status: String(checked.status ?? 'draft'),
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface MissionReportBundle {
  mission_id: string;
  status: string;
  report: Record<string, unknown>;
  steps: Record<string, unknown>[];
  checkpoints: Record<string, unknown>[];
}

export async function fetchSessionMissionReport(
  sessionId: string,
  missionId: string,
): Promise<{ ok: true; data: MissionReportBundle } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/missions/${encodeURIComponent(missionId)}/report`,
      { method: 'GET', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('missions.report', payload) as unknown as MissionReportBundle;
    return { ok: true, data: checked };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface ResearchCapabilityRecord {
  id: string;
  name: string;
  phase: string;
  status: string;
  description: string;
}

export async function fetchResearchCatalog(): Promise<{
  go: ResearchCapabilityRecord[];
  python: string[];
}> {
  const res = await apiFetch(`${API_BASE}/api/research/capabilities`, {
    method: 'GET',
    cache: 'no-store',
    headers: authHeaders(),
  });
  if (!res.ok) {
    const body = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    throw new Error(String(body.message ?? body.error ?? `HTTP ${res.status}`));
  }
  const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
  const checked = contract('research.capabilities', payload) as {
    go?: ResearchCapabilityRecord[];
    python?: string[];
  };
  return {
    go: Array.isArray(checked.go) ? checked.go : [],
    python: Array.isArray(checked.python) ? checked.python : [],
  };
}

export async function runResearchOperation(
  kind: string,
  payloadBody: Record<string, unknown>,
  options?: { sealReceipt?: boolean; sessionId?: string; requestId?: string },
): Promise<{ ok: true; data: Record<string, unknown> } | { ok: false; error: string }> {
  try {
    const body: Record<string, unknown> = { kind, payload: payloadBody };
    if (options?.sealReceipt) {
      body.seal_receipt = true;
      body.session_id = options.sessionId;
      body.request_id = options.requestId;
    }
    const res = await apiFetch(`${API_BASE}/api/research/run`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('research.run', payload) as Record<string, unknown>;
    return { ok: true, data: checked };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface LacunaSearchRecord {
  id?: string;
  title?: string;
  summary?: string;
  url?: string;
  kind?: string;
  year?: number;
  authors?: string;
}

export async function searchLacuna(
  query: string,
  searchType = 'papers',
  limit = 5,
): Promise<{ ok: true; results: LacunaSearchRecord[]; source: string } | { ok: false; error: string; airGapped?: boolean }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/research/lacuna`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ query, search_type: searchType, limit }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) {
      const msg = String(payload.message ?? payload.error ?? `HTTP ${res.status}`);
      return { ok: false, error: msg, airGapped: res.status === 403 && /blocked by the sovereign air-gap/i.test(msg) };
    }
    const checked = contract('research.lacuna', payload) as { results?: LacunaSearchRecord[]; source?: string };
    return {
      ok: true,
      results: Array.isArray(checked.results) ? checked.results : [],
      source: checked.source || 'lacuna',
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface BibliographyEntry {
  id: string;
  title: string;
  authors?: string;
  publication_year?: number;
  year?: string;
  doi?: string;
  url?: string;
  abstract?: string;
  source?: string;
  tags?: string[];
  notes?: string;
  saved_at?: string;
}

export async function fetchSessionBibliography(
  sessionId: string,
): Promise<{ ok: true; entries: BibliographyEntry[] } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/bibliography`,
      { cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bibliography.list', payload) as { entries?: BibliographyEntry[] };
    return { ok: true, entries: Array.isArray(checked.entries) ? checked.entries : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function saveSessionBibliographyEntry(
  sessionId: string,
  entry: Omit<BibliographyEntry, 'saved_at'>,
): Promise<{ ok: true; entry: BibliographyEntry } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/bibliography`,
      {
        method: 'POST',
        cache: 'no-store',
        headers: authHeaders({ 'Content-Type': 'application/json' }),
        body: JSON.stringify(entry),
      },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bibliography.save', payload) as { entry: BibliographyEntry };
    return { ok: true, entry: checked.entry };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function importSessionBibliographyBibtex(
  sessionId: string,
  bibtex: string,
): Promise<{ ok: true; imported: number; entries: BibliographyEntry[] } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/bibliography`, {
      method: 'POST',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify({ bibtex }),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bibliography.save', payload) as Record<string, unknown>;
    const entries = Array.isArray(checked.entries) ? (checked.entries as BibliographyEntry[]) : [];
    return { ok: true, imported: Number(checked.imported ?? 0), entries };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

export async function deleteSessionBibliographyEntry(
  sessionId: string,
  entryId: string,
): Promise<{ ok: true } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(
      `${API_BASE}/api/sessions/${encodeURIComponent(sessionId)}/bibliography?entry_id=${encodeURIComponent(entryId)}`,
      { method: 'DELETE', cache: 'no-store', headers: authHeaders() },
    );
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    contract('bibliography.delete', payload);
    return { ok: true };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export interface BioCASStructureRecord {
  sha256: string;
  tenant_id: string;
  session_id?: string;
  id: string;
  format: string;
  source?: string;
  accession?: string;
  bytes: number;
  compressed_bytes: number;
  stored_at: string;
}

export interface BioConjectureTransitionRecord {
  from: string;
  to: string;
  at: string;
  actor?: string;
  note?: string;
  assay_protocol?: string;
  evidence_hash?: string;
  operator_attestation?: string;
}

export interface BioConjectureRecord {
  id: string;
  tenant_id: string;
  session_id: string;
  bio_align_job_id?: string;
  title: string;
  hypothesis: string;
  query_id?: string;
  target_id?: string;
  tm_score?: number;
  lddt_ca?: number;
  status: 'untested' | 'in_progress' | 'supported_in_vitro' | 'refuted_in_vitro' | 'confirmed_in_vivo';
  claimable: boolean;
  experimental_validation: string;
  biosecurity_screen: string;
  null_result_preserved: boolean;
  created_at: string;
  updated_at: string;
  history: BioConjectureTransitionRecord[];
}

export async function fetchBioStructures(
  sessionId?: string,
): Promise<{ ok: true; structures: BioCASStructureRecord[] } | { ok: false; error: string }> {
  try {
    const url = sessionId
      ? `${API_BASE}/api/bio/structures?session_id=${encodeURIComponent(sessionId)}`
      : `${API_BASE}/api/bio/structures`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.structures.list', payload) as { structures: BioCASStructureRecord[] };
    return { ok: true, structures: Array.isArray(checked.structures) ? checked.structures : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function uploadBioStructure(body: {
  session_id?: string;
  id?: string;
  format?: string;
  source?: string;
  accession?: string;
  data?: string;
  gzip_b64?: string;
}): Promise<{ ok: true; structure: BioCASStructureRecord; deduplicated: boolean } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/bio/structures`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.structures.create', payload) as {
      structure: BioCASStructureRecord;
      deduplicated: boolean;
    };
    return { ok: true, structure: checked.structure, deduplicated: Boolean(checked.deduplicated) };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchBioStructureBySha(
  sha256: string,
  sessionId?: string,
): Promise<{ ok: true; structure: BioCASStructureRecord; data: string } | { ok: false; error: string }> {
  try {
    const base = `${API_BASE}/api/bio/structures/${encodeURIComponent(sha256)}`;
    const url = sessionId ? `${base}?session_id=${encodeURIComponent(sessionId)}` : base;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.structures.get', payload) as {
      structure: BioCASStructureRecord;
      data: string;
    };
    return { ok: true, structure: checked.structure, data: checked.data };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchExternalBioStructure(body: {
  session_id?: string;
  source?: 'rcsb' | 'alphafold';
  accession: string;
  format?: string;
  include_pae?: boolean;
}): Promise<
  | { ok: true; structure: BioCASStructureRecord; data: string; pae_json?: string; resolved_url: string }
  | { ok: false; error: string }
> {
  try {
    const res = await apiFetch(`${API_BASE}/api/bio/fetch`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.fetch', payload) as {
      structure: BioCASStructureRecord;
      data: string;
      pae_json?: string;
      resolved_url?: string;
    };
    return {
      ok: true,
      structure: checked.structure,
      data: checked.data,
      pae_json: checked.pae_json,
      resolved_url: checked.resolved_url ?? '',
    };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchBioConjectures(
  sessionId?: string,
): Promise<{ ok: true; conjectures: BioConjectureRecord[] } | { ok: false; error: string }> {
  try {
    const url = sessionId
      ? `${API_BASE}/api/bio/conjectures?session_id=${encodeURIComponent(sessionId)}`
      : `${API_BASE}/api/bio/conjectures`;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.conjectures.list', payload) as { conjectures: BioConjectureRecord[] };
    return { ok: true, conjectures: Array.isArray(checked.conjectures) ? checked.conjectures : [] };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function fetchBioConjectureById(
  conjectureId: string,
  sessionId?: string,
): Promise<{ ok: true; conjecture: BioConjectureRecord } | { ok: false; error: string }> {
  try {
    const base = `${API_BASE}/api/bio/conjectures/${encodeURIComponent(conjectureId)}`;
    const url = sessionId ? `${base}?session_id=${encodeURIComponent(sessionId)}` : base;
    const res = await apiFetch(url, {
      method: 'GET',
      cache: 'no-store',
      headers: authHeaders(),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.conjectures.item', payload) as { conjecture: BioConjectureRecord };
    return { ok: true, conjecture: checked.conjecture };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function createBioConjecture(body: {
  session_id: string;
  bio_align_job_id?: string;
  title: string;
  hypothesis: string;
  query_id?: string;
  target_id?: string;
  tm_score?: number;
  lddt_ca?: number;
  designed_sequence?: string;
  protocol?: string;
}): Promise<{ ok: true; conjecture: BioConjectureRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/bio/conjectures`, {
      method: 'POST',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.conjectures.item', payload) as { conjecture: BioConjectureRecord };
    return { ok: true, conjecture: checked.conjecture };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}

export async function transitionBioConjecture(
  conjectureId: string,
  body: {
    session_id?: string;
    status: BioConjectureRecord['status'];
    note?: string;
    assay_protocol?: string;
    evidence_hash?: string;
    operator_attestation?: string;
  },
): Promise<{ ok: true; conjecture: BioConjectureRecord } | { ok: false; error: string }> {
  try {
    const res = await apiFetch(`${API_BASE}/api/bio/conjectures/${encodeURIComponent(conjectureId)}`, {
      method: 'PATCH',
      cache: 'no-store',
      headers: authHeaders({ 'Content-Type': 'application/json' }),
      body: JSON.stringify(body),
    });
    const payload = (await res.json().catch(() => ({}))) as Record<string, unknown>;
    if (!res.ok) return { ok: false, error: String(payload.message ?? payload.error ?? `HTTP ${res.status}`) };
    const checked = contract('bio.conjectures.item', payload) as { conjecture: BioConjectureRecord };
    return { ok: true, conjecture: checked.conjecture };
  } catch (err) {
    return { ok: false, error: String(err instanceof Error ? err.message : err) };
  }
}
