import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';

async function expectZeroWcagViolations(page: Page, label: string) {
  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  expect(results.violations, `WCAG 2.1 AA violations on ${label}`).toEqual([]);
}

async function expectNoHorizontalOverflow(page: Page, label: string) {
  const overflow = await page.evaluate(() => {
    return document.documentElement.scrollWidth - document.documentElement.clientWidth;
  });
  expect(overflow, `Horizontal overflow on ${label} (${overflow}px)`).toBeLessThanOrEqual(4);
}

const SURFACES = [
  { name: 'arena', url: '/' },
  { name: 'qec-studio', url: '/?surface=proofs&tab=qec' },
  { name: 'missions', url: '/?surface=proofs&tab=missions' },
  { name: 'manuscripts', url: '/?surface=proofs&tab=manuscripts' },
  { name: 'claims', url: '/?surface=proofs&tab=claims' },
];

test.describe('P5 Visual Ergonomics & WCAG 2.1 AA Multi-Viewport Guard', () => {
  test('desktop 1440x900 zero axe violations and zero horizontal overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    for (const surface of SURFACES) {
      await page.goto(surface.url);
      await expect(page.locator('main')).toHaveCount(1);
      await expectZeroWcagViolations(page, `${surface.name}-desktop`);
      await expectNoHorizontalOverflow(page, `${surface.name}-desktop`);
    }
  });

  test('mobile 390x844 zero axe violations and responsive containment', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    for (const surface of SURFACES) {
      await page.goto(surface.url);
      await expect(page.locator('main')).toHaveCount(1);
      await expectZeroWcagViolations(page, `${surface.name}-mobile`);
      await expectNoHorizontalOverflow(page, `${surface.name}-mobile`);
    }
  });
});
