/**
 * Typed client for Kubona's Blood Chromosphere & Co-Optical Visual Intelligence Kernel
 * (`kubona-visual`, `kubona-analytics`, `kubona-scene`, `kubona-cinema`, `kubona-ui-web`).
 *
 * All `/api/visual/*`, `/api/search/fuzzy`, `/api/grammar/validate`, `/api/lua/eval`,
 * and `/api/wasm/*` calls are capability-gated behind `probeBloodVisualCapability()` so
 * Go-only Compose stacks emit ZERO 404 console errors.
 */

import { API_BASE, authHeaders } from './api';
import {
  probeBloodVisualCapability,
  resetBloodVisualCapabilityCache,
} from './blood-capability';
import type { BloodShaderControlsManifest } from './webgpu-engine';

export { probeBloodVisualCapability, resetBloodVisualCapabilityCache };

export type KubonaShaderId =
  | 'orbital_density'
  | 'pes_manifold_3d'
  | 'heron_cryostat_156q'
  | 'bb72_tanner_lattice'
  | 'epistemic_orb'
  | 'qec_ler_terrain'
  | 'bioalign_contact'
  | `agent:${string}`;

export type KubonaChartKind =
  | 'energy_benchmark'
  | 'qec_threshold'
  | 'qec_pareto'
  | 'provenance_dag';

export type BloodAudioCueKind =
  | 'verdict_proved'
  | 'verdict_refused'
  | 'convergence_ping'
  | 'syndrome_alert'
  | 'receipt_sealed';

export interface BloodShaderRenderResult {
  blob: Blob;
  evidenceId: string;
  pngSha256: string;
  wgslBytes: number;
  mslBytes: number;
}

export interface BloodCinemaExportResult {
  blob: Blob;
  format: string;
  evidenceId: string;
  payloadSha256: string;
  frames: number;
}

export interface BloodAgentCursor {
  agent_id: string;
  role: string;
  color: string;
  x: number;
  y: number;
  target: string;
  active: boolean;
}

export interface BloodTapeEvent {
  revision: number;
  action: string;
  author: string;
  summary: string;
}

export interface BloodVisualSceneSnapshot {
  ok: boolean;
  evidence_id: string;
  scene: {
    session_id: string;
    revision: number;
    active_shader: string;
    molecule: string;
    bond_distance: number;
    antibonding_mix: number;
    kappa: number;
    focused_residues: number[];
    wire_cut_qubits: number[];
    epistemic_state?: number;
    ghost_shader_id?: string;
    lasso_note?: string;
    agent_cursors?: BloodAgentCursor[];
    tape_events?: BloodTapeEvent[];
  };
}

export interface BloodContrastResult {
  ok: boolean;
  ratio: number;
  aa_normal: boolean;
  aa_large: boolean;
  aaa_normal: boolean;
}

export interface BloodFuzzyResult {
  ok: boolean;
  engine: string;
  query: string;
  results: Array<{
    index: number;
    score: number;
    text: string;
    positions: number[];
  }>;
}

export interface BloodTextDiffResult {
  ok: boolean;
  engine: string;
  added: number;
  removed: number;
  unchanged: number;
  hunks: Array<{
    kind: 'eq' | 'add' | 'del';
    old_line: number;
    new_line: number;
    text: string;
  }>;
}

export interface BloodSyntaxHighlightResult {
  ok: boolean;
  engine: string;
  lang: string;
  lines: Array<Array<{ tone: string; text: string }>>;
}

export interface BloodDagLayoutResult {
  ok: boolean;
  engine: string;
  is_acyclic: boolean;
  scc_count: number;
  shortest_path: string[];
  nodes: Array<{ id: string; layer: number; x: number; y: number }>;
}

export interface BloodTexRenderResult {
  ok: boolean;
  engine: string;
  width: number;
  height: number;
  depth: number;
  item_count: number;
  svg: string;
}

export interface BloodLuaEvalResult {
  ok: boolean;
  engine: string;
  result: string;
  is_number: boolean;
  number_value: number;
  steps_budget: number;
  memory_cap_bytes: number;
}

export interface BloodAgentShaderResult {
  ok: boolean;
  shader_id: string;
  wgsl_bytes: number;
  msl_bytes?: number;
  evidence_id: string;
  png_sha256: string;
  preview_png_b64: string;
}

export interface BloodVisualDiffResult {
  ok: boolean;
  engine: string;
  width: number;
  height: number;
  exact: number;
  within_tolerance: number;
  mismatched: number;
  max_delta: number;
  passed: boolean;
  heatmap_sha256?: string;
  heatmap_png_b64: string;
}

export function hasWebGpuSupport(): boolean {
  return (
    typeof navigator !== 'undefined' &&
    'gpu' in navigator &&
    Boolean((navigator as Navigator & { gpu?: unknown }).gpu)
  );
}

export async function fetchBloodShaderWgsl(
  shaderId: KubonaShaderId,
  baseUrl?: string,
): Promise<string> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/shaders/${encodeURIComponent(shaderId)}`);
  if (!res.ok) {
    throw new Error(`Blood shader WGSL unavailable (HTTP ${res.status})`);
  }
  return res.text();
}

export async function renderBloodShaderPng(
  shaderId: KubonaShaderId,
  width = 320,
  height = 200,
  timeS = 0.0,
  baseUrl?: string,
): Promise<BloodShaderRenderResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/render`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ shader_id: shaderId, width, height, time_s: timeS }),
  });
  if (!res.ok) {
    throw new Error(`Blood shader render failed (HTTP ${res.status})`);
  }
  const blob = await res.blob();
  return {
    blob,
    evidenceId: res.headers.get('x-kubona-evidence-id') ?? '',
    pngSha256: res.headers.get('x-kubona-png-sha256') ?? '',
    wgslBytes: Number(res.headers.get('x-kubona-wgsl-bytes') ?? '0'),
    mslBytes: Number(res.headers.get('x-kubona-msl-bytes') ?? '0'),
  };
}

export async function exportBloodJournal16(
  shaderId: KubonaShaderId,
  format: 'png16' | 'tiff16' | 'webp' = 'png16',
  width = 640,
  height = 400,
  baseUrl?: string,
): Promise<{ blob: Blob; format: string; evidenceId: string; sha256: string }> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/export16`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ shader_id: shaderId, format, width, height, time_s: 0.3 }),
  });
  if (!res.ok) {
    throw new Error(`Blood 16-bit journal export failed (HTTP ${res.status})`);
  }
  const blob = await res.blob();
  return {
    blob,
    format,
    evidenceId: res.headers.get('x-kubona-evidence-id') ?? '',
    sha256: res.headers.get('x-kubona-payload-sha256') ?? '',
  };
}

export async function fetchBloodAudioSfx(
  kind: BloodAudioCueKind,
  format: 'wav' | 'flac' = 'wav',
  baseUrl?: string,
): Promise<{ blob: Blob; lufs: string; format: string }> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/audio-sfx`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ cue: kind, kind, format }),
  });
  if (!res.ok) {
    throw new Error(`Blood acoustic SFX failed (HTTP ${res.status})`);
  }
  return {
    blob: await res.blob(),
    lufs: res.headers.get('x-kubona-audio-lufs') ?? '-16.0',
    format,
  };
}

export async function exportBloodCinemaReel(
  params: {
    shaderId: KubonaShaderId;
    format: 'ffv1' | 'png' | 'gif';
    width?: number;
    height?: number;
    fps?: number;
    numFrames?: number;
    startParam?: number;
    endParam?: number;
  },
  bearerToken?: string,
  baseUrl?: string,
): Promise<BloodCinemaExportResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const headers: Record<string, string> = {
    ...authHeaders(),
    'Content-Type': 'application/json',
  };
  if (bearerToken) {
    headers.Authorization = `Bearer ${bearerToken}`;
  }
  const res = await fetch(`${root}/api/visual/cinema/export`, {
    method: 'POST',
    headers,
    body: JSON.stringify({
      shader_id: params.shaderId,
      width: params.width ?? 128,
      height: params.height ?? 96,
      fps: params.fps ?? 24,
      num_frames: params.numFrames ?? 6,
      format: params.format,
      start_param: params.startParam ?? 0.55,
      end_param: params.endParam ?? 1.45,
    }),
  });
  if (!res.ok) {
    throw new Error(`Blood 4D cinema export failed (HTTP ${res.status})`);
  }
  const blob = await res.blob();
  return {
    blob,
    format: res.headers.get('x-kubona-cinema-format') ?? params.format,
    evidenceId: res.headers.get('x-kubona-evidence-id') ?? '',
    payloadSha256: res.headers.get('x-kubona-payload-sha256') ?? '',
    frames: Number(res.headers.get('x-kubona-frames') ?? '0'),
  };
}

export async function fetchBloodShaderControls(
  shaderId: KubonaShaderId,
  baseUrl?: string,
): Promise<BloodShaderControlsManifest> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/shaders/${encodeURIComponent(shaderId)}?target=controls`);
  if (!res.ok) {
    throw new Error(`Blood shader controls unavailable (HTTP ${res.status})`);
  }
  return (await res.json()) as BloodShaderControlsManifest;
}

export async function renderBloodPublicationChart(
  chartKind: KubonaChartKind,
  width = 1040,
  dark = true,
  baseUrl?: string,
): Promise<{ blob: Blob; pngSha256: string; dims: string }> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/chart`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ chart_kind: chartKind, width, dark }),
  });
  if (!res.ok) {
    throw new Error(`Blood chart render failed (HTTP ${res.status})`);
  }
  const blob = await res.blob();
  return {
    blob,
    pngSha256: res.headers.get('x-kubona-png-sha256') ?? '',
    dims: res.headers.get('x-kubona-figure-dims') ?? `${width}`,
  };
}

export async function checkBloodContrast(
  fgHex: string,
  bgHex: string,
  baseUrl?: string,
): Promise<BloodContrastResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/contrast-check`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ fg_hex: fgHex, bg_hex: bgHex }),
  });
  if (!res.ok) throw new Error(`Blood contrast check failed (HTTP ${res.status})`);
  return (await res.json()) as BloodContrastResult;
}

export async function fuzzyRankBlood(
  query: string,
  items: string[],
  limit = 20,
  baseUrl?: string,
): Promise<BloodFuzzyResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/search/fuzzy`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ query, items, limit }),
  });
  if (!res.ok) throw new Error(`Blood fuzzy search failed (HTTP ${res.status})`);
  return (await res.json()) as BloodFuzzyResult;
}

export async function computeBloodTextDiff(
  a: string,
  b: string,
  baseUrl?: string,
): Promise<BloodTextDiffResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/text-diff`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ old_text: a, new_text: b, a, b }),
  });
  if (!res.ok) throw new Error(`Blood text diff failed (HTTP ${res.status})`);
  return (await res.json()) as BloodTextDiffResult;
}

export async function highlightBloodCode(
  lang: string,
  source: string,
  baseUrl?: string,
): Promise<BloodSyntaxHighlightResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/highlight`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ lang, source }),
  });
  if (!res.ok) throw new Error(`Blood syntax highlight failed (HTTP ${res.status})`);
  return (await res.json()) as BloodSyntaxHighlightResult;
}

export async function computeBloodDagLayout(
  nodes: string[],
  edges: Array<{ from: number; to: number }>,
  baseUrl?: string,
): Promise<BloodDagLayoutResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/dag`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ nodes, edges }),
  });
  if (!res.ok) throw new Error(`Blood DAG layout failed (HTTP ${res.status})`);
  return (await res.json()) as BloodDagLayoutResult;
}

export async function renderBloodTexSvg(
  tex: string,
  fontSize = 18,
  dark = true,
  baseUrl?: string,
): Promise<BloodTexRenderResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/tex`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ tex, font_size: fontSize, dark }),
  });
  if (!res.ok) throw new Error(`Blood TeX render failed (HTTP ${res.status})`);
  const parsed = (await res.json()) as BloodTexRenderResult & { items?: number };
  return {
    ...parsed,
    item_count: typeof parsed.item_count === 'number' ? parsed.item_count : Number(parsed.items ?? 0),
  };
}

export function getBloodWasmBaseUrl(): string {
  return API_BASE;
}

export async function evalBloodLuaNotebook(
  code: string,
  fciHa = 0,
  rhfHa = 0,
  baseUrl?: string,
): Promise<BloodLuaEvalResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/lua/eval`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ code, fci_ha: fciHa, rhf_ha: rhfHa }),
  });
  if (!res.ok) throw new Error(`Blood Lua eval refused (HTTP ${res.status})`);
  return (await res.json()) as BloodLuaEvalResult;
}

export async function submitBloodAgentShader(
  name: string,
  wgslSource: string,
  bearerToken?: string,
  baseUrl?: string,
): Promise<BloodAgentShaderResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const headers: Record<string, string> = {
    ...authHeaders(),
    'Content-Type': 'application/json',
  };
  if (bearerToken) headers.Authorization = `Bearer ${bearerToken}`;
  const res = await fetch(`${root}/api/visual/agent-shader`, {
    method: 'POST',
    headers,
    body: JSON.stringify({ shader_id: name, wgsl: wgslSource }),
  });
  if (!res.ok) throw new Error(`Agent WGSL shader validation failed (HTTP ${res.status})`);
  return (await res.json()) as BloodAgentShaderResult;
}

export async function diffBloodVisualPngs(
  shaderA: string,
  shaderB: string,
  baseUrl?: string,
): Promise<BloodVisualDiffResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/diff`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ shader_a: shaderA, shader_b: shaderB, tolerance: 2 }),
  });
  if (!res.ok) throw new Error(`Blood SIMD perceptual diff failed (HTTP ${res.status})`);
  return (await res.json()) as BloodVisualDiffResult;
}

export async function mutateBloodVisualScene(
  payload: Record<string, unknown>,
  bearerToken?: string,
  baseUrl?: string,
): Promise<BloodVisualSceneSnapshot> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const headers: Record<string, string> = {
    ...authHeaders(),
    'Content-Type': 'application/json',
  };
  if (bearerToken) headers.Authorization = `Bearer ${bearerToken}`;
  const res = await fetch(`${root}/api/visual/scene`, {
    method: 'POST',
    headers,
    body: JSON.stringify({
      session_id: 'chromosphere-live',
      action: 'set_params',
      author: 'human-researcher',
      shader_id: 'orbital_density',
      bond_distance: 0.735,
      antibonding_mix: 0.12,
      kappa: 0.18,
      qubit_index: 0,
      residues: [],
      target: '',
      label: '',
      severity: 'info',
      yaw: 0.45,
      pitch: 0.48,
      zoom: 2.8,
      ...payload,
    }),
  });
  if (!res.ok) throw new Error(`Blood visual scene mutation failed (HTTP ${res.status})`);
  return (await res.json()) as BloodVisualSceneSnapshot;
}

export function subscribeBloodVisualScene(
  onScene: (snapshot: BloodVisualSceneSnapshot['scene']) => void,
  baseUrl?: string,
): () => void {
  if (typeof EventSource === 'undefined') return () => {};
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const es = new EventSource(`${root}/api/visual/scene/stream`);
  const handler = (ev: MessageEvent) => {
    try {
      const parsed = JSON.parse(String(ev.data)) as BloodVisualSceneSnapshot['scene'];
      if (parsed && typeof parsed.revision === 'number') {
        onScene(parsed);
      }
    } catch {
      // ignore malformed SSE heartbeat
    }
  };
  es.addEventListener('scene', handler);
  return () => {
    es.removeEventListener('scene', handler);
    es.close();
  };
}

export interface BloodOtelSpan {
  route: string;
  duration_ms: number;
  route_id?: number;
}

export interface BloodOtelTelemetry {
  ok: boolean;
  engine?: string;
  traceparent?: string;
  requests_total?: number;
  p50_ms?: number;
  p95_ms?: number;
  p99_ms?: number;
  hll_unique_sessions?: number;
  recent_spans?: BloodOtelSpan[];
  otel?: {
    service_name?: string;
    w3c_traceparent?: boolean;
    spans_recorded?: number;
  };
  sketches?: {
    requests_observed?: number;
    distinct_paths_hll?: number;
    latency_kll_ms?: { p50?: number; p95?: number; p99?: number };
    health_route_count_min?: number;
  };
}

export async function fetchBloodOtelTelemetry(baseUrl?: string): Promise<BloodOtelTelemetry> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/ops/telemetry`);
  if (!res.ok) throw new Error(`Blood OTel telemetry unavailable (HTTP ${res.status})`);
  const raw = (await res.json()) as BloodOtelTelemetry;
  return {
    ...raw,
    requests_total: raw.requests_total ?? raw.sketches?.requests_observed,
    p50_ms: raw.p50_ms ?? raw.sketches?.latency_kll_ms?.p50,
    p95_ms: raw.p95_ms ?? raw.sketches?.latency_kll_ms?.p95,
    p99_ms: raw.p99_ms ?? raw.sketches?.latency_kll_ms?.p99,
    hll_unique_sessions: raw.hll_unique_sessions ?? raw.sketches?.distinct_paths_hll,
  };
}

export async function fetchBloodVisualScene(baseUrl?: string): Promise<BloodVisualSceneSnapshot> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/scene`);
  if (!res.ok) {
    throw new Error(`Blood visual scene unavailable (HTTP ${res.status})`);
  }
  return (await res.json()) as BloodVisualSceneSnapshot;
}

export interface BloodVisualTelemetry {
  ok: boolean;
  chemistry: {
    has_anchor: boolean;
    molecule: string;
    bond_distance: number;
    fci_exact_energy: number;
    rhf_energy: number;
  };
  heron: {
    device: string;
    two_qubit_error: number;
    ecr_scale: number;
    t1_us: number;
    t2_us: number;
    source: string;
  };
  bb72: {
    n: number;
    k: number;
    hx_rows: number;
    hz_rows: number;
    symplectic_orthogonal_mod2: boolean;
    qec_runs: number;
    min_ler: number | null;
  };
  bioalign: {
    max_tm_score: number | null;
  };
  lut_presets: string[];
}

export async function fetchBloodVisualTelemetry(sessionId = '', baseUrl?: string): Promise<BloodVisualTelemetry> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const qs = sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : '';
  const res = await fetch(`${root}/api/visual/telemetry${qs}`);
  if (!res.ok) throw new Error(`Blood visual telemetry unavailable (HTTP ${res.status})`);
  return (await res.json()) as BloodVisualTelemetry;
}

export interface BloodTimelineKeyframe {
  ok: boolean;
  engine: string;
  frame_ix: number;
  total_frames: number;
  fps: number;
  speed: number;
  time_ns: number;
  time_s: number;
  param_value: number;
}

export async function evalBloodTimelineKeyframe(
  opts: { frame_ix: number; total_frames?: number; fps?: number; speed?: number; start_val?: number; end_val?: number },
  baseUrl?: string,
): Promise<BloodTimelineKeyframe> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/timeline/eval`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(opts),
  });
  if (!res.ok) throw new Error(`Blood timeline eval failed (HTTP ${res.status})`);
  return (await res.json()) as BloodTimelineKeyframe;
}

export async function exportBloodDocumentary(
  opts: { shaderId: KubonaShaderId; lut?: string; frames?: number; width?: number; height?: number },
  baseUrl?: string,
): Promise<BloodCinemaExportResult> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/documentary`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', ...authHeaders() },
    body: JSON.stringify({
      shader_id: opts.shaderId,
      lut: opts.lut ?? 'aces_obsidian',
      frames: opts.frames ?? 6,
      width: opts.width ?? 128,
      height: opts.height ?? 96,
    }),
  });
  if (!res.ok) throw new Error(`Blood 4D documentary export failed (HTTP ${res.status})`);
  const blob = await res.blob();
  return {
    blob,
    format: res.headers.get('x-kubona-cinema-format') ?? 'kbd4_ffv1_wav_documentary',
    evidenceId: res.headers.get('x-kubona-evidence-id') ?? '',
    payloadSha256: res.headers.get('x-kubona-payload-sha256') ?? '',
    frames: Number(res.headers.get('x-kubona-frames') ?? opts.frames ?? 6),
  };
}

export interface BloodTrieSummary {
  ok: boolean;
  engine: string;
  trie_entries: number;
  longest_prefix_match: string;
  events_compact: string;
  events_grouped: string;
  shots_compact: string;
  min_ler_human: string;
}

export async function fetchBloodTrieSummary(query: string, baseUrl?: string): Promise<BloodTrieSummary> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/search/trie-humanize`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ query }),
  });
  if (!res.ok) throw new Error(`Blood trie summary failed (HTTP ${res.status})`);
  return (await res.json()) as BloodTrieSummary;
}
