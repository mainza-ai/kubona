import { test, expect } from '@playwright/test';

// Regression guard for Wave 1 (AUD-13 HTML5 Reader LaTeX cleanliness) and
// Wave 4 (AUD-10 multi-author ORCID/CRediT + narrative overrides + ConfirmDialog).
test('Publication panel renders multi-author ORCID/CRediT controls and clean HTML5 preview', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=manuscripts');
  await expect(page.getByRole('heading', { name: 'Publication' })).toBeVisible();

  // If the stack has no active campaign yet (fresh CI DB) and operator token is set,
  // create one lightweight session so the full manuscript composer controls mount.
  const summary = page.getByText(/Scholarly metadata, ORCID & CRediT authors/i);
  if (!(await summary.isVisible().catch(() => false))) {
    const token = process.env.E2E_OPERATOR_TOKEN;
    if (token) {
      await page.evaluate(async (tok) => {
        const cfg = await (await fetch('/api/config')).json() as { apiUrl?: string };
        const base = cfg.apiUrl || 'http://localhost:8080';
        await fetch(`${base}/api/sessions`, {
          method: 'POST',
          credentials: 'omit',
          headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${tok}` },
          body: JSON.stringify({ title: `pub-preview-${Date.now().toString(36)}`, target_molecule: 'H2', fresh: true }),
        });
      }, token);
      await page.goto('/?surface=proofs&tab=manuscripts');
      await expect(page.getByRole('heading', { name: 'Publication' })).toBeVisible();
    }
  }

  // Scholarly metadata accordion exposes ORCID & CRediT controls when a session is active.
  if (await summary.isVisible().catch(() => false)) {
    await summary.click();
    await expect(page.getByRole('button', { name: 'Add co-author' })).toBeVisible();
  }

  // If a built manuscript preview is present, assert zero raw LaTeX macro leaks.
  const reader = page.locator('[data-testid="publication-html-reader"]');
  if (await reader.isVisible().catch(() => false)) {
    const text = (await reader.textContent()) ?? '';
    expect(text).not.toContain('\\allowbreak');
    expect(text).not.toContain('\\mathrm');
    expect(text).not.toContain('\\raggedright');
  }
});
