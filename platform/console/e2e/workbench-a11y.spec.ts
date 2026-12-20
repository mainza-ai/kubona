import { test, expect, type Page } from '@playwright/test';
import AxeBuilder from '@axe-core/playwright';
import { mockApi } from './workbench-fixtures';
import { PALETTE } from '../src/styles/palette.generated';

async function audit(page: Page, label: string) {
  const results = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa']).analyze();
  if (results.violations.length) {
    console.log(label, JSON.stringify(results.violations.map((violation) => ({
      id: violation.id, impact: violation.impact, help: violation.help,
      nodes: violation.nodes.map((node) => ({ target: node.target, html: node.html, failure: node.failureSummary })),
    })), null, 2));
  }
  expect(results.violations, label).toEqual([]);
}

test('dense workbench canvas and list remain WCAG A/AA clean and ship worker-src self CSP', async ({ page }) => {
  await mockApi(page, { authenticated: true });
  const response = await page.goto('/');
  expect(response).not.toBeNull();
  const csp = response!.headers()['content-security-policy'] ?? '';
  expect(csp).toContain("worker-src 'self'");
  // Target the visible workbench: Next.js may retain a hidden Activity copy in the DOM.
  const workbench = page.locator('[data-testid="workbench"]:visible').first();
  await expect(workbench).toBeVisible();
  await expect.poll(async () => Number(await workbench.getAttribute('data-object-count')), { timeout: 20_000 }).toBeGreaterThanOrEqual(300);
  await audit(page, 'workbench-canvas-dark');

  await workbench.getByRole('button', { name: 'List' }).click();
  await expect(workbench.getByRole('button', { name: 'Canvas' })).toBeVisible();
  await audit(page, 'workbench-list-dark');
});

test('accessibility axes (light, high contrast, compact, reduced motion) remain WCAG A/AA clean', async ({ page }) => {
  await mockApi(page, { loops: 4, jobs: 4, obligations: 2 , authenticated: true });
  await page.goto('/');
  const workbench = page.locator('[data-testid="workbench"]:visible').first();
  await expect(workbench).toBeVisible();

  await page.evaluate(() => {
    document.documentElement.dataset.theme = 'light';
  });
  await page.waitForTimeout(250);
  await audit(page, 'workbench-light');

  await page.evaluate(() => {
    document.documentElement.dataset.contrast = 'true';
  });
  await page.waitForTimeout(250);
  await audit(page, 'workbench-light-high-contrast');

  await page.evaluate(() => {
    delete document.documentElement.dataset.theme;
    document.documentElement.dataset.contrast = 'true';
    document.documentElement.dataset.density = 'compact';
  });
  await page.waitForTimeout(250);
  const compactPad = await page.locator('.k-workbench-card').first().evaluate((el) => getComputedStyle(el).paddingTop);
  expect(compactPad).toBe('9px');
  await audit(page, 'workbench-dark-high-contrast-compact');

  await page.evaluate(() => {
    document.documentElement.dataset.reduceMotion = 'true';
  });
  const reducedTiming = await page.evaluate(() => {
    const row = document.querySelector('.k-workbench-part-row') ?? document.querySelector('.k-workbench-card');
    if (!row) return null;
    const style = getComputedStyle(row);
    return {
      transitionDuration: style.transitionDuration,
      animationDuration: style.animationDuration,
    };
  });
  expect(reducedTiming).not.toBeNull();
  const transSec = Number.parseFloat(reducedTiming!.transitionDuration);
  const animSec = Number.parseFloat(reducedTiming!.animationDuration);
  expect(Number.isFinite(transSec) && transSec <= 0.00005).toBe(true);
  expect(Number.isFinite(animSec) && animSec <= 0.00005).toBe(true);
  await audit(page, 'workbench-reduce-motion');

  await page.evaluate(() => {
    delete document.documentElement.dataset.contrast;
    delete document.documentElement.dataset.density;
    delete document.documentElement.dataset.reduceMotion;
  });
});

test('settings workspace is WCAG A/AA clean', async ({ page }) => {
  await mockApi(page, { loops: 2, jobs: 2, obligations: 1 , authenticated: true });
  await page.goto('/?surface=mesh&tab=settings');
  await expect(page.getByTestId('settings-nav')).toBeVisible();
  await expect(page.getByText('Sovereign Intelligence Configuration')).toBeVisible();
  await audit(page, 'settings-workspace');
});

test('Light theme inversion, hover opacity invariance, zero card overlap, and zoom overview bond visibility', async ({ page }) => {
  const pageErrors: string[] = [];
  page.on('pageerror', (err) => pageErrors.push(err.message));

  await mockApi(page, { loops: 4, jobs: 4, obligations: 2 , authenticated: true });
  await page.goto('/');
  const workbench = page.locator('[data-testid="workbench"]:visible').first();
  await expect(workbench).toBeVisible();

  const cards = workbench.locator('.k-workbench-card');
  await expect.poll(async () => await cards.count(), { timeout: 20_000 }).toBeGreaterThanOrEqual(4);

  // Default hybrid edge visibility toolbar control.
  await expect(workbench.getByRole('button', { name: 'Edges: hybrid' })).toBeVisible();

  // Semantic token inversion check (derived dark graphite default <-> Light Paper surfaces; no legacy #0E1117).
  // Expected values come from the palette derivation, never hand-copied literals.
  const themeCheck = await page.evaluate(() => {
    const rootStyle = getComputedStyle(document.documentElement);
    const defaultCanvasVar = rootStyle.getPropertyValue('--color-canvas').trim().toLowerCase();
    const defaultBodyBg = getComputedStyle(document.body).backgroundColor;
    document.documentElement.dataset.theme = 'light';
    const lightCanvasVar = rootStyle.getPropertyValue('--color-canvas').trim().toLowerCase();
    const lightSurfaceVar = rootStyle.getPropertyValue('--color-surface').trim().toLowerCase();
    const lightCardBg = getComputedStyle(document.querySelector('.k-workbench-card')!).backgroundColor;
    const lightBodyBg = getComputedStyle(document.body).backgroundColor;
    delete document.documentElement.dataset.theme;
    return { defaultCanvasVar, defaultBodyBg, lightCanvasVar, lightSurfaceVar, lightCardBg, lightBodyBg };
  });
  const [lr, lg, lb] = [1, 3, 5].map((i) => parseInt(PALETTE.light['--color-canvas'].slice(i, i + 2), 16));
  expect(themeCheck.defaultCanvasVar).toBe(PALETTE.dark['--color-canvas']);
  expect(themeCheck.lightCanvasVar).toBe(PALETTE.light['--color-canvas']);
  expect(['#fff', '#ffffff']).toContain(themeCheck.lightSurfaceVar);
  expect(themeCheck.defaultBodyBg).not.toBe('rgb(14, 17, 23)');
  expect(themeCheck.lightBodyBg).toBe(`rgb(${lr}, ${lg}, ${lb})`);
  expect(themeCheck.lightCardBg).not.toBe('rgb(14, 17, 23)');

  // Zero significant pairwise overlap across visible workbench cards.
  const overlaps = await workbench.evaluate((root) => {
    const rects = Array.from(root.querySelectorAll<HTMLElement>('.k-workbench-card')).map((el) => {
      const r = el.getBoundingClientRect();
      return {
        label: el.getAttribute('aria-label') || el.dataset.kind || 'card',
        left: r.left,
        top: r.top,
        right: r.right,
        bottom: r.bottom,
        width: r.width,
        height: r.height,
      };
    }).filter((r) => r.width > 1 && r.height > 1);

    const collisions: Array<{ a: string; b: string; area: number }> = [];
    for (let i = 0; i < rects.length; i++) {
      for (let j = i + 1; j < rects.length; j++) {
        const a = rects[i];
        const b = rects[j];
        const ix = Math.max(0, Math.min(a.right, b.right) - Math.max(a.left, b.left));
        const iy = Math.max(0, Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top));
        if (ix > 4 && iy > 4) {
          collisions.push({ a: a.label, b: b.label, area: Math.round(ix * iy) });
        }
      }
    }
    return collisions;
  });
  expect(overlaps).toEqual([]);

  // Hover opacity invariance: hovered and sibling cards stay opacity === 1.
  // Pick a point that hit-tests to a card and is stable across two frames.
  // Auto-framing can leave the first DOM card partly above the viewport, where
  // the filter bar intercepts pointer events; Playwright's actionability retry
  // would then hover the bar, not the card, until the test times out. Moving
  // the pointer to the verified point avoids that retry while still requiring
  // a real hit-test against the card.
  const findHoverPoint = () => workbench.evaluate((root) => {
    const candidates = Array.from(root.querySelectorAll<HTMLElement>('.k-workbench-card'));
    for (const card of candidates) {
      const rect = card.getBoundingClientRect();
      const x = rect.left + rect.width / 2;
      const y = rect.top + Math.min(rect.height / 2, 20);
      const hit = document.elementFromPoint(x, y);
      if (hit && card.contains(hit)) return { x, y };
    }
    return null;
  });
  let hoverPoint: { x: number; y: number } | null = null;
  for (let attempt = 0; attempt < 50 && !hoverPoint; attempt++) {
    const candidate = await findHoverPoint();
    if (candidate) {
      await page.waitForTimeout(60);
      const stable = await findHoverPoint();
      if (stable && Math.abs(stable.x - candidate.x) < 1 && Math.abs(stable.y - candidate.y) < 1) {
        hoverPoint = stable;
        break;
      }
    } else {
      await page.waitForTimeout(100);
    }
  }
  expect(hoverPoint).not.toBeNull();
  await page.mouse.move(hoverPoint!.x, hoverPoint!.y);
  await page.waitForTimeout(100);
  const cardOpacities = await workbench.evaluate((root) =>
    Array.from(root.querySelectorAll<HTMLElement>('.k-workbench-card')).map((el) => ({
      label: el.getAttribute('aria-label') || 'card',
      opacity: getComputedStyle(el).opacity,
    })),
  );
  for (const item of cardOpacities) {
    expect(item.opacity, `${item.label} opacity during hover`).toBe('1');
  }

  // Zoomed-out overview (<= 50%) retains molecule bond distance (Å) visibly.
  const zoomOutBtn = workbench.getByRole('button', { name: 'Zoom out' });
  const zoomReadout = workbench.locator('.k-workbench-zoom');
  for (let i = 0; i < 8; i++) {
    const pctText = (await zoomReadout.innerText()).replace('%', '').trim();
    if (Number.parseInt(pctText, 10) <= 50) break;
    await zoomOutBtn.click();
  }
  const finalPct = Number.parseInt(((await zoomReadout.innerText()).replace('%', '').trim()), 10);
  expect(finalPct).toBeLessThanOrEqual(50);
  await expect(workbench.locator('.k-workbench-viewport')).toHaveAttribute('data-zoom-tier', 'overview');

  const moleculeCard = workbench.locator('.k-workbench-card[data-kind="molecule"]').first();
  await expect(moleculeCard).toBeVisible();
  const moleculeBondInfo = await moleculeCard.evaluate((card) => {
    const text = card.textContent ?? '';
    const match = /\d+(?:\.\d+)?\s*Å/.exec(text);
    const matchingEl = Array.from(card.querySelectorAll<HTMLElement>('p, dt, dd, span')).find((el) =>
      /\d+(?:\.\d+)?\s*Å/.test(el.textContent ?? ''),
    );
    const style = matchingEl ? getComputedStyle(matchingEl) : null;
    const rect = matchingEl ? matchingEl.getBoundingClientRect() : null;
    return {
      hasBondText: Boolean(match),
      bondText: match?.[0] ?? null,
      display: style?.display ?? null,
      opacity: style?.opacity ?? null,
      width: rect?.width ?? 0,
      height: rect?.height ?? 0,
    };
  });
  expect(moleculeBondInfo.hasBondText).toBe(true);
  expect(moleculeBondInfo.display).not.toBe('none');
  expect(moleculeBondInfo.opacity).toBe('1');
  expect(moleculeBondInfo.width).toBeGreaterThan(0);
  expect(moleculeBondInfo.height).toBeGreaterThan(0);
  expect(pageErrors).toEqual([]);
});

test('Workbench auto-frames off-screen saved cameras and Fit keeps top cards inside viewport', async ({ page }) => {
  await mockApi(page, {
    authenticated: true,
    loops: 4,
    jobs: 12,
    obligations: 2,
    workbenchView: {
      view_revision: 5,
      view: { camera: { x: -4500, y: -4500, zoom: 0.82 }, selected: [], view_mode: 'canvas' },
    },
  });
  await page.goto('/');
  const workbench = page.locator('[data-testid="workbench"]:visible').first();
  await expect(workbench).toBeVisible();

  await expect.poll(async () => workbench.evaluate((root) => {
    const vp = root.querySelector<HTMLElement>('.k-workbench-viewport');
    if (!vp) return 0;
    const vr = vp.getBoundingClientRect();
    return Array.from(root.querySelectorAll<HTMLElement>('.k-workbench-card')).filter((el) => {
      const r = el.getBoundingClientRect();
      const ix = Math.max(0, Math.min(vr.right, r.right) - Math.max(vr.left, r.left));
      const iy = Math.max(0, Math.min(vr.bottom, r.bottom) - Math.max(vr.top, r.top));
      return ix >= 20 && iy >= 20;
    }).length;
  }), { timeout: 15_000 }).toBeGreaterThanOrEqual(4);

  await workbench.getByTestId('workbench-canvas-controls').getByRole('button', { name: 'Fit' }).click();
  await page.waitForTimeout(120);
  const topClipCheck = await workbench.evaluate((root) => {
    const vp = root.querySelector<HTMLElement>('.k-workbench-viewport');
    if (!vp) return { count: 0, minTopOffset: -999, minLeftOffset: -999 };
    const vr = vp.getBoundingClientRect();
    const cards = Array.from(root.querySelectorAll<HTMLElement>('.k-workbench-card')).map((el) => el.getBoundingClientRect());
    const minTopOffset = Math.min(...cards.map((r) => r.top - vr.top));
    const minLeftOffset = Math.min(...cards.map((r) => r.left - vr.left));
    return { count: cards.length, minTopOffset, minLeftOffset };
  });
  expect(topClipCheck.count).toBeGreaterThanOrEqual(4);
  expect(topClipCheck.minTopOffset).toBeGreaterThanOrEqual(0);
  expect(topClipCheck.minLeftOffset).toBeGreaterThanOrEqual(0);
});

test('Copilot drawer resizes horizontally and stays inside the viewport', async ({ page }) => {
  await mockApi(page, { loops: 2, jobs: 2, obligations: 1 , authenticated: true });
  await page.goto('/');
  await page.getByRole('button', { name: /Inspector/ }).first().click();
  await page.getByRole('tab', { name: 'Copilot' }).click();

  const panel = page.getByRole('tabpanel', { name: 'Copilot' });
  await expect(panel).toBeVisible();

  const separator = page.getByRole('separator', { name: 'Resize Copilot' });
  await expect(separator).toBeVisible();
  await separator.focus();
  const before = Number(await separator.getAttribute('aria-valuenow'));
  await page.keyboard.press('ArrowLeft');
  await expect.poll(async () => Number(await separator.getAttribute('aria-valuenow'))).toBeGreaterThan(before);

  await page.setViewportSize({ width: 390, height: 844 });
  await expect(separator).toBeHidden();
  const box = await panel.boundingBox();
  expect(box).not.toBeNull();
  expect(box!.width).toBeLessThanOrEqual(390);
});
