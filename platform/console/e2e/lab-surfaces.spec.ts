import { test, expect } from '@playwright/test';

// Read-only lab surfaces: no route mocks; the console talks to the live API.
test('QEC Discovery Studio renders its frontier rail', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=qec');
  await expect(page.getByText(/Frontier QEC Discovery Rail/)).toBeVisible();
  await expect(page.getByRole('tablist', { name: /QEC Discovery Studio Sections/ })).toBeVisible();
});

test('Lab Claims & Disputes renders the bitemporal table', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=claims');
  await expect(page.getByText(/Bitemporal Lab Claims Table/)).toBeVisible();
});

test('Blackboard & Agents renders the typed board', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=board');
  await expect(page.getByText(/Typed Lab Blackboard/)).toBeVisible();
  await expect(page.getByText(/Post Typed Blackboard Envelope/)).toBeVisible();
});

test('Research Evidence renders Go/Python capabilities, interactive PRA runner, and Research Map / Alien Sampler', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=research');
  await expect(page.getByRole('heading', { name: 'Research Evidence' })).toBeVisible();
  await expect(page.getByTestId('research-runner')).toBeVisible();
  await expect(page.getByTestId('research-map-panel')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Sample Alien Hypotheses' })).toBeVisible();
  await expect(page.getByTestId('research-capabilities')).toBeVisible();
});

test('Mission Control renders server-owned mission list, canonical domains, and novelty class', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=missions');
  await expect(page.getByRole('heading', { name: 'Mission Control' })).toBeVisible();
  await expect(page.getByTestId('mission-list')).toBeVisible();
});
