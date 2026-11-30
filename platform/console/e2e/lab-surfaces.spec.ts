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
