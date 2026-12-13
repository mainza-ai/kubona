'use client';

import { useEffect } from 'react';
import { applyAppearanceToDocument, loadAppearance } from '@/lib/appearance';

/**
 * F-30: when the theme preference is "auto", an OS appearance change applies
 * immediately without a reload. The prepaint script covers the first paint;
 * this listener covers changes after hydration, on every surface.
 */
export function AppearanceSystemWatcher() {
  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const query = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => {
      const prefs = loadAppearance();
      if (prefs.theme === 'auto') applyAppearanceToDocument(prefs, document);
    };
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  }, []);
  return null;
}
