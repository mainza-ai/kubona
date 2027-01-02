'use client';

import React, { useEffect, useState } from 'react';
import { Button } from '@/components/ui/Button';
import { formatDecimal } from '@/lib/format-science';
import {
  DEFAULT_APPEARANCE,
  TINT_OPTIONS,
  loadAppearance,
  runViewTransition,
  saveAppearance,
  type AppearancePreferences,
  type DensityMode,
  type ThemeMode,
} from '@/lib/appearance';
import { probeBloodVisualCapability } from '@/lib/blood-capability';
import type { BloodContrastResult } from '@/lib/blood-visual';

type CvdPreviewMode = 'none' | 'protanopia' | 'deuteranopia' | 'tritanopia';

const CVD_SVG_ID = 'kubona-cvd-filters';
const CVD_FILTERS: ReadonlyArray<readonly [string, string]> = [
  ['kubona-cvd-protanopia', '0.567 0.433 0 0 0  0.558 0.442 0 0 0  0 0.242 0.758 0 0  0 0 0 1 0'],
  ['kubona-cvd-deuteranopia', '0.625 0.375 0 0 0  0.700 0.300 0 0 0  0 0.300 0.700 0 0  0 0 0 1 0'],
  ['kubona-cvd-tritanopia', '0.950 0.050 0 0 0  0 0.433 0.567 0 0  0 0.475 0.525 0 0  0 0 0 1 0'],
];

/** Lazily mounts persistent Machado CVD `<filter>` defs onto `document.body` (0 bytes on `/` boot). */
function ensureCvdFilterSvg(): void {
  if (typeof document === 'undefined' || document.getElementById(CVD_SVG_ID)) return;
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.id = CVD_SVG_ID;
  svg.setAttribute('class', 'sr-only');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('width', '0');
  svg.setAttribute('height', '0');
  const defs = document.createElementNS(ns, 'defs');
  for (const [id, values] of CVD_FILTERS) {
    const filter = document.createElementNS(ns, 'filter');
    filter.id = id;
    const matrix = document.createElementNS(ns, 'feColorMatrix');
    matrix.setAttribute('type', 'matrix');
    matrix.setAttribute('values', values);
    filter.appendChild(matrix);
    defs.appendChild(filter);
  }
  svg.appendChild(defs);
  document.body.appendChild(svg);
}

export function AppearanceSettings() {
  const [prefs, setPrefs] = useState<AppearancePreferences>(() => loadAppearance());
  const [cvdMode, setCvdMode] = useState<CvdPreviewMode>('none');
  const [contrastReport, setContrastReport] = useState<BloodContrastResult | null>(null);

  const update = (patch: Partial<AppearancePreferences>) => {
    const apply = () => {
      setPrefs((prev) => {
        const next = { ...prev, ...patch };
        saveAppearance(next);
        return next;
      });
    };
    const shouldAnimate =
      (patch.theme !== undefined && patch.theme !== prefs.theme) ||
      (patch.contrast !== undefined && patch.contrast !== prefs.contrast);
    if (shouldAnimate && !(patch.reduceMotion ?? prefs.reduceMotion)) {
      runViewTransition(apply);
    } else {
      apply();
    }
  };

  // Apply Machado CVD simulation preview attribute cleanly on documentElement (persists across surfaces until cleared)
  useEffect(() => {
    if (typeof document === 'undefined') return;
    if (cvdMode === 'none') {
      document.documentElement.removeAttribute('data-cvd-preview');
    } else {
      ensureCvdFilterSvg();
      document.documentElement.setAttribute('data-cvd-preview', cvdMode);
    }
  }, [cvdMode]);

  // Live Blood `pkg/color` WCAG 2.2 contrast audit (capability-gated)
  useEffect(() => {
    let active = true;
    const isLight = prefs.theme === 'light';
    const fg = isLight ? '#18181b' : '#f2f2f7';
    const bg = isLight ? '#f8fafc' : '#111318';
    void probeBloodVisualCapability().then(async (supported) => {
      if (!active || !supported) return;
      try {
        const { checkBloodContrast } = await import('@/lib/blood-visual');
        const r = await checkBloodContrast(fg, bg);
        if (active) setContrastReport(r);
      } catch {
        // leave null on offline
      }
    });
    return () => {
      active = false;
    };
  }, [prefs.theme, prefs.contrast]);

  return (
    <section aria-label="Appearance settings" className="k-surface p-5 space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 className="text-body-strong font-semibold text-text">Appearance</h3>
          <p className="text-[12px] text-muted">
            Warm-graphite surface ladder, light mode inversion, accent tints, Blood WCAG audit, and CVD legibility axes.
          </p>
        </div>
        <button
          type="button"
          className="k-button"
          onClick={() => {
            setCvdMode('none');
            update(DEFAULT_APPEARANCE);
          }}
        >
          Reset defaults
        </button>
      </div>

      <div className="space-y-2">
        <span className="k-field-label block">Theme</span>
        <div className="k-segmented" role="radiogroup" aria-label="Theme mode">
          {(['dark', 'light', 'auto'] as ThemeMode[]).map((mode) => (
            <button
              key={mode}
              type="button"
              role="radio"
              aria-checked={prefs.theme === mode}
              onClick={() => update({ theme: mode })}
              className={`k-segmented-item ${prefs.theme === mode ? 'is-selected' : ''}`}
            >
              {mode === 'dark' ? 'Dark graphite' : mode === 'light' ? 'Light paper' : 'Auto (system)'}
            </button>
          ))}
        </div>
      </div>

      <div className="space-y-2">
        <span className="k-field-label block">Accent tint</span>
        <div className="flex flex-wrap gap-2" role="radiogroup" aria-label="Accent tint">
          {TINT_OPTIONS.map((opt) => {
            const active = prefs.tint === opt.id;
            return (
              <button
                key={opt.id}
                type="button"
                role="radio"
                aria-checked={active}
                onClick={() => update({ tint: opt.id })}
                className={`inline-flex items-center gap-2 rounded-row border px-3 py-1.5 text-[12px] transition-colors ${
                  active
                    ? 'border-accent bg-accent-soft text-text'
                    : 'border-border bg-fill text-label-secondary hover:bg-fill-hover'
                }`}
              >
                <span
                  aria-hidden="true"
                  className="h-3 w-3 rounded-capsule border border-black/20"
                  style={{ background: opt.swatchVar }}
                />
                {opt.label}
              </button>
            );
          })}
        </div>
      </div>

      <div className="space-y-2">
        <span className="k-field-label block">Density</span>
        <div className="k-segmented" role="radiogroup" aria-label="Interface density">
          {(['comfortable', 'compact'] as DensityMode[]).map((density) => (
            <button
              key={density}
              type="button"
              role="radio"
              aria-checked={prefs.density === density}
              onClick={() => update({ density })}
              className={`k-segmented-item ${prefs.density === density ? 'is-selected' : ''}`}
            >
              {density === 'comfortable' ? 'Comfortable' : 'Compact'}
            </button>
          ))}
        </div>
      </div>

      {/* Machado Color-Vision Deficiency Live Optical Preview + Blood pkg/color WCAG Audit */}
      <div className="space-y-2 pt-1 border-t border-border">
        <span className="k-field-label block">Color-Vision Deficiency (Machado CVD Optical Preview)</span>
        <div className="k-segmented" role="radiogroup" aria-label="CVD optical simulation">
          {(['none', 'protanopia', 'deuteranopia', 'tritanopia'] as CvdPreviewMode[]).map((mode) => (
            <Button
              key={mode}
              size="compact"
              variant={cvdMode === mode ? 'primary' : 'ghost'}
              role="radio"
              aria-checked={cvdMode === mode}
              onClick={() => setCvdMode(mode)}
              className={`k-segmented-item ${cvdMode === mode ? 'is-selected' : ''}`}
              data-testid={`cvd-preview-${mode}`}
            >
              {mode === 'none' ? 'Standard' : mode[0].toUpperCase() + mode.slice(1)}
            </Button>
          ))}
        </div>
        {contrastReport && (
          <div
            className="flex flex-wrap items-center gap-2 pt-1 font-mono text-caption text-label-secondary"
            data-testid="blood-wcag-contrast-audit"
          >
            <span className="rounded-chip border border-success-edge bg-success-wash px-2 py-0.5 text-success-ink">
              Blood pkg/color WCAG: {formatDecimal(contrastReport.ratio, 2)}:1
            </span>
            <span>AA: {contrastReport.aa_normal ? 'PASS' : 'FAIL'}</span>
            <span>AAA: {contrastReport.aaa_normal ? 'PASS' : 'FAIL'}</span>
          </div>
        )}
      </div>

      <div className="flex flex-wrap gap-6 pt-1">
        <label htmlFor="appearance-contrast" className="k-choice k-toggle cursor-pointer">
          <input
            id="appearance-contrast"
            type="checkbox"
            className="k-choice-input"
            checked={prefs.contrast}
            onChange={(e) => update({ contrast: e.target.checked })}
          />
          <span className="k-toggle-track" aria-hidden="true" />
          <span>Increase contrast</span>
        </label>

        <label htmlFor="appearance-reduce-motion" className="k-choice k-toggle cursor-pointer">
          <input
            id="appearance-reduce-motion"
            type="checkbox"
            className="k-choice-input"
            checked={prefs.reduceMotion}
            onChange={(e) => update({ reduceMotion: e.target.checked })}
          />
          <span className="k-toggle-track" aria-hidden="true" />
          <span>Reduce motion</span>
        </label>
      </div>
    </section>
  );
}
