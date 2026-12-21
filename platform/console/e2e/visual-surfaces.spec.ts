import { test, expect, type Page } from '@playwright/test';
import { mockApi } from './workbench-fixtures';

// H-01: deterministic screenshot coverage on every primary surface at desktop
// and mobile widths, dark and light. Baselines are generated from the CI Linux
// Chromium (`npx playwright test visual-surfaces --update-snapshots`) and
// committed from that artifact; macOS renders are never the baseline.

const SURFACES = [
  'arena',
  'fleet',
  'recorder',
  'manifold',
  'mesh',
  'proofs',
] as const;
const TABS: Record<string, string[]> = {
  arena: [''],
  fleet: [''],
  recorder: [''],
  manifold: [''],
  mesh: ['', 'tab=mesh', 'tab=guardrails', 'tab=models', 'tab=ledger', 'tab=settings', 'tab=labs'],
  proofs: ['', 'tab=manuscripts', 'tab=qec', 'tab=claims', 'tab=board', 'tab=tribunal', 'tab=gallery', 'tab=circuits', 'tab=research', 'tab=missions', 'tab=manifold'],
};

async function waitForVisualData(page: Page, surface: string) {
  await page.waitForLoadState('networkidle');
  if (surface === 'arena') {
    // Workbench counts are derived from the mocked loops/jobs/obligations
    // promises; wait for the full fixture state so a slow hydration path can
    // never capture a partially loaded canvas that drifts past the tolerance.
    await expect(page.locator('[data-filter="all"]')).toHaveText('All 10', { timeout: 15_000 });
  }
  await page.waitForTimeout(350);
}

test.describe('visual regression on every surface', () => {
  for (const surface of SURFACES) {
    for (const tab of TABS[surface]) {
      const query = [`?surface=${surface}`, tab].filter(Boolean).join('&');
      const name = `${surface}${tab ? `-${tab.split('=')[1]}` : ''}`;
      const tolerance = surface === 'arena' ? 0.04 : (surface === 'proofs' && tab === 'tab=tribunal' ? 0.08 : 0.02);
      test(`${name} desktop dark`, async ({ page }) => {
        await mockApi(page, { loops: 1, jobs: 1, obligations: 1 });
        if (surface === 'proofs' && tab === 'tab=tribunal') {
          await page.route('**/api/sessions/*/messages', (route) => route.fulfill({
            status: 200, contentType: 'application/json',
            body: JSON.stringify({ messages: [{ id: 'm1', session_id: 'perf-session', role: 'assistant', content: '', created_at: '2026-12-01T00:00:00Z', tribunal: {
              target: 'H2', molecule: 'H2', consensus_passed: true, synthesis: 'Consensus reached on the measured anchor.',
              turns: [
                { turn_index: 1, role: 'ansatz_scout', name: 'Ansatz Scout', content: 'Use a 1-CZ Givens ansatz.', verdict: 'corroborated' },
                { turn_index: 2, role: 'disconfirmation_officer', name: 'Disconfirmation', content: 'Check the shot-noise floor.', verdict: 'corroborated' },
                { turn_index: 3, role: 'device_auditor', name: 'Device Auditor', content: 'Calibration is fresh.', verdict: 'corroborated' },
                { turn_index: 4, role: 'epistemic_scribe', name: 'Scribe', content: 'Record the consensus.', verdict: 'corroborated' },
              ],
            } }] }),
          }));
        }
        await page.setViewportSize({ width: 1440, height: 900 });
        await page.goto(`/${query}`);
        await expect(page.locator('#kubona-main')).toBeVisible();
        await waitForVisualData(page, surface);
        await expect(page).toHaveScreenshot(`${name}-1440-dark.png`, { maxDiffPixelRatio: tolerance, animations: 'disabled', mask: [page.locator('canvas')] });
      });
      test(`${name} desktop light`, async ({ page }) => {
        await mockApi(page, { loops: 1, jobs: 1, obligations: 1 });
        if (surface === 'proofs' && tab === 'tab=tribunal') {
          await page.route('**/api/sessions/*/messages', (route) => route.fulfill({
            status: 200, contentType: 'application/json',
            body: JSON.stringify({ messages: [{ id: 'm1', session_id: 'perf-session', role: 'assistant', content: '', created_at: '2026-12-01T00:00:00Z', tribunal: {
              target: 'H2', molecule: 'H2', consensus_passed: true, synthesis: 'Consensus reached on the measured anchor.',
              turns: [
                { turn_index: 1, role: 'ansatz_scout', name: 'Ansatz Scout', content: 'Use a 1-CZ Givens ansatz.', verdict: 'corroborated' },
                { turn_index: 2, role: 'disconfirmation_officer', name: 'Disconfirmation', content: 'Check the shot-noise floor.', verdict: 'corroborated' },
                { turn_index: 3, role: 'device_auditor', name: 'Device Auditor', content: 'Calibration is fresh.', verdict: 'corroborated' },
                { turn_index: 4, role: 'epistemic_scribe', name: 'Scribe', content: 'Record the consensus.', verdict: 'corroborated' },
              ],
            } }] }),
          }));
        }
        await page.setViewportSize({ width: 1440, height: 900 });
        await page.addInitScript(() => window.localStorage.setItem('kubona.appearance.mode', 'light'));
        await page.goto(`/${query}`);
        await expect(page.locator('#kubona-main')).toBeVisible();
        await waitForVisualData(page, surface);
        await expect(page).toHaveScreenshot(`${name}-1440-light.png`, { maxDiffPixelRatio: tolerance, animations: 'disabled', mask: [page.locator('canvas')] });
      });
      test(`${name} mobile dark`, async ({ page }) => {
        await mockApi(page, { loops: 1, jobs: 1, obligations: 1 });
        if (surface === 'proofs' && tab === 'tab=tribunal') {
          await page.route('**/api/sessions/*/messages', (route) => route.fulfill({
            status: 200, contentType: 'application/json',
            body: JSON.stringify({ messages: [{ id: 'm1', session_id: 'perf-session', role: 'assistant', content: '', created_at: '2026-12-01T00:00:00Z', tribunal: {
              target: 'H2', molecule: 'H2', consensus_passed: true, synthesis: 'Consensus reached on the measured anchor.',
              turns: [
                { turn_index: 1, role: 'ansatz_scout', name: 'Ansatz Scout', content: 'Use a 1-CZ Givens ansatz.', verdict: 'corroborated' },
                { turn_index: 2, role: 'disconfirmation_officer', name: 'Disconfirmation', content: 'Check the shot-noise floor.', verdict: 'corroborated' },
                { turn_index: 3, role: 'device_auditor', name: 'Device Auditor', content: 'Calibration is fresh.', verdict: 'corroborated' },
                { turn_index: 4, role: 'epistemic_scribe', name: 'Scribe', content: 'Record the consensus.', verdict: 'corroborated' },
              ],
            } }] }),
          }));
        }
        await page.setViewportSize({ width: 390, height: 844 });
        await page.goto(`/${query}`);
        await expect(page.locator('#kubona-main')).toBeVisible();
        await waitForVisualData(page, surface);
        await expect(page).toHaveScreenshot(`${name}-390-dark.png`, { maxDiffPixelRatio: tolerance, animations: 'disabled', mask: [page.locator('canvas')] });
      });
    }
  }
});
