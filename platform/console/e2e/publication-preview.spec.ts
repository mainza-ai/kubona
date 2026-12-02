import { test, expect } from '@playwright/test';

// Regression guard for Wave 1 (AUD-13 HTML5 Reader LaTeX cleanliness) and
// Wave 4 (AUD-10 multi-author ORCID/CRediT + narrative overrides + ConfirmDialog).
test('Publication panel renders multi-author ORCID/CRediT controls and clean HTML5 preview', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=manuscripts');
  await expect(page.getByRole('heading', { name: 'Publication' })).toBeVisible();

  // Scholarly metadata accordion exposes ORCID & CRediT controls.
  const summary = page.getByText(/Scholarly metadata, ORCID & CRediT authors/i);
  await expect(summary).toBeVisible();
  await summary.click();
  await expect(page.getByRole('button', { name: 'Add co-author' })).toBeVisible();

  // If a built manuscript preview is present, assert zero raw LaTeX macro leaks.
  const reader = page.locator('[data-testid="publication-html-reader"]');
  if (await reader.isVisible().catch(() => false)) {
    const text = (await reader.textContent()) ?? '';
    expect(text).not.toContain('\\allowbreak');
    expect(text).not.toContain('\\mathrm');
    expect(text).not.toContain('\\raggedright');
  }
});
