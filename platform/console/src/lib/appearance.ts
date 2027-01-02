'use client';

import { flushSync } from 'react-dom';
import {
  APPEARANCE_PREPAINT_SCRIPT,
  APPEARANCE_STORAGE_KEY,
} from './appearance-prepaint';

export { APPEARANCE_PREPAINT_SCRIPT, APPEARANCE_STORAGE_KEY };

export type ThemeMode = 'dark' | 'light' | 'auto';
export type AccentTint =
  | 'graphite'
  | 'sky'
  | 'sage'
  | 'rose'
  | 'amber'
  | 'teal'
  | 'lavender'
  | 'orchid';
export type DensityMode = 'comfortable' | 'compact';

export interface AppearancePreferences {
  theme: ThemeMode;
  tint: AccentTint;
  contrast: boolean;
  density: DensityMode;
  reduceMotion: boolean;
}

export const DEFAULT_APPEARANCE: AppearancePreferences = {
  theme: 'dark',
  tint: 'graphite',
  contrast: false,
  density: 'comfortable',
  reduceMotion: false,
};

export const TINT_OPTIONS: ReadonlyArray<{ id: AccentTint; label: string; swatchVar: string }> = [
  { id: 'graphite', label: 'Graphite', swatchVar: 'var(--color-tint-graphite)' },
  { id: 'sky', label: 'Sky', swatchVar: 'var(--color-tint-sky)' },
  { id: 'sage', label: 'Sage', swatchVar: 'var(--color-tint-sage)' },
  { id: 'teal', label: 'Teal', swatchVar: 'var(--color-tint-teal)' },
  { id: 'amber', label: 'Amber', swatchVar: 'var(--color-tint-amber)' },
  { id: 'rose', label: 'Rose', swatchVar: 'var(--color-tint-rose)' },
  { id: 'lavender', label: 'Lavender', swatchVar: 'var(--color-tint-lavender)' },
  { id: 'orchid', label: 'Orchid', swatchVar: 'var(--color-tint-orchid)' },
];

const VALID_THEMES = new Set<ThemeMode>(['dark', 'light', 'auto']);
const VALID_TINTS = new Set<AccentTint>(TINT_OPTIONS.map((t) => t.id));
const VALID_DENSITY = new Set<DensityMode>(['comfortable', 'compact']);

export function normalizeAppearance(raw: unknown): AppearancePreferences {
  if (!raw || typeof raw !== 'object') return DEFAULT_APPEARANCE;
  const obj = raw as Record<string, unknown>;
  return {
    theme: VALID_THEMES.has(obj.theme as ThemeMode) ? (obj.theme as ThemeMode) : 'dark',
    tint: VALID_TINTS.has(obj.tint as AccentTint) ? (obj.tint as AccentTint) : 'graphite',
    contrast: obj.contrast === true,
    density: VALID_DENSITY.has(obj.density as DensityMode) ? (obj.density as DensityMode) : 'comfortable',
    reduceMotion: obj.reduceMotion === true,
  };
}

/** Resolve a theme mode against the OS preference ("auto" follows it). */
export function resolveTheme(theme: ThemeMode, systemPrefersDark: boolean): 'dark' | 'light' {
  if (theme === 'auto') return systemPrefersDark ? 'dark' : 'light';
  return theme === 'light' ? 'light' : 'dark';
}

/** The OS dark-mode preference; false when matchMedia is unavailable. */
export function systemPrefersDark(
  win: Window | null | undefined = typeof window !== 'undefined' ? window : undefined,
): boolean {
  try {
    return win?.matchMedia?.('(prefers-color-scheme: dark)').matches ?? false;
  } catch {
    return false;
  }
}

export function loadAppearance(): AppearancePreferences {
  if (typeof window === 'undefined' || !window.localStorage) return DEFAULT_APPEARANCE;
  try {
    const raw = window.localStorage.getItem(APPEARANCE_STORAGE_KEY);
    if (!raw) return DEFAULT_APPEARANCE;
    return normalizeAppearance(JSON.parse(raw));
  } catch {
    return DEFAULT_APPEARANCE;
  }
}

const CVD_SVG_ID = 'kubona-cvd-filters';
const CVD_FILTERS: ReadonlyArray<readonly [string, string]> = [
  ['kubona-cvd-protanopia', '0.567 0.433 0 0 0  0.558 0.442 0 0 0  0 0.242 0.758 0 0  0 0 0 1 0'],
  ['kubona-cvd-deuteranopia', '0.625 0.375 0 0 0  0.700 0.300 0 0 0  0 0.300 0.700 0 0  0 0 0 1 0'],
  ['kubona-cvd-tritanopia', '0.950 0.050 0 0 0  0 0.433 0.567 0 0  0 0.475 0.525 0 0  0 0 0 1 0'],
];
let cvdObserverAttached = false;

/** Lazily mounts persistent Machado CVD `<filter>` defs onto `document.body` (0 SSR bytes on `/`). */
export function ensureCvdFilterSvg(doc: Document = document): void {
  if (!doc?.body || doc.getElementById(CVD_SVG_ID)) return;
  const ns = 'http://www.w3.org/2000/svg';
  const svg = doc.createElementNS(ns, 'svg');
  svg.id = CVD_SVG_ID;
  svg.setAttribute('class', 'sr-only');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('width', '0');
  svg.setAttribute('height', '0');
  const defs = doc.createElementNS(ns, 'defs');
  for (const [id, values] of CVD_FILTERS) {
    const filter = doc.createElementNS(ns, 'filter');
    filter.id = id;
    const matrix = doc.createElementNS(ns, 'feColorMatrix');
    matrix.setAttribute('type', 'matrix');
    matrix.setAttribute('values', values);
    filter.appendChild(matrix);
    defs.appendChild(filter);
  }
  svg.appendChild(defs);
  doc.body.appendChild(svg);
}

export function attachCvdFilterObserver(doc: Document = document): void {
  if (typeof MutationObserver === 'undefined' || !doc?.documentElement || cvdObserverAttached) return;
  cvdObserverAttached = true;
  if (doc.documentElement.getAttribute('data-cvd-preview')) {
    ensureCvdFilterSvg(doc);
  }
  const obs = new MutationObserver(() => {
    if (doc.documentElement.getAttribute('data-cvd-preview')) {
      ensureCvdFilterSvg(doc);
    }
  });
  obs.observe(doc.documentElement, { attributes: true, attributeFilter: ['data-cvd-preview'] });
}

if (typeof document !== 'undefined') {
  attachCvdFilterObserver(document);
}

export function applyAppearanceToDocument(prefs: AppearancePreferences, doc: Document = document): void {
  attachCvdFilterObserver(doc);
  const root = doc.documentElement;
  const resolved = resolveTheme(prefs.theme, systemPrefersDark(doc.defaultView ?? undefined));
  if (resolved === 'light') {
    root.dataset.theme = 'light';
    root.classList.remove('dark');
  } else {
    root.dataset.theme = 'dark';
    root.classList.add('dark');
  }

  if (prefs.tint && prefs.tint !== 'graphite') {
    root.dataset.tint = prefs.tint;
  } else {
    delete root.dataset.tint;
  }

  if (prefs.contrast) {
    root.dataset.contrast = 'true';
  } else {
    delete root.dataset.contrast;
  }

  if (prefs.density === 'compact') {
    root.dataset.density = 'compact';
  } else {
    delete root.dataset.density;
  }

  if (prefs.reduceMotion) {
    root.dataset.reduceMotion = 'true';
  } else {
    delete root.dataset.reduceMotion;
  }
}

export function saveAppearance(prefs: AppearancePreferences): void {
  const normalized = normalizeAppearance(prefs);
  if (typeof window !== 'undefined' && window.localStorage) {
    try {
      window.localStorage.setItem(APPEARANCE_STORAGE_KEY, JSON.stringify(normalized));
    } catch {
      // Ignore quota / privacy mode storage errors cleanly.
    }
  }
  if (typeof document !== 'undefined') {
    applyAppearanceToDocument(normalized, document);
  }
}

interface ViewTransitionHandle {
  finished: Promise<void>;
  skipTransition?: () => void;
}

type ViewTransitionDoc = Document & {
  startViewTransition?: (cb: () => void) => ViewTransitionHandle;
};

let activeViewTransition: ViewTransitionHandle | null = null;

/**
 * Runs a DOM/React state transition inside `document.startViewTransition` with
 * an atomic `flushSync` commit, cancelling any overlapping in-flight transition
 * via `skipTransition()`, and bypassing view transitions when reduced motion
 * is requested via OS setting or `data-reduce-motion="true"`.
 */
export function runViewTransition(
  apply: () => void,
  onFinished?: () => void,
): void {
  if (typeof document === 'undefined') {
    apply();
    onFinished?.();
    return;
  }
  const doc = document as ViewTransitionDoc;
  const reduceMotionAttr = doc.documentElement?.dataset.reduceMotion === 'true';
  const reduceMotionMedia =
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (
    reduceMotionAttr ||
    reduceMotionMedia ||
    typeof doc.startViewTransition !== 'function'
  ) {
    apply();
    onFinished?.();
    return;
  }
  activeViewTransition?.skipTransition?.();
  const transition = doc.startViewTransition(() => {
    flushSync(apply);
  });
  activeViewTransition = transition;
  transition.finished
    .catch(() => {})
    .finally(() => {
      if (activeViewTransition === transition) {
        activeViewTransition = null;
      }
      onFinished?.();
    });
}
