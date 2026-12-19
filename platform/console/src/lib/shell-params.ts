import type { ArenaView } from '@/types';

export type DockSurface = 'arena' | 'bio' | 'chemistry' | 'recorder' | 'manifold' | 'fleet' | 'proofs' | 'mesh';
export type ProofsTab = 'manuscripts' | 'tribunal' | 'gallery' | 'circuits' | 'qec' | 'claims' | 'board' | 'research' | 'missions' | 'manifold';
export type MeshTab = 'fleet' | 'mesh' | 'guardrails' | 'models' | 'recorder' | 'labs' | 'settings';
export type SettingsSection = 'models' | 'quantum' | 'dispatch' | 'vault' | 'skills' | 'readiness' | 'appearance';

/**
 * Preview Gallery views. Grouped by evidence class rather than one tab per
 * card, so the gallery stays a readable catalog as widgets are added:
 * receipts (measured claim + per-job rows + QEC), proposal fields, formal
 * proofs, and the two states surfaces that have no production data path yet.
 */
export type GalleryView = 'all' | 'receipts' | 'molecule' | 'circuit' | 'proofs' | 'states' | 'spend';

export const GALLERY_VIEWS: readonly GalleryView[] = [
  'all',
  'receipts',
  'molecule',
  'circuit',
  'proofs',
  'states',
  'spend',
];

export function isGalleryView(value: unknown): value is GalleryView {
  return typeof value === 'string' && (GALLERY_VIEWS as readonly string[]).includes(value);
}

export const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  'models',
  'quantum',
  'dispatch',
  'vault',
  'skills',
  'readiness',
  'appearance',
];

export function isSettingsSection(value: unknown): value is SettingsSection {
  return typeof value === 'string' && (SETTINGS_SECTIONS as readonly string[]).includes(value);
}

export interface ShellParams {
  surface: DockSurface;
  proofsTab: ProofsTab;
  meshTab: MeshTab;
  arenaView: ArenaView;
  galleryView: GalleryView;
}

const SHELL_DEFAULTS: ShellParams = {
  surface: 'arena',
  proofsTab: 'manuscripts',
  meshTab: 'mesh',
  arenaView: 'workbench',
  galleryView: 'all',
};

const VALID_SURFACES: DockSurface[] = ['arena', 'bio', 'chemistry', 'recorder', 'manifold', 'fleet', 'proofs', 'mesh'];
const VALID_PROOFS_TABS: ProofsTab[] = ['manuscripts', 'tribunal', 'gallery', 'circuits', 'qec', 'claims', 'board', 'research', 'missions', 'manifold'];
const VALID_MESH_TABS: MeshTab[] = ['fleet', 'mesh', 'guardrails', 'models', 'recorder', 'labs', 'settings'];
const VALID_ARENA_VIEWS: ArenaView[] = ['workbench', 'orbital', 'proof-dag', 'hardware-qpu'];

export function parseShellParams(search: string): ShellParams {
  const out: ShellParams = { ...SHELL_DEFAULTS };
  try {
    const params = new URLSearchParams(search);
    const surface = params.get('surface');
    if (
      surface === 'qec' ||
      surface === 'claims' ||
      surface === 'board' ||
      surface === 'research' ||
      surface === 'missions'
    ) {
      out.surface = 'proofs';
      out.proofsTab = surface;
      return out;
    }
    if (surface !== null && (VALID_SURFACES as string[]).includes(surface)) {
      out.surface = surface as DockSurface;
    }
    if (surface === 'fleet') {
      // G-01: Fleet is an Operations tab. The legacy surface is an alias,
      // normalized here so the URL and the dock agree on one route.
      out.surface = 'mesh';
      out.meshTab = 'fleet';
      return out;
    }
    if (surface === 'recorder') {
      // G-02: the Flight Recorder is an Operations tab, not a standalone mode.
      out.surface = 'mesh';
      out.meshTab = 'recorder';
      return out;
    }
    if (surface === 'manifold') {
      // G-02: the Epistemic Manifold is an Evidence tab.
      out.surface = 'proofs';
      out.proofsTab = 'manifold';
      return out;
    }
    const rawTab = params.get('tab');
    if (rawTab === null) return out;
    // GA-12: alias human-friendly tab slugs to canonical tabs.
    const tab = rawTab === 'codesign'
      ? 'circuits'
      : rawTab === 'ledger'
        ? 'recorder'
        : rawTab === 'pipeline' || rawTab === 'map' || rawTab === 'literature'
          ? 'research'
          : rawTab;
    if (out.surface === 'proofs' && (VALID_PROOFS_TABS as string[]).includes(tab)) {
      out.proofsTab = tab as ProofsTab;
      if (out.proofsTab === 'gallery') {
        const widget = params.get('widget');
        if (isGalleryView(widget)) out.galleryView = widget;
      }
    } else if (out.surface === 'mesh' && (VALID_MESH_TABS as string[]).includes(tab)) {
      out.meshTab = tab as MeshTab;
    } else if (out.surface === 'arena' && (VALID_ARENA_VIEWS as string[]).includes(tab)) {
      out.arenaView = tab as ArenaView;
    }
    return out;
  } catch {
    return { ...SHELL_DEFAULTS };
  }
}

export function tabForSurface(
  surface: DockSurface,
  tabs: Pick<ShellParams, 'proofsTab' | 'meshTab' | 'arenaView'>,
): string | null {
  switch (surface) {
    case 'proofs':
      return tabs.proofsTab;
    case 'mesh':
      return tabs.meshTab;
    case 'arena':
      return tabs.arenaView;
    default:
      return null;
  }
}

export function buildShellSearch(
  surface: DockSurface,
  tab: string | null,
  galleryView: GalleryView = 'all',
): string {
  const params = new URLSearchParams();
  params.set('surface', surface);
  if (tab !== null && tab !== '') params.set('tab', tab);
  if (surface === 'proofs' && tab === 'gallery' && galleryView !== 'all') {
    params.set('widget', galleryView);
  }
  const s = params.toString();
  return s ? `?${s}` : '';
}
