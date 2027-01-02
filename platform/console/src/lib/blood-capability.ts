/**
 * Lightweight Blood Chromosphere capability probe (`GET /api/capabilities`).
 *
 * Kept separate from `blood-visual.ts` so initial-shell components (`StatusStrip`,
 * `CommandPalette`, `SpatialCanvas`) do not pull the full Chromosphere client or
 * WebGPU chunks onto the `/` critical boot path on non-Blood stacks.
 */

import { API_BASE, configureApiBase } from './api';

const visualCapabilityCache = new Map<string, boolean>();

export async function probeBloodVisualCapability(baseUrl?: string): Promise<boolean> {
  if (baseUrl === undefined && process.env.NODE_ENV === 'production' && typeof window !== 'undefined') {
    await configureApiBase();
  }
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
      blood_chromosphere?: boolean;
      flags?: { blood_visual?: boolean; blood_native?: boolean };
    };
    const supported = Boolean(
      data?.blood_visual ||
      data?.blood_chromosphere ||
      data?.flags?.blood_visual ||
      data?.engine === 'kubonad-blood',
    );
    visualCapabilityCache.set(root, supported);
    return supported;
  } catch {
    return false;
  }
}

export function resetBloodVisualCapabilityCache(): void {
  visualCapabilityCache.clear();
}
