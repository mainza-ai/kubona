import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

async function audit(page: Page, label: string) {
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  if (results.violations.length) {
    console.log(label, JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length, help: v.help })), null, 2));
  }
  expect(results.violations, label).toEqual([]);
}

test('WCAG 2 A/AA automated audit on core surfaces', async ({ page }) => {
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
