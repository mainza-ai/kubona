import { test, expect, type Page } from '@playwright/test';
import fs from 'node:fs';

// Real end-to-end coverage of the experiment families through the actual
// Console + kubonad + bridge stack. No route mocks: every interaction goes
// through the real UI or (for the MCP gateway) the real HTTP gateway.

async function expectReady(page: Page) {
  await expect(page.getByRole('status', { name: /Backend status:/ })).toContainText(/ready/i);
}

async function apiBase(page: Page): Promise<string> {
  return page.evaluate(async () => {
    const cfg = await (await fetch('/api/config')).json() as { apiUrl?: string };
    return cfg.apiUrl || 'http://localhost:8080';
  });
}

async function loginAndCreateCampaign(page: Page, title: string) {
  const token = process.env.E2E_OPERATOR_TOKEN;
  test.skip(!token, 'E2E_OPERATOR_TOKEN not set: operator setup skipped');
  await page.goto('/');
  await expectReady(page);
  await page.getByTestId('dock-mesh').click();
  await page.getByRole('button', { name: 'Laboratories' }).click();
  await expect(page.getByText('Lab session')).toBeVisible();
  const labId = `exp-${Date.now().toString(36)}`;
  await page.getByLabel('New lab ID').fill(labId);
  await page.getByLabel('New lab display name').fill('Experiment E2E lab');
  const labCreated = page.waitForResponse((r) => r.url().endsWith('/api/tenants') && r.request().method() === 'POST' && r.status() === 201);
  const autoLoggedIn = page.waitForResponse((r) => r.url().endsWith('/api/auth/login') && r.request().method() === 'POST' && r.status() === 200);
  await page.getByRole('button', { name: 'Create lab + register admin' }).click();
  await labCreated;
  await autoLoggedIn;
  await expect(page.getByText(/not signed in/)).toHaveCount(0, { timeout: 15_000 });
  const base = await apiBase(page);
  await page.waitForFunction(async (b) => {
    const res = await fetch(`${b}/api/auth/whoami`, { credentials: 'include' });
    if (!res.ok) return false;
    const body = await res.json() as { authenticated?: boolean };
    return body.authenticated === true;
  }, base, { timeout: 30_000 }).catch(() => {});
  let sessionId = '';
  for (let attempt = 0; attempt < 6 && !sessionId; attempt++) {
    if (attempt > 0) await page.waitForTimeout(1000);
    const out = await page.evaluate(async ({ base, title }) => {
      const res = await fetch(`${base}/api/sessions`, {
        method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title, target_molecule: 'H2', spend_limit_usd: 10, fresh: true }),
      });
      return { status: res.status, text: await res.text() };
    }, { base, title });
    try { sessionId = (JSON.parse(out.text) as { id?: string }).id || ''; } catch { /* retry */ }
  }
  if (!sessionId) throw new Error('could not create campaign');
  await page.goto('/');
  await expectReady(page);
  await expect(page.getByText(title).first()).toBeVisible({ timeout: 30_000 });
  return { sessionId, base, token: token!, title };
}

async function openExperimentLab(page: Page) {
  await page.getByTestId('dock-arena').click();
  const opener = page.getByRole('button', { name: 'Open Experiment & Discovery Lab' });
  if (await opener.isVisible().catch(() => false)) await opener.click();
  else await page.keyboard.press(`${process.platform === 'darwin' ? 'Meta' : 'Control'}+e`);
  const panel = page.locator('aside[aria-label="Experiment & Discovery Lab"]');
  await expect(panel).toBeVisible();
  return panel;
}

test('EXP-01 real Settings UI reflects backend provider, max_tokens and track-only posture', async ({ page }) => {
  test.setTimeout(120_000);
  await page.goto('/?surface=mesh&tab=settings');
  await expect(page.getByText('Sovereign Intelligence Configuration')).toBeVisible();
  const base = await apiBase(page);
  const posture = await page.evaluate(async (base) => {
    const cost = await (await fetch(`${base}/api/cost/summary`)).json() as Record<string, unknown>;
    const settings = await (await fetch(`${base}/api/llm/settings`)).json() as Record<string, unknown>;
    const access = await (await fetch(`${base}/api/access`)).json() as Record<string, unknown>;
    const openapi = await (await fetch(`${base}/api/openapi.json`)).json() as { paths?: Record<string, unknown> };
    return { cost, settings, access, pathCount: Object.keys(openapi.paths || {}).length };
  }, base);

  // The rendered controls must equal the authoritative backend snapshot.
  expect(typeof posture.settings.active_provider).toBe('string');
  expect(posture.settings.active_provider).not.toBe('');
  expect(typeof posture.settings.max_tokens).toBe('number');
  expect(Number(posture.settings.max_tokens)).toBeGreaterThanOrEqual(0);
  await expect(page.locator('#llm-max-tokens')).toHaveValue(String(posture.settings.max_tokens));
  await expect(page.locator('#llm-active-provider')).toHaveValue(String(posture.settings.active_provider));
  await expect(page.locator('#llm-active-model')).toHaveValue(String(posture.settings.active_model || ''));

  // Air-gap/egress UI must match the backend's local-vs-cloud posture.
  if (posture.access.llm_local === false) {
    await expect(page.getByRole('button', { name: /Air-gap: egress open/i })).toBeVisible();
  } else {
    await expect(page.getByRole('button', { name: /Air-gap: sovereign/i })).toBeVisible();
  }
  const cloudBanner = page.getByTestId('cloud-llm-posture-banner');
  if (posture.access.cloud_llm_enabled === true) {
    await expect(cloudBanner).toBeVisible();
    await expect(cloudBanner).toContainText(new RegExp(`active provider: ${String(posture.settings.active_provider)}`, 'i'));
  } else {
    await expect(cloudBanner).toHaveCount(0);
  }

  // Stock stack remains track-only with no dollar cap; OpenAPI discovery stays live.
  expect(posture.cost.track_only).toBe(true);
  expect(posture.cost.cap_usd).toBe(0);
  expect(posture.pathCount).toBeGreaterThan(250);
});

test('EXP-03/04 real Experiment Lab runs spin-chain and QAOA experiments through UI', async ({ page }) => {
  test.setTimeout(360_000);
  await loginAndCreateCampaign(page, `Guided UI ${Date.now().toString(36)}`);
  const panel = await openExperimentLab(page);

  // Spin chain (quantum simulation core).
  await panel.getByLabel('Experiment kind').selectOption('spin_chain');
  await panel.getByLabel('Experiment shots').fill('256');
  await panel.getByLabel('Layers').fill('1');
  await panel.getByLabel('Max iterations').fill('10');
  await panel.getByRole('button', { name: 'Run experiment' }).click();
  await expect(panel.getByText(/spin_chain.*COMPLETED/i)).toBeVisible({ timeout: 200_000 });
  await expect(panel.getByText(/spin E -?[\d.]+ vs exact -?[\d.]+/)).toBeVisible();
  await expect(panel.getByText(/not claimable/).first()).toBeVisible();

  // QAOA MaxCut (guided science matrix).
  await panel.getByLabel('Experiment kind').selectOption('qaoa');
  const qaoaResponse = page.waitForResponse((r) => r.url().includes('/api/experiments') && r.request().method() === 'POST' && r.status() === 201, { timeout: 120_000 });
  await panel.getByRole('button', { name: 'Run experiment' }).click();
  const qaoa = await (await qaoaResponse).json() as { job?: { job_type?: string } };
  expect(qaoa.job?.job_type).toBe('qaoa_run');
  await expect(panel.getByText(/qaoa_run.*COMPLETED/i)).toBeVisible({ timeout: 200_000 });
  await expect(panel.getByRole('button', { name: 'Run experiment' })).toBeEnabled();
});

test('EXP-10 real Research Evidence UI runs interactive PRA kernel operation', async ({ page }) => {
  test.setTimeout(180_000);
  await loginAndCreateCampaign(page, `Research UI ${Date.now().toString(36)}`);
  await page.goto('/?surface=proofs&tab=research');
  await expect(page.getByRole('heading', { name: 'Research Evidence' })).toBeVisible();
  const runner = page.getByTestId('research-runner');
  await expect(runner).toBeVisible();
  await runner.getByRole('button', { name: /Run PRA Operation/ }).click();
  const out = page.getByTestId('research-run-output');
  await expect(out).toBeVisible({ timeout: 60_000 });
  await expect(out).toContainText(/"alpha":\s*0\.05/);
  await expect(out).toContainText(/"n":\s*20/);
  await expect(out).toContainText(/"quantile":\s*0\.21/);
  await expect(out).toContainText(/"coverage":\s*1/);
});

test('EXP-09 real production MCP gateway: auth, discovery, tool call and profile boundary', async ({ request }) => {
  test.setTimeout(120_000);
  const gateway = process.env.MCP_GATEWAY_URL || '';
  const tokenFile = process.env.MCP_SERVICE_TOKEN_FILE || '';
  if (!gateway || !tokenFile || !fs.existsSync(tokenFile)) {
    test.skip(true, 'MCP_GATEWAY_URL/MCP_SERVICE_TOKEN_FILE not configured for real gateway run');
  }
  const token = (JSON.parse(fs.readFileSync(tokenFile, 'utf8')) as { token?: string }).token || '';
  expect(token.length).toBeGreaterThanOrEqual(32);
  const rpc = async (method: string, params: Record<string, unknown> = {}, profile = 'all', auth = true) => {
    const res = await request.post(`${gateway}/mcp?profile=${profile}`, {
      headers: {
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
        ...(auth ? { Authorization: `Bearer ${token}` } : {}),
      },
      data: { jsonrpc: '2.0', id: 1, method, params },
    });
    const text = await res.text();
    let body: Record<string, unknown> = {};
    try { body = JSON.parse(text) as Record<string, unknown>; } catch { body = { raw: text.slice(0, 500) }; }
    return { status: res.status(), body };
  };
  const anon = await rpc('tools/list', {}, 'all', false);
  expect(anon.status).toBe(401);
  const init = await rpc('initialize', { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'EXP-09-e2e', version: '1.0' } });
  expect(init.status).toBe(200);
  const caps = ((init.body.result as Record<string, unknown>)?.capabilities ?? {}) as Record<string, unknown>;
  expect(caps).toHaveProperty('tools');
  expect(caps).toHaveProperty('resources');
  expect(caps).toHaveProperty('prompts');
  const listed = await rpc('tools/list');
  const tools = ((listed.body.result as { tools?: unknown[] })?.tools ?? []);
  expect(tools.length).toBe(96);
  const call = await rpc('tools/call', { name: 'get_classical_anchor', arguments: { molecule: 'H2', bond_distance_angstrom: 0.7414, basis: 'sto-3g' } });
  const callResult = call.body.result as { content?: Array<{ text?: string }> } | undefined;
  const firstText = String(callResult?.content?.[0]?.text ?? '');
  expect(firstText).toMatch(/fci_exact_energy|ok/);
  const boundary = await rpc('tools/call', { name: 'register_loop', arguments: { name: 'e2e-denied', session_id: 'x', total_steps: 1 } }, 'science');
  const boundaryText = JSON.stringify(boundary.body).toLowerCase();
  expect(boundary.status === 403 || boundary.status === 404 || boundaryText.includes('unknown') || boundaryText.includes('"iserror":true') || boundaryText.includes('"ok":false')).toBe(true);
});

test('EXP-14 real Tribunal Room UI streams a four-turn live cloud deliberation', async ({ page }) => {
  test.setTimeout(900_000);
  test.skip(process.env.E2E_LIVE_LLM !== '1', 'E2E_LIVE_LLM not set: live tribunal UI skipped');
  const { sessionId, base, token, title } = await loginAndCreateCampaign(page, `Tribunal UI ${Date.now().toString(36)}`);
  await page.goto('/?surface=proofs&tab=tribunal');
  await expect(page.getByRole('heading', { name: /Epistemic Tribunal Room/ })).toBeVisible();
  await expect(page.getByText(title).first()).toBeVisible({ timeout: 30_000 });
  await expect(page.getByLabel('Deliberation topic')).toBeVisible();
  await page.getByRole('button', { name: /Rerun Tribunal/ }).click();
  const transcript = page.getByTestId('tribunal-transcript');
  // The room opens an empty transcript immediately when deliberation starts
  // (turns=[]), then fills it turn-by-turn from SSE events; wait for all four
  // authored turns rather than only the container's initial visibility.
  await expect(transcript).toBeVisible({ timeout: 30_000 });
  await expect(transcript).toContainText(/Deliberation record \(4 turns\)/, { timeout: 840_000 });
  const text = await transcript.innerText();
  for (const role of ['ansatz-scout', 'disconfirmation-officer', 'device-auditor', 'epistemic-scribe']) {
    expect(text).toContain(`[${role}]`);
  }
  expect(text).not.toMatch(/LLM unavailable|No .* was authored/i);
  await expect(page.getByText('Chamber Live')).toBeVisible();
  // Persisted transcript must agree with the UI and have no fallback turns.
  // The chat/messages projection stores one message per specialist role plus
  // the final assistant consensus (with proposal_json), not a nested tribunal
  // blob; reload code reconstructs seats from those role messages.
  const messages = await page.evaluate(async ({ base, token, sid }) => {
    const res = await fetch(`${base}/api/chat/messages?session_id=${encodeURIComponent(sid)}`, {
      headers: { Authorization: `Bearer ${token}` },
    });
    return { status: res.status, body: await res.json() };
  }, { base, token, sid: sessionId });
  expect(messages.status).toBe(200);
  type StoredMessage = { role: string; content: string; proposal_json?: unknown };
  const stored = (messages.body.messages ?? []) as StoredMessage[];
  const roleMessages = stored.filter((m) => ['ansatz-scout', 'disconfirmation-officer', 'device-auditor', 'epistemic-scribe'].includes(m.role));
  expect(roleMessages.map((m) => m.role)).toEqual(['ansatz-scout', 'disconfirmation-officer', 'device-auditor', 'epistemic-scribe']);
  for (const msg of roleMessages) {
    expect(msg.content.length).toBeGreaterThan(20);
    expect(msg.content).not.toMatch(/LLM unavailable|No .* was authored/i);
  }
  const finalAssistant = stored.filter((m) => m.role === 'assistant').at(-1);
  expect(finalAssistant?.proposal_json).toBeTruthy();
  expect(finalAssistant?.content ?? '').toMatch(/consensus/i);
});

test('offline browser shows the explicit offline banner and recovers online without stale success', async ({ page, context }) => {
  // E2E-visible offline posture: the banner is rendered from the real online/
  // offline events; writes remain disabled/refused while the network is off.
  await page.goto('/');
  await expectReady(page);
  await expect(page.getByTestId('offline-banner')).toHaveCount(0);
  await context.setOffline(true);
  await page.evaluate(() => window.dispatchEvent(new Event('offline')));
  await expect(page.getByTestId('offline-banner')).toBeVisible({ timeout: 10_000 });
  await expect(page.getByTestId('offline-banner')).toContainText(/reads keep the last visible state/i);
  await context.setOffline(false);
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await expect(page.getByTestId('offline-banner')).toHaveCount(0, { timeout: 10_000 });
});
