import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import fs from 'node:fs';
import path from 'node:path';

const A11Y_OUT_DIR = process.env.A11Y_OUT_DIR || '';
const A11Y_THEME = process.env.A11Y_THEME || 'dark';

async function audit(page: Page, label: string, themeAxis = A11Y_THEME) {
  // Mid-transition tab colors produce false contrast failures on fast stacks.
  // Emulate reduced motion and let the settled state paint before sampling
  // (the production CSP forbids inline <style> injection).
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.waitForTimeout(300);
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  const summary = {
    label,
    theme: themeAxis,
    url: page.url(),
    violations: results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help })),
    passes: results.passes.length,
    incomplete: results.incomplete.length,
  };
  if (A11Y_OUT_DIR) {
    fs.mkdirSync(A11Y_OUT_DIR, { recursive: true });
    fs.writeFileSync(path.join(A11Y_OUT_DIR, `${themeAxis}-${label}.json`), JSON.stringify({ ...summary, raw: results.violations }, null, 2));
  }
  if (results.violations.length) {
    console.log(label, JSON.stringify(summary.violations, null, 2));
  }
  expect(results.violations, label).toEqual([]);
}

test('WCAG 2 A/AA automated audit on core surfaces', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  await expect(page.getByRole('status', { name: /Backend status:/ })).toContainText(/ready/i);
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1);
  await expect(page.locator('main')).toHaveCount(1);
  await audit(page, 'arena');

  await page.getByRole('button', { name: 'Open Experiment & Discovery Lab' }).click();
  await expect(page.getByText('Real experiment launcher')).toBeVisible();
  await audit(page, 'arena-experiment-lab');
  await page.getByRole('button', { name: 'Close Experiment & Discovery Lab' }).click();

  await page.getByTestId('dock-mesh').click();
  await page.getByRole('button', { name: 'Laboratories' }).click();
  await expect(page.getByText('Lab session')).toBeVisible();
  await audit(page, 'labs');

  await page.getByTestId('dock-settings').click();
  await expect(page.getByText('Sovereign Intelligence Configuration')).toBeVisible();
  await audit(page, 'settings');

  await page.getByTestId('dock-proofs').click();
  await page.getByRole('button', { name: 'Preview Gallery' }).click();
  await expect(page.getByRole('heading', { name: 'Preview Gallery' })).toBeVisible();
  await expect(page.getByRole('group', { name: 'Gallery view' })).toBeVisible();
  await audit(page, 'preview-gallery');

  await page.getByRole('button', { name: 'Circuit Codesign' }).click();
  await expect(page.getByText('Verified RS decoder', { exact: false })).toBeVisible();
  await audit(page, 'codesign');

  // Wave 5 (P1-14): automated WCAG 2 A/AA coverage across all 6 lab & evidence surfaces.
  await page.goto('/?surface=proofs&tab=manuscripts');
  await expect(page.getByRole('heading', { name: /Publication/i })).toBeVisible();
  await audit(page, 'manuscripts');

  await page.goto('/?surface=proofs&tab=qec');
  await expect(page.getByText(/Frontier QEC Discovery Rail/)).toBeVisible();
  await audit(page, 'qec-discovery');

  await page.goto('/?surface=proofs&tab=claims');
  await expect(page.getByText(/Bitemporal Lab Claims Table/)).toBeVisible();
  await audit(page, 'lab-claims');

  await page.goto('/?surface=proofs&tab=board');
  await expect(page.getByText(/Typed Lab Blackboard/)).toBeVisible();
  await audit(page, 'blackboard-lab');

  await page.goto('/?surface=proofs&tab=research');
  await expect(page.getByRole('heading', { name: 'Research Evidence' })).toBeVisible();
  await audit(page, 'research-evidence');

  await page.goto('/?surface=proofs&tab=missions');
  await expect(page.getByRole('heading', { name: 'Mission Control' })).toBeVisible();
  await audit(page, 'mission-control');

  // Chemistry Studio (including the 3D/orbital view) is part of the WCAG 2.1 A/AA sweep.
  await page.goto('/?surface=chemistry');
  await expect(page.getByRole('heading', { name: /Chemistry Studio/ })).toBeVisible();
  await audit(page, 'chemistry-studio');
  await page.getByRole('tab', { name: /3D & orbitals/ }).click();
  await expect(page.getByText(/No parsed coordinates yet/)).toBeVisible();
  await expect(page.getByText(/No orbital grid loaded/)).toBeVisible();
  await audit(page, 'chemistry-studio-3d');
  await page.getByRole('tab', { name: /PBC & plane wave/ }).click();
  await expect(page.getByText(/Periodic cell builder/)).toBeVisible();
  await expect(page.getByText(/Cell parsed; volume/)).toBeVisible();
  await audit(page, 'chemistry-studio-periodic');
});


// E-16: theme-axis + reduced-motion + mobile coverage. The settled-state audit
// above covers every dark desktop surface; these axes exercise the appearance
// system (light, high-contrast, reduced-motion) and a 390x844 mobile viewport.
const AXIS_SURFACES: Array<{ path: string; label: string }> = [
  { path: '/', label: 'arena' },
  { path: '/?surface=mesh&tab=settings', label: 'settings' },
  { path: '/?surface=proofs&tab=manuscripts', label: 'manuscripts' },
  { path: '/?surface=proofs&tab=claims', label: 'claims' },
  { path: '/?surface=proofs&tab=research', label: 'research' },
  { path: '/?surface=chemistry', label: 'chemistry-studio' },
];

async function applyAppearance(
  page: Page,
  appearance: { theme: string; contrast: boolean; reduceMotion: boolean; density?: string },
  path: string,
) {
  await page.goto('/', { waitUntil: 'domcontentloaded' });
  await page.evaluate((a) => {
    localStorage.setItem('kubona.appearance.v1', JSON.stringify(a));
  }, appearance);
  await page.goto(path, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('main')).toHaveCount(1);
  await expect(page.getByRole('status', { name: /Backend status:/ })).toContainText(/ready/i);
}

test('WCAG 2 A/AA automated audit across light, high-contrast, reduced-motion and mobile axes', async ({ page }) => {
  test.setTimeout(600_000);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const axes = [
    { key: 'light', appearance: { theme: 'light', contrast: false, reduceMotion: false } },
    { key: 'high-contrast', appearance: { theme: 'dark', contrast: true, reduceMotion: false } },
    { key: 'light-high-contrast', appearance: { theme: 'light', contrast: true, reduceMotion: false } },
    { key: 'reduced-motion', appearance: { theme: 'dark', contrast: false, reduceMotion: true } },
  ];
  for (const axis of axes) {
    for (const surface of AXIS_SURFACES) {
      await applyAppearance(page, axis.appearance, surface.path);
      const dataTheme = await page.locator('html').getAttribute('data-theme');
      const dataContrast = await page.locator('html').getAttribute('data-contrast');
      const dataReduce = await page.locator('html').getAttribute('data-reduce-motion');
      if (axis.appearance.theme === 'light') expect(dataTheme, surface.path).toBe('light');
      if (axis.appearance.contrast) expect(dataContrast, surface.path).toBe('true');
      if (axis.appearance.reduceMotion) expect(dataReduce, surface.path).toBe('true');
      await audit(page, `${axis.key}-${surface.label}`, axis.key);
    }
  }
  // Mobile viewport (390x844) across dark + light/high-contrast axes.
  await page.setViewportSize({ width: 390, height: 844 });
  for (const axis of [axes[0], axes[2]]) {
    for (const surface of AXIS_SURFACES) {
      await applyAppearance(page, axis.appearance, surface.path);
      await audit(page, `mobile-${axis.key}-${surface.label}`, `mobile-${axis.key}`);
      const overflow = await page.evaluate(() => ({
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
      }));
      expect(overflow.scrollWidth, `${surface.path} overflowed at 390x844`).toBeLessThanOrEqual(overflow.innerWidth + 1);
    }
  }
});
