import { test, expect, type ConsoleMessage, type Page, type Response } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

// Live audit sweep: no route mocks. Every primary surface and tab is opened
// against the real compose stack, the DOM is checked for the error boundary,
// page errors / 5xx responses are recorded, and a screenshot is written to the
// audit directory.

const OUT = process.env.LIVE_AUDIT_DIR || '/tmp/kubona-live-audit';
fs.mkdirSync(path.join(OUT, 'screenshots'), { recursive: true });
fs.mkdirSync(path.join(OUT, 'results'), { recursive: true });

const SURFACES: Array<{ surface: string; tabs: string[] }> = [
  { surface: 'arena', tabs: [''] },
  { surface: 'fleet', tabs: [''] },
  { surface: 'recorder', tabs: [''] },
  { surface: 'manifold', tabs: [''] },
  { surface: 'mesh', tabs: ['', 'tab=mesh', 'tab=guardrails', 'tab=models', 'tab=ledger', 'tab=settings', 'tab=labs'] },
  {
    surface: 'proofs',
    tabs: ['', 'tab=manuscripts', 'tab=qec', 'tab=claims', 'tab=board', 'tab=tribunal', 'tab=gallery', 'tab=circuits', 'tab=research', 'tab=missions', 'tab=manifold'],
  },
];

type Observation = {
  surface: string;
  tab: string;
  url: string;
  errorBoundary: boolean;
  pageErrors: string[];
  consoleErrors: string[];
  serverErrors: string[];
  authErrors: string[];
  clientErrors: string[];
  buttons: number;
  inputs: number;
  screenshot: string;
};

const observations: Observation[] = [];

async function probe(page: Page, surface: string, tab: string): Promise<Observation> {
  const query = [`surface=${surface}`, tab].filter(Boolean).join('&');
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  const serverErrors: string[] = [];
  const authErrors: string[] = [];
  const clientErrors: string[] = [];
  const onPageError = (err: Error) => pageErrors.push(err.message);
  const onConsole = (msg: ConsoleMessage) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text().slice(0, 400));
  };
  const onResponse = (res: Response) => {
    if (res.status() >= 500) serverErrors.push(`${res.status()} ${res.url().slice(0, 200)}`);
    if (res.status() === 401 && res.url().includes('/api/')) authErrors.push(res.url().slice(0, 240));
    if (res.status() >= 400 && res.status() < 500 && res.url().includes('/api/')) clientErrors.push(`${res.status()} ${res.url().slice(0, 220)}`);
  };
  page.on('pageerror', onPageError);
  page.on('console', onConsole);
  page.on('response', onResponse);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`/?${query}`, { waitUntil: 'domcontentloaded' });
  await expect(page.locator('#kubona-main')).toBeVisible();
  await page.waitForLoadState('load').catch(() => {});
  await page.waitForTimeout(600);
  const text = await page.locator('body').innerText().catch(() => '');
  const errorBoundary = /Something broke rendering this view|404 — page not found|This page could not be found/i.test(text);
  const tabName = tab.startsWith('tab=') ? tab.slice(4) : tab;
  const name = `${surface}${tabName ? `-${tabName}` : ''}`.replace(/[^a-z0-9-]/gi, '_');
  const screenshot = path.join(OUT, 'screenshots', `${name}-1440.png`);
  await page.screenshot({ path: screenshot, fullPage: false, animations: 'disabled' });
  const counts = await page.evaluate(() => ({
    buttons: document.querySelectorAll('button').length,
    inputs: document.querySelectorAll('input,select,textarea').length,
  }));
  page.off('pageerror', onPageError);
  page.off('console', onConsole);
  page.off('response', onResponse);
  return {
    surface, tab, url: `/?${query}`, errorBoundary, pageErrors, consoleErrors, serverErrors,
    buttons: counts.buttons, inputs: counts.inputs, screenshot, authErrors, clientErrors,
  };
}

async function signInIfPossible(page: Page): Promise<{ labId: string; sessionId: string } | null> {
  const token = process.env.E2E_OPERATOR_TOKEN;
  if (!token) return null;
  await page.goto('/');
  await expect(page.locator('#kubona-main')).toBeVisible();
  await page.getByTestId('dock-mesh').click();
  await page.getByRole('button', { name: 'Laboratories' }).click();
  await expect(page.getByText('Lab session')).toBeVisible();
  const labId = `live-audit-${Date.now().toString(36)}`;
  await page.getByLabel('New lab ID').fill(labId);
  await page.getByLabel('New lab display name').fill('Live audit lab');
  const labCreated = page.waitForResponse((r) => r.url().endsWith('/api/tenants') && r.request().method() === 'POST' && r.status() === 201);
  const autoLoggedIn = page.waitForResponse((r) => r.url().endsWith('/api/auth/login') && r.request().method() === 'POST' && r.status() === 200);
  await page.getByRole('button', { name: 'Create lab + register admin' }).click();
  const createdBody = await (await labCreated).json() as { admin_pubkey_hex?: string };
  expect(String(createdBody.admin_pubkey_hex || '')).toMatch(/^[0-9a-f]{64}$/);
  await autoLoggedIn;
  await expect(page.getByText(/not signed in/)).toHaveCount(0, { timeout: 15_000 });

  const config = await page.evaluate(async () => (await (await fetch('/api/config')).json()) as { apiUrl?: string });
  const base = config.apiUrl || 'http://localhost:8080';
  let sessionId = '';
  for (let attempt = 0; attempt < 6 && !sessionId; attempt += 1) {
    if (attempt > 0) await page.waitForTimeout(1_200);
    const out = await page.evaluate(async ({ base, title }) => {
      const res = await fetch(`${base}/api/sessions`, {
        method: 'POST', credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title, target_molecule: 'H2', spend_limit_usd: 10, fresh: true }),
      });
      return { status: res.status, text: await res.text() };
    }, { base, title: `Live audit ${Date.now().toString(36)}` });
    try { sessionId = (JSON.parse(out.text) as { id?: string }).id || ''; } catch { /* retry */ }
  }
  if (!sessionId) throw new Error('live audit could not create a campaign');
  await page.goto('/');
  await expect(page.locator('#kubona-main')).toBeVisible();
  return { labId, sessionId };
}

test.describe('live audit: every primary surface', () => {
  test('anonymous local-private boot is quiet across every surface', async ({ page }) => {
    test.setTimeout(300_000);
    const anonymousObservations: Observation[] = [];
    for (const { surface, tabs } of SURFACES) {
      for (const tab of tabs) {
        const obs = await probe(page, surface, tab);
        anonymousObservations.push(obs);
        expect(obs.errorBoundary, `${obs.url} hit the surface error boundary`).toBe(false);
        expect(obs.pageErrors, `${obs.url} page errors`).toEqual([]);
        expect(obs.consoleErrors, `${obs.url} console errors`).toEqual([]);
        expect(obs.authErrors, `${obs.url} unexpected 401s`).toEqual([]);
        expect(obs.serverErrors, `${obs.url} unexpected 5xx`).toEqual([]);
        expect(obs.buttons, `${obs.url} rendered no controls`).toBeGreaterThan(0);
      }
    }
    const report = path.join(OUT, 'results', 'anonymous-surface-sweep.json');
    fs.writeFileSync(report, JSON.stringify(anonymousObservations, null, 2));
    // A clear sign-in CTA remains reachable in the Labs surface even in
    // local-private mode (reads stay open; writes require a lab session).
    await page.goto('/?surface=mesh&tab=labs', { waitUntil: 'domcontentloaded' });
    await expect(page.locator('#kubona-main')).toBeVisible();
    await expect.poll(() => page.locator('body').innerText()).toMatch(/Sign in|Lab session/i);
  });

  test('no surface crashes and every tab is addressable', async ({ page }) => {
    test.setTimeout(300_000);
    const auth = await signInIfPossible(page);
    if (auth) fs.writeFileSync(path.join(OUT, 'results', 'session.json'), JSON.stringify(auth, null, 2));
    await page.goto('/');
    await expect(page.locator('#kubona-main')).toBeVisible();

    for (const { surface, tabs } of SURFACES) {
      for (const tab of tabs) {
        const obs = await probe(page, surface, tab);
        observations.push(obs);
        expect(obs.errorBoundary, `${obs.url} hit the surface error boundary`).toBe(false);
        expect(obs.pageErrors, `${obs.url} page errors`).toEqual([]);
        expect(obs.consoleErrors, `${obs.url} console errors`).toEqual([]);
        expect(obs.authErrors, `${obs.url} unexpected 401s`).toEqual([]);
        expect(obs.serverErrors, `${obs.url} unexpected 5xx`).toEqual([]);
        expect(obs.buttons, `${obs.url} rendered no controls`).toBeGreaterThan(0);
      }
    }
    const report = path.join(OUT, 'results', 'surface-sweep.json');
    fs.writeFileSync(report, JSON.stringify(observations, null, 2));
    // 5xx responses are recorded rather than failed while the audit is running;
    // the report classifies them by route.
    const fiveHundreds = observations.flatMap((o) => o.serverErrors.map((e) => ({ url: o.url, e })));
    fs.writeFileSync(path.join(OUT, 'results', 'server-errors.json'), JSON.stringify(fiveHundreds, null, 2));
    const unauthorised = observations.flatMap((o) => o.authErrors.map((e) => ({ url: o.url, request: e })));
    fs.writeFileSync(path.join(OUT, 'results', 'auth-errors.json'), JSON.stringify(unauthorised, null, 2));
    const clientErrors = observations.flatMap((o) => o.clientErrors.map((e) => ({ url: o.url, request: e })));
    fs.writeFileSync(path.join(OUT, 'results', 'client-errors.json'), JSON.stringify(clientErrors, null, 2));

    // K-09: Mobile 390x844 horizontal-overflow guard across key surfaces.
    await page.setViewportSize({ width: 390, height: 844 });
    for (const mobileUrl of ['/?surface=arena', '/?surface=proofs&tab=manuscripts', '/?surface=proofs&tab=claims', '/?surface=mesh&tab=guardrails']) {
      await page.goto(mobileUrl, { waitUntil: 'domcontentloaded' });
      await expect(page.locator('#kubona-main')).toBeVisible();
      await page.waitForTimeout(350);
      const overflow = await page.evaluate(() => ({
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth,
      }));
      expect(
        overflow.scrollWidth,
        `${mobileUrl} overflowed horizontally at 390x844 (${overflow.scrollWidth}px > ${overflow.innerWidth}px)`,
      ).toBeLessThanOrEqual(overflow.innerWidth + 1);
    }
  });
});
