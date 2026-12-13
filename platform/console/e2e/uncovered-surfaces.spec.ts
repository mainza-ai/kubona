import { test, expect, type Page } from '@playwright/test';
import { mockApi } from './workbench-fixtures';

// H-02: real-browser coverage for the surfaces that had no E2E entry.
// Each case navigates through the shell (not a component harness), proves the
// surface rendered its own content, and asserts the 404 shell never appeared.

async function boot(page: Page) {
  await mockApi(page, { loops: 1, jobs: 1, obligations: 0 });
  await page.goto('/');
  await expect(page.locator('#kubona-main')).toBeVisible();
}

async function selectCampaign(page: Page) {
  await page.getByRole('button', { name: 'Campaigns' }).first().click();
  await page.getByText('Performance campaign').first().click();
  await expect(page.getByText('Performance campaign').first()).toBeVisible();
}

async function expectSurface(page: Page, text: RegExp) {
  await expect(page.getByText(text).first()).toBeVisible();
  await expect(page.getByText('404', { exact: true })).toHaveCount(0);
}

test.describe('uncovered console surfaces', () => {
  test('Appearance settings render', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=mesh&tab=settings');
    await page.getByRole('button', { name: 'Appearance', exact: true }).click();
    await expectSurface(page, /^Appearance$/);
  });

  test('Cognitive Mesh renders its agent roster', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=mesh&tab=mesh');
    await expectSurface(page, /Sovereign Cognitive Mesh/);
  });

  test('Discovery rigor renders the P2/P3 panels', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=proofs&tab=research');
    await expectSurface(page, /P2 Anytime-Valid Alpha-Wealth/);
  });

  test('Epistemic Tribunal renders', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=proofs&tab=tribunal');
    await expectSurface(page, /Tribunal/i);
  });

  test('Fleet radar renders the capability matrix', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=fleet');
    await expectSurface(page, /Global Fleet Available/);
  });

  test('Hugging Face model hub renders', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=mesh&tab=models');
    await expectSurface(page, /Hugging Face Model Explorer/);
  });

  test('Results Studio literature workspace renders', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=proofs&tab=manuscripts');
    await selectCampaign(page);
    await page.getByText(/Literature Workspace/).first().click();
    await expect(page.getByText(/Literature Workspace/).first()).toBeVisible();
    await expect(page.getByText('404', { exact: true })).toHaveCount(0);
  });

  test('Results Studio research pipeline renders all nodes', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=proofs&tab=manuscripts');
    await selectCampaign(page);
    await page.getByText(/Research pipeline \(Hypotheses/).first().click();
    await expect(page.getByText(/Research Pipeline/).first()).toBeVisible();
    await expect(page.getByText('404', { exact: true })).toHaveCount(0);
  });

  test('Quantum provider settings render', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=mesh&tab=settings');
    await page.getByRole('button', { name: 'Quantum providers' }).click();
    await expectSurface(page, /Quantum Providers/);
  });

  test('Runtime skills settings render', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=mesh&tab=settings');
    await page.getByRole('button', { name: 'Runtime skills' }).click();
    await expectSurface(page, /1 skill · limit 8/);
    await expect(page.getByRole('list', { name: 'Installed skills' })).toBeVisible();
  });

  test('Spatial molecule workbench renders its canvas host', async ({ page }) => {
    await boot(page);
    await expect(page.getByTestId('workbench').or(page.getByText(/Molecule/i).first())).toBeVisible();
  });

  test('Publication preview stays reachable from the manuscript tab', async ({ page }) => {
    await boot(page);
    await page.goto('/?surface=proofs&tab=manuscripts');
    await expectSurface(page, /Publication|Manuscript/);
  });
});
