/**
 * Typed client for Kubona's Phase 6 Blood visual intelligence kernel (`kubona-visual`,
 * `kubona-scene`, `kubona-cinema`).
 *
 * Supports browser WebGPU (`navigator.gpu`) shader loading via `/api/visual/shaders/<id>`
 * with automatic bit-identical CPU PNG fallback (`POST /api/visual/render`), live
 * `bleed`-style MCP scene sync (`GET /api/visual/scene`), and `bloodshot`-style 4D
 * Flight Recorder lossless FFV1/PNG/GIF reel export (`POST /api/visual/cinema/export`).
 */

import { API_BASE, authHeaders } from './api';
import type { BloodShaderControlsManifest } from './webgpu-engine';

export type KubonaShaderId =
  | 'orbital_density'
  | 'pes_manifold_3d'
  | 'epistemic_orb'
  | 'qec_ler_terrain'
  | 'bioalign_contact';

export type KubonaChartKind =
  | 'energy_benchmark'
  | 'qec_threshold'
  | 'qec_pareto'
  | 'provenance_dag';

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
  };
}

const visualCapabilityCache = new Map<string, boolean>();

/**
 * Probe `GET /api/capabilities` (served 200 by both Go `kubonad` and `kubonad-blood`)
 * before requesting `/api/visual/*` so Go-only Compose stacks emit zero 404 console errors.
 */
export async function probeBloodVisualCapability(baseUrl?: string): Promise<boolean> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const cached = visualCapabilityCache.get(root);
  if (cached !== undefined) return cached;
  try {
    const res = await fetch(`${root}/api/capabilities`);
    if (!res.ok) {
      visualCapabilityCache.set(root, false);
      return false;
    }
    const data = (await res.json()) as {
      engine?: string;
      blood_visual?: boolean;
      flags?: { blood_visual?: boolean; blood_native?: boolean };
    };
    const supported = Boolean(
      data?.blood_visual ||
      data?.flags?.blood_visual ||
      data?.engine === 'kubonad-blood',
    );
    visualCapabilityCache.set(root, supported);
    return supported;
  } catch {
    return false;
  }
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

export async function fetchBloodVisualScene(baseUrl?: string): Promise<BloodVisualSceneSnapshot> {
  const root = baseUrl !== undefined ? baseUrl : API_BASE;
  const res = await fetch(`${root}/api/visual/scene`);
  if (!res.ok) {
    throw new Error(`Blood visual scene unavailable (HTTP ${res.status})`);
  }
  return (await res.json()) as BloodVisualSceneSnapshot;
}
