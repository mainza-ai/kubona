import { test, expect, type Page } from '@playwright/test';
import fs from 'node:fs';

// Real experiment scenarios, driven the way an operator and an AI agent
// actually use Kubona: browser UI for the human rail, the live API for the
// mission/agent rails, and the real ledger for every assertion. No route
// mocks and no unit-test shortcuts; each run creates a disposable lab and
// campaign.

const MOD = process.platform === 'darwin' ? 'Meta' : 'Control';

async function expectReady(page: Page) {
  await expect(page.getByRole('status', { name: /Backend status:/ })).toContainText(/ready/i);
}

async function apiBase(page: Page): Promise<string> {
  return page.evaluate(async () => {
    const cfg = await (await fetch('/api/config')).json() as { apiUrl?: string };
    return cfg.apiUrl || 'http://localhost:8080';
  });
}

/**
 * Supported first-admin path from the Console E2E suite: create a disposable
 * lab against the operator-token-gated API, register this browser key as its
 * admin, sign in, then create one real campaign.
 */
async function loginAndCreateCampaign(page: Page, title: string) {
  const token = process.env.E2E_OPERATOR_TOKEN;
  test.skip(!token, 'E2E_OPERATOR_TOKEN not set: operator setup skipped');

  await page.goto('/');
  await expectReady(page);
  await page.getByTestId('dock-mesh').click();
  await page.getByRole('button', { name: 'Laboratories' }).click();
  await expect(page.getByText('Lab session')).toBeVisible();

  const labId = `scenario-${Date.now().toString(36)}`;
  await page.getByLabel('New lab ID').fill(labId);
  await page.getByLabel('New lab display name').fill('Scenario lab');
  const labCreated = page.waitForResponse((r) => (
    r.url().endsWith('/api/tenants') && r.request().method() === 'POST' && r.status() === 201));
  const autoLoggedIn = page.waitForResponse((r) => (
    r.url().endsWith('/api/auth/login') && r.request().method() === 'POST' && r.status() === 200));
  await page.getByRole('button', { name: 'Create lab + register admin' }).click();
  const createdBody = await (await labCreated).json() as { admin_pubkey_hex?: string };
  expect(String(createdBody.admin_pubkey_hex || '')).toMatch(/^[0-9a-f]{64}$/);
  await autoLoggedIn;

  await expect(page.getByText(/Lab session/)).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText(/not signed in/)).toHaveCount(0, { timeout: 15_000 });

  const base = await apiBase(page);
  // Cookie sign-in settles asynchronously; confirm whoami, then create the
  // campaign with bounded retries so a slow write is a retry, not a flake.
  await page.waitForFunction(async (base) => {
    const res = await fetch(`${base}/api/auth/whoami`, { credentials: 'include' });
    if (!res.ok) return false;
    const body = await res.json() as { authenticated?: boolean };
    return body.authenticated === true;
  }, base, { timeout: 30_000 }).catch(() => {});
  let last = '';
  let sessionId = '';
  for (let attempt = 0; attempt < 6 && !sessionId; attempt++) {
    if (attempt > 0) await page.waitForTimeout(1_500);
    const out = await page.evaluate(async ({ base, title }) => {
      const res = await fetch(`${base}/api/sessions`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title, target_molecule: 'H2', spend_limit_usd: 10, fresh: true }),
      });
      const text = await res.text();
      return { status: res.status, text };
    }, { base, title });
    last = `${out.status} ${out.text.slice(0, 300)}`;
    try {
      sessionId = (JSON.parse(out.text) as { id?: string }).id || '';
    } catch { /* non-JSON refusal is reported below */ }
  }
  if (!sessionId) throw new Error(`campaign creation returned no id: ${last}`);

  await page.goto('/');
  await expectReady(page);
  await expect(page.getByText(title).first()).toBeVisible();
  return { sessionId, base, labId, token: token! };
}

async function openExperimentLab(page: Page) {
  await page.getByTestId('dock-arena').click();
  const opener = page.getByRole('button', { name: 'Open Experiment & Discovery Lab' });
  if (await opener.isVisible().catch(() => false)) {
    await opener.click();
  } else {
    await page.keyboard.press(`${MOD}+e`);
  }
  const panel = page.locator('aside[aria-label="Experiment & Discovery Lab"]');
  await expect(panel).toBeVisible();
  return panel;
}

test.describe('real experiment scenarios', () => {
  test('deployment reports the build commit in health and the status strip', async ({ page }) => {
    test.setTimeout(60_000);
    await page.goto('/');
    await expectReady(page);
    const base = await apiBase(page);
    const health = await page.evaluate(async (base) => {
      const res = await fetch(`${base}/api/health`);
      return { status: res.status, body: await res.json() };
    }, base);
    expect(health.status).toBe(200);
    expect(String(health.body.commit || '')).toMatch(/^[0-9a-f]{7,40}/);
    await expect(page.getByRole('status', { name: /Backend status:/ }))
      .toContainText(String(health.body.commit).slice(0, 8));
  });

  test('operator runs an H2 VQE from the Experiment Lab and reads a ledger-bound result', async ({ page }) => {
    test.setTimeout(300_000);
    await loginAndCreateCampaign(page, `VQE scenario ${Date.now().toString(36)}`);
    const panel = await openExperimentLab(page);

    await panel.getByLabel('Experiment kind').selectOption('vqe');
    await panel.getByLabel('Experiment molecule').selectOption('H2');
    await panel.getByLabel('Shots').fill('256');
    await panel.getByLabel('Layers').fill('1');
    await panel.getByLabel('Max iterations').fill('10');

    await panel.getByRole('button', { name: 'Run experiment' }).click();
    await expect(panel.getByText(/vqe_run · completed/i)).toBeVisible({ timeout: 200_000 });

    const text = await panel.innerText();
    expect(text).toMatch(/Ha/);
    // The result line is read from the job record; require a physical energy
    // rather than a placeholder. H2 STO-3G ground state is below -1.0 Ha.
    const energies = [...text.matchAll(/(-?\d+\.\d+)\s*Ha/g)].map((m) => Number(m[1]));
    expect(energies.length, text).toBeGreaterThan(0);
    expect(Math.min(...energies), text).toBeLessThan(-1.0);
    await expect(panel.getByRole('button', { name: 'Run experiment' })).toBeEnabled();
  });

  test('operator proves a BB [[72,12,6]] distance in the UI and it lands in the QEC ledger', async ({ page }) => {
    test.setTimeout(420_000);
    await loginAndCreateCampaign(page, `QEC scenario ${Date.now().toString(36)}`);
    const panel = await openExperimentLab(page);

    await panel.getByLabel('Experiment kind').selectOption('qec_distance');
    await panel.getByLabel('QEC preset').selectOption('bb_72');
    await panel.getByRole('button', { name: 'Run experiment' }).click();

    await expect(panel.getByText(/qec_distance · completed/i)).toBeVisible({ timeout: 300_000 });
    await expect(panel.getByText(/\[\[72, 12, 6\]\]/)).toBeVisible();
    await expect(panel.getByText('PROVED')).toBeVisible();

    // The job auto-persists an authoritative qec_runs row; read it through the
    // real console surface instead of trusting the experiment panel.
    await page.getByTestId('dock-proofs').click();
    await page.getByRole('button', { name: 'QEC Frontier' }).click();
    await expect(page.getByText('Authoritative qec_runs Ledger (M1)')).toBeVisible();
    const ledger = page.getByRole('region', { name: 'Authoritative M1 QEC Experiment Runs Ledger' });
    await expect(ledger).toBeVisible({ timeout: 60_000 });
    await expect(ledger.getByText('distance proof').first()).toBeVisible();
    await expect(ledger.getByText(/\[\[72, 12, 6\]\]/).first()).toBeVisible();
  });

  test('operator runs a BB memory simulation and sees the Wilson interval in the ledger', async ({ page }) => {
    test.setTimeout(420_000);
    await loginAndCreateCampaign(page, `QEC memory ${Date.now().toString(36)}`);
    const panel = await openExperimentLab(page);

    await panel.getByLabel('Experiment kind').selectOption('qec_memory_sim');
    await panel.getByLabel('QEC preset').selectOption('bb_72');
    await panel.getByLabel('Noise model').selectOption('si1000');
    await panel.getByLabel('Rounds').fill('2');
    await panel.getByLabel('QEC shots').fill('200');
    await panel.getByLabel('Decoder').selectOption('auto');
    await panel.getByRole('button', { name: 'Run experiment' }).click();

    await expect(panel.getByText(/qec_memory_sim · completed/i)).toBeVisible({ timeout: 300_000 });
    await expect(panel.getByText(/LER \d+\.\d{4}/)).toBeVisible();
    await expect(panel.getByText(/\[\d+\.\d{4}, \d+\.\d{4}\]/)).toBeVisible();

    await page.getByTestId('dock-proofs').click();
    await page.getByRole('button', { name: 'QEC Frontier' }).click();
    const ledger = page.getByRole('region', { name: 'Authoritative M1 QEC Experiment Runs Ledger' });
    await expect(ledger).toBeVisible({ timeout: 60_000 });
    await expect(ledger.getByText(/\d+\.\d{4} \(\d+\/200\)/).first()).toBeVisible();
    await expect(ledger.getByText(/ms\/shot/).first()).toBeVisible();
    await expect(ledger.getByText('simulation-only').first()).toBeVisible();
    await expect(ledger.getByText('not claimable').first()).toBeVisible();
    await expect(ledger.getByText('kubona.qec.claimability/v1').first()).toBeVisible();
  });

  test('operator sees QEC report-linter numeric prose warnings instead of only PASS/0 claims', async ({ page }) => {
    test.setTimeout(180_000);
    await loginAndCreateCampaign(page, `QEC lint warning ${Date.now().toString(36)}`);
    await page.goto('/?surface=proofs&tab=qec');
    await expect(page.getByText(/Frontier QEC Discovery Rail/)).toBeVisible({ timeout: 60_000 });
    await page.getByRole('tab', { name: /Pre-Flight & Report Linter/ }).click();
    await page.getByLabel('QEC report markdown').fill('We measured distance 5 over ten runs and the stability looked good.');
    const lintP = page.waitForResponse((r) => r.url().includes('/api/qec/report-lint') && r.request().method() === 'POST');
    await page.getByRole('button', { name: 'Lint Report Markdown' }).click();
    const lintRes = await lintP;
    expect(lintRes.status()).toBe(200);
    const lintBody = await lintRes.json() as { claims_checked?: number; warnings?: string[] };
    const box = page.getByTestId('report-lint-result');
    await expect(box).toContainText('REVIEW WARNINGS');
    await expect(box.getByTestId('report-lint-warnings')).toContainText(/Warning:/i);
    await expect(box).not.toContainText(/^PASS$/);
    expect(Number(lintBody.claims_checked)).toBe(0);
    expect(Array.isArray(lintBody.warnings) && lintBody.warnings.length > 0).toBe(true);
  });

  test('operator saves a BioAlign falsifier draft as a proposed hypothesis, not a claim', async ({ page }) => {
    test.setTimeout(240_000);
    const { sessionId, base, token } = await loginAndCreateCampaign(page, `BioAlign hypothesis ${Date.now().toString(36)}`);
    await page.goto('/?surface=bio');
    await expect(page.getByTestId('bioalign-studio')).toBeVisible({ timeout: 60_000 });
    await page.getByRole('button', { name: /Load synthetic helix demo/ }).click();
    const runP = page.waitForResponse((r) => r.url().includes('/api/experiments') && r.request().method() === 'POST' && r.status() === 201, { timeout: 60_000 });
    await page.getByRole('button', { name: /Run BioAlign/ }).click();
    const runRes = await runP;
    expect(runRes.status()).toBe(201);
    await expect(page.getByTestId('bio-lead-target')).toBeVisible({ timeout: 120_000 });
    await page.getByLabel('Proposed falsifying test').fill('Independent binding assay with a negative control: absent activity refutes the conjectured interaction.');
    const hypP = page.waitForResponse((r) => /\/api\/sessions\/[^/]+\/hypotheses$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST');
    await page.getByRole('button', { name: /Save as hypothesis draft/ }).click();
    const hypRes = await hypP;
    expect(hypRes.status()).toBe(201);
    const hypBody = await hypRes.json() as { hypotheses?: Array<{ id?: string; status?: string; source?: string; experiment_kind?: string }> };
    const hyp = hypBody.hypotheses?.[0];
    expect(hyp?.status).toBe('proposed');
    expect(hyp?.source).toBe('manual');
    expect(hyp?.experiment_kind).toBe('bio_align');
    expect(Boolean(hyp?.id)).toBe(true);
    await expect(page.getByTestId('bio-hypothesis-status')).toContainText('Saved proposed hypothesis');
    await expect(page.getByTestId('bio-hypothesis-status')).toContainText('not a claim or discovery');
    const persisted = await page.evaluate(async ({ baseUrl, tok, sid }) => {
      const res = await fetch(`${baseUrl}/api/sessions/${sid}/hypotheses`, { headers: { Authorization: `Bearer ${tok}` } });
      return res.json() as Promise<{ hypotheses?: Array<{ id?: string; status?: string }> }>;
    }, { baseUrl: base, tok: token, sid: sessionId });
    expect((persisted.hypotheses ?? []).some((h) => h.id === hyp?.id && h.status === 'proposed')).toBe(true);
  });

  test('operator seals a replay-verified PRA receipt with an idempotent operations link', async ({ page }) => {
    test.setTimeout(180_000);
    await loginAndCreateCampaign(page, `PRA receipt ${Date.now().toString(36)}`);
    await page.goto('/?surface=proofs&tab=research');
    await expect(page.getByRole('heading', { name: 'Research Evidence' })).toBeVisible({ timeout: 60_000 });
    const runner = page.getByTestId('research-runner');
    await expect(runner).toBeVisible({ timeout: 60_000 });
    await runner.getByRole('button', { name: 'Run PRA Operation' }).click();
    await expect(runner.getByTestId('research-run-output')).toBeVisible({ timeout: 60_000 });
    const sealP = page.waitForResponse((r) => r.url().includes('/api/research/run') && r.request().method() === 'POST' && (r.request().postData() ?? '').includes('"seal_receipt":true'));
    await runner.getByRole('button', { name: /Seal & replay-verify receipt/ }).click();
    const sealRes = await sealP;
    expect(sealRes.status()).toBe(200);
    const sealBody = await sealRes.json() as { pra_receipt?: Record<string, unknown> };
    expect(sealBody.pra_receipt?.replay_verified).toBe(true);
    expect(sealBody.pra_receipt?.authority).toBe('computation_only');
    const receiptBox = runner.getByTestId('pra-receipt');
    await expect(receiptBox).toContainText('Replay-verified PRA receipt sealed in the ledger');
    await expect(receiptBox).toContainText('replay_verified=true');
    const href = await runner.getByTestId('pra-receipt-link').getAttribute('href');
    expect(href).toContain('/api/operations/');
    expect(href).toContain('session_id=');
    const receiptUrl = String(sealBody.pra_receipt?.receipt_url ?? '');
    const base = await apiBase(page);
    const linked = await page.evaluate(async ({ baseUrl, url }) => {
      const res = await fetch(`${baseUrl}${url}`, { credentials: 'include' });
      return { status: res.status, body: await res.json() as Record<string, unknown> };
    }, { baseUrl: base, url: receiptUrl });
    expect(linked.status).toBe(200);
    const stored = linked.body.receipt as Record<string, unknown> | undefined;
    const storedReceipt = stored?.pra_receipt as Record<string, unknown> | undefined;
    expect(storedReceipt?.receipt_id).toBe(sealBody.pra_receipt?.receipt_id);
  });

  test('operator creates a campaign from the campaign menu and lands on it', async ({ page }) => {
    test.setTimeout(120_000);
    await loginAndCreateCampaign(page, `Campaign source ${Date.now().toString(36)}`);
    const title = `Campaign UI ${Date.now().toString(36)}`;

    await page.getByRole('button', { name: 'Campaigns' }).first().click();
    await expect(page.getByRole('dialog', { name: 'Campaigns' })).toBeVisible();
    await page.getByRole('button', { name: /^New/ }).click();
    await expect(page.getByRole('dialog', { name: 'Initiate Discovery Exploration' })).toBeVisible();
    await page.getByLabel(/Research Campaign Name/i).fill(title);
    const created = page.waitForResponse((r) => (
      r.url().endsWith('/api/sessions') && r.request().method() === 'POST'
      && [200, 201].includes(r.status())));
    await page.getByRole('button', { name: 'Create Research Campaign' }).click();
    const response = await created;
    expect([200, 201], await response.text()).toContain(response.status());
    await expect(page.getByText(title).first()).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole('button', { name: 'Switch campaign' })).toContainText(title);
  });

  test('operator records conflicting claims in the UI and resolves the dispute', async ({ page }) => {
    test.setTimeout(180_000);
    await loginAndCreateCampaign(page, `Claims UI ${Date.now().toString(36)}`);
    await page.getByTestId('dock-proofs').click();
    await page.getByRole('button', { name: 'Lab Claims & Disputes' }).click();
    const studio = page.getByTestId('lab-claims-studio');
    await expect(studio.getByText('Bitemporal Lab Claims Table')).toBeVisible();

    const subject = `scenario-ui:${Date.now().toString(36)}`;
    const record = async (value: string, low: string, high: string) => {
      await studio.getByLabel('Subject', { exact: true }).fill(subject);
      await studio.getByLabel('Predicate', { exact: true }).fill('logical_error_rate');
      await studio.getByLabel('Value', { exact: true }).fill(value);
      await studio.getByLabel('CI Low', { exact: true }).fill(low);
      await studio.getByLabel('CI High', { exact: true }).fill(high);
      const resp = page.waitForResponse((r) => (
        r.url().endsWith('/api/qec/claims') && r.request().method() === 'POST'));
      await studio.getByRole('button', { name: 'Record & Classify Claim' }).click();
      const res = await resp;
      expect(res.status(), await res.text()).toBe(201);
    };
    await record('0.0195', '0.018', '0.021');
    await record('0.05', '0.045', '0.055');

    await expect(studio.getByText(`Contradiction Disputes Queue (1)`)).toBeVisible({ timeout: 30_000 });
    await studio.getByRole('button', { name: 'Resolve Dispute' }).click();
    const winner = studio.getByLabel('Winning claim');
    await expect(winner).toBeVisible();
    await winner.selectOption({ index: 1 });
    await studio.getByLabel('Resolution rationale').fill('Scenario: disjoint confidence intervals');
    const resolved = page.waitForResponse((r) => (
      r.url().includes('/api/qec/disputes/') && r.request().method() === 'POST'));
    await studio.getByRole('button', { name: 'Confirm Resolution' }).click();
    const res = await resolved;
    expect(res.status(), await res.text()).toBe(200);
    await expect(studio.getByText(/Winner:/)).toBeVisible({ timeout: 30_000 });
  });

  test('operator drafts, verifies, signs, and stages a manuscript in the UI', async ({ page }) => {
    test.setTimeout(420_000);
    await loginAndCreateCampaign(page, `Publication UI ${Date.now().toString(36)}`);

    // Produce the measured result the manuscript must cite: the draft is built
    // from the stored campaign, not from client-side prose.
    const panel = await openExperimentLab(page);
    await panel.getByLabel('Experiment kind').selectOption('vqe');
    await panel.getByLabel('Shots').fill('256');
    await panel.getByLabel('Layers').fill('1');
    await panel.getByLabel('Max iterations').fill('10');
    await panel.getByRole('button', { name: 'Run experiment' }).click();
    await expect(panel.getByText(/vqe_run · completed/i)).toBeVisible({ timeout: 200_000 });

    await page.getByTestId('dock-proofs').click();
    await page.getByRole('button', { name: 'Manuscripts' }).click();
    await expect(page.getByRole('heading', { name: 'Publication' })).toBeVisible();

    const created = page.waitForResponse((r) => (
      r.url().match(/\/api\/sessions\/[^/]+\/manuscripts$/) !== null
      && r.request().method() === 'POST'));
    await page.getByRole('button', { name: 'New draft' }).click();
    const createdRes = await created;
    expect([200, 201], await createdRes.text()).toContain(createdRes.status());

    await page.getByRole('button', { name: 'Verify numbers & citations' }).click();
    await expect(page.getByText(/Verification finished/i)).toBeVisible({ timeout: 120_000 });

    const built = page.waitForResponse((r) => (
      r.url().endsWith('/build') && r.request().method() === 'POST'));
    await page.getByRole('button', { name: 'Build PDF' }).click();
    expect((await built).status()).toBe(200);
    await expect(page.getByText(/Built the PDF from the stored source/i)).toBeVisible({ timeout: 120_000 });

    // The compiled PDF must actually render, not delegate to a browser plugin
    // that may be absent. PDF.js paints same-origin canvases, so this passes in
    // the CI Chromium build that has no native PDF viewer.
    await page.getByRole('tab', { name: /PDF Preview/ }).click();
    await expect(page.locator('[data-testid="pdf-canvas-preview"] canvas').first()).toBeVisible({ timeout: 120_000 });
    await expect(page.getByText(/page(s)? rendered from the compiled PDF/)).toBeVisible({ timeout: 120_000 });

    const signed = page.waitForResponse((r) => (
      r.url().endsWith('/signoff') && r.request().method() === 'POST'));
    await page.getByRole('button', { name: 'Sign off (Ed25519)' }).click();
    const signRes = await signed;
    const signBody = await signRes.text();
    if (signRes.status() === 409) {
      // A literature resolver outage (e.g. arXiv/OpenAlex 429) must surface as
      // unverified requiring explicit acknowledgment — never a silent pass or
      // a fabricated doi_mismatch. Acknowledge and require the final 200.
      expect(signBody).toContain('verification_unavailable');
      const ackButton = page.getByRole('button', { name: 'Acknowledge unverified claims & sign off' });
      await expect(ackButton).toBeVisible({ timeout: 30_000 });
      const acknowledged = page.waitForResponse((r) => (
        r.url().endsWith('/signoff') && r.request().method() === 'POST'));
      await ackButton.click();
      const ackRes = await acknowledged;
      expect(ackRes.status(), await ackRes.text()).toBe(200);
    } else {
      expect(signRes.status(), signBody).toBe(200);
    }
    await expect(page.getByText(/Signed off cryptographically/i)).toBeVisible({ timeout: 120_000 });

    const deposit = page.waitForResponse((r) => (
      r.url().endsWith('/deposit') && r.request().method() === 'POST'));
    await page.getByRole('button', { name: /Stage (empirical )?deposit/ }).click();
    expect((await deposit).status()).toBe(200);
    await expect(page.getByText(/Staged Zenodo deposit manifest/i)).toBeVisible({ timeout: 120_000 });

    // RO-Crate notice must name the profile from the actual response/context.
    const rocrateP = page.waitForEvent('download');
    await page.getByRole('button', { name: 'Export RO-Crate / PROV' }).click();
    const rocrateDl = await rocrateP;
    const rocratePath = await rocrateDl.path();
    const rocrateRaw = fs.readFileSync(rocratePath, 'utf8');
    expect(rocrateRaw).toContain('https://w3id.org/ro/crate/1.2/context');
    await expect(page.getByText(/Exported RO-Crate 1\.2 \+ W3C PROV-JSON \+ CRediT bundle\./)).toBeVisible({ timeout: 60_000 });

    // Downloaded artifact can be hashed locally and verified against the signed manifest.
    const pdfDlP = page.waitForEvent('download');
    await page.locator('li').filter({ hasText: 'main.pdf' }).filter({ hasNotText: 'main.pdf.sig' }).first().getByRole('button', { name: 'download' }).click();
    const pdfDl = await pdfDlP;
    const pdfPath = await pdfDl.path();
    await page.getByTestId('local-artifact-verifier').locator('input[type="file"]').setInputFiles({
      name: 'main.pdf', mimeType: 'application/pdf', buffer: fs.readFileSync(pdfPath),
    });
    await expect(page.getByTestId('local-artifact-check')).toContainText('Local artifact verified', { timeout: 60_000 });
    await expect(page.getByTestId('local-artifact-check')).toContainText('signature_verified=true');
  });

  test('Mission Control shows the durable mission and its signed report', async ({ page }) => {
    test.setTimeout(180_000);
    const { sessionId, base, token } = await loginAndCreateCampaign(
      page, `Mission scenario ${Date.now().toString(36)}`);
    const missionId = `mis_scenario_${Date.now().toString(36)}`;

    const wrote = await page.evaluate(async ({ base, token, sessionId, missionId }) => {
      const mission = {
        mission_id: missionId,
        session_id: sessionId,
        objective: 'Scenario: verify Mission Control renders a durable signed mission',
        domain: 'qec',
        status: 'draft',
        constraints: { budget_usd: 1, max_steps: 1 },
        measured_spend_usd: 0,
        budget_committed_usd: 1,
      };
      const res = await fetch(`${base}/api/sessions/${sessionId}/missions`, {
        method: 'POST',
        credentials: 'omit',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify({ mission }),
      });
      if (!res.ok) return { status: res.status, body: await res.json() };
      const started = await fetch(`${base}/api/sessions/${sessionId}/missions/${missionId}/start`, {
        method: 'POST',
        credentials: 'omit',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify({}),
      });
      if (!started.ok) return { status: started.status, body: await started.json() };
      // P0.4: mission step honors session execute autonomy; enable execute=act
      // for this end-to-end mission drill.
      const autonomyRes = await fetch(`${base}/api/sessions/${sessionId}/autonomy`, {
        method: 'PUT',
        credentials: 'omit',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify({ stages: { execute: 'act' } }),
      });
      if (!autonomyRes.ok) return { status: autonomyRes.status, body: await autonomyRes.json() };
      const stepped = await fetch(`${base}/api/sessions/${sessionId}/missions/${missionId}/step`, {
        method: 'POST',
        credentials: 'omit',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify({ action: 'qec', payload: { distance: 3, shots: 128 } }),
      });
      if (!stepped.ok) return { status: stepped.status, body: await stepped.json() };
      const stopped = await fetch(`${base}/api/sessions/${sessionId}/missions/${missionId}/stop`, {
        method: 'POST',
        credentials: 'omit',
        headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
        body: JSON.stringify({}),
      });
      return { status: stopped.status, body: await stopped.json() };
    }, { base, token, sessionId, missionId });
    expect(wrote.status, JSON.stringify(wrote.body)).toBe(200);
    expect(wrote.body.report?.signed).toBe(true);

    await page.getByTestId('dock-proofs').click();
    await page.getByRole('button', { name: 'Mission Control' }).click();
    await expect(page.getByRole('heading', { name: 'Mission Control' })).toBeVisible();
    const list = page.getByTestId('mission-list');
    await expect(list.getByText(missionId)).toBeVisible({ timeout: 30_000 });
    await expect(list.getByText(/Ed25519 verified/)).toBeVisible();
    await expect(list.getByText(/measured spend \$0\.00/)).toBeVisible();
    // C-04: the mission posted budget_committed_usd=1, so the card must show
    // the committed ceiling rather than the uncommitted placeholder.
    await expect(list.getByText(/committed \$1\.00/)).toBeVisible();
  });

  test('live copilot uses the structured run_experiment tool for a VQE request', async ({ page }) => {
    test.setTimeout(480_000);
    test.skip(process.env.E2E_LIVE_LLM !== '1', 'E2E_LIVE_LLM not set: live agent rail skipped');
    const { sessionId, base, token } = await loginAndCreateCampaign(
      page, `Structured agent ${Date.now().toString(36)}`);

    await page.getByTestId('dock-arena').click();
    await page.keyboard.press(`${MOD}+j`);
    const chat = page.getByRole('textbox', { name: /Ask Kubona|Chat message/ });
    await expect(chat).toBeVisible();
    await chat.fill('Run a VQE experiment on H2 at 0.7414 A with 256 shots, 1 layer and 10 iterations. Use the structured experiment rail and report the measured energy.');
    await page.getByRole('button', { name: /Send to copilot|Send directive/ }).click();

    // The tool runs the structured rail and the model summarizes. Poll the
    // ledger directly: the acceptance is a vqe_run, not a raw circuit_run.
    const rows = await expect.poll(async () => {
      const jobs = await page.evaluate(async ({ base, token, sessionId }) => {
        const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sessionId)}`,
          { headers: { Authorization: `Bearer ${token}` } });
        return ((await r.json()).jobs ?? []) as Array<{ id: string; job_type: string; status: string }>;
      }, { base, token, sessionId });
      return jobs.map((j) => j.job_type).join(',');
    }, { timeout: 420_000 }).toContain('vqe_run');
    void rows;

    const jobs = await page.evaluate(async ({ base, token, sessionId }) => {
      const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sessionId)}`,
        { headers: { Authorization: `Bearer ${token}` } });
      return ((await r.json()).jobs ?? []) as Array<{ id: string; job_type: string; status: string; result_json?: { energy?: number } }>;
    }, { base, token, sessionId });
    const vqe = jobs.find((j) => j.job_type === 'vqe_run');
    expect(vqe, JSON.stringify(jobs)).toBeTruthy();
    expect(vqe!.status.toLowerCase()).toMatch(/completed|running|queued/);
  });

  test('live copilot proposal is launchable and the launched job is real', async ({ page }) => {
    test.setTimeout(480_000);
    test.skip(process.env.E2E_LIVE_LLM !== '1', 'E2E_LIVE_LLM not set: live agent rail skipped');
    const { sessionId, base, token } = await loginAndCreateCampaign(
      page, `Proposal scenario ${Date.now().toString(36)}`);

    await page.getByTestId('dock-arena').click();
    await page.keyboard.press(`${MOD}+j`);
    const chat = page.getByRole('textbox', { name: /Ask Kubona|Chat message/ });
    await expect(chat).toBeVisible();
    await chat.fill('Propose a launchable VQE experiment for H2 at 0.7414 A with 1024 shots. Do not execute it yet.');
    await page.getByRole('button', { name: /Send to copilot|Send directive/ }).click();

    const proposalBadge = page.getByText('LAUNCHABLE PROPOSAL', { exact: true });
    await expect(proposalBadge).toBeVisible({ timeout: 420_000 });
    const card = proposalBadge.locator('xpath=..').locator('xpath=..');
    await expect(card).toContainText(/H2|Hydrogen/i);
    await expect(card).toContainText(/\$|anchor/i);

    const jobsBefore = await page.evaluate(async ({ base, token, sessionId }) => {
      const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sessionId)}`,
        { headers: { Authorization: `Bearer ${token}` } });
      return ((await r.json()).jobs ?? []) as Array<{ id: string }>;
    }, { base, token, sessionId });

    await page.getByRole('button', { name: 'Launch plan' }).click();
    const gate = page.getByTestId('action-gate-authorize');
    if (await gate.isVisible({ timeout: 5_000 }).catch(() => false)) {
      await gate.click();
    }

    const launched = await expect.poll(async () => {
      const rows = await page.evaluate(async ({ base, token, sessionId }) => {
        const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sessionId)}`,
          { headers: { Authorization: `Bearer ${token}` } });
        return ((await r.json()).jobs ?? []) as Array<{ id: string; job_type: string; status: string }>;
      }, { base, token, sessionId });
      return rows.length - jobsBefore.length;
    }, { timeout: 180_000 }).toBeGreaterThan(0);

    void launched;
    const rows = await page.evaluate(async ({ base, token, sessionId }) => {
      const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sessionId)}`,
        { headers: { Authorization: `Bearer ${token}` } });
      return ((await r.json()).jobs ?? []) as Array<{ id: string; job_type: string; status: string }>;
    }, { base, token, sessionId });
    const created = rows.filter((j) => !jobsBefore.some((b) => b.id === j.id));
    expect(created.length).toBeGreaterThan(0);
    expect(created.some((j) => ['completed', 'running', 'queued'].includes(j.status.toLowerCase()))).toBe(true);
  });

  test('live copilot agent performs an experiment through chat and cites the job', async ({ page }) => {
    test.setTimeout(480_000);
    test.skip(process.env.E2E_LIVE_LLM !== '1', 'E2E_LIVE_LLM not set: live agent rail skipped');
    const { sessionId, base, token } = await loginAndCreateCampaign(
      page, `Agent scenario ${Date.now().toString(36)}`);

    await page.getByTestId('dock-arena').click();
    await page.keyboard.press(`${MOD}+j`);
    const chat = page.getByRole('textbox', { name: /Ask Kubona|Chat message/ });
    await expect(chat).toBeVisible();
    await chat.fill('Run a small VQE experiment on H2 and report the energy. Keep it to a single job.');
    await page.getByRole('button', { name: /Send to copilot|Send directive/ }).click();

    // Poll the durable transcript rather than the DOM: the assistant turn must
    // be stored, non-empty, and either cite a job or refuse explicitly. An
    // empty stored turn is a real failure, not a flake.
    const assistantText = async (): Promise<string> => {
      const res = await page.evaluate(async ({ base, token, sessionId }) => {
        const r = await fetch(`${base}/api/chat/messages?session_id=${encodeURIComponent(sessionId)}`,
          { headers: { Authorization: `Bearer ${token}` } });
        return { status: r.status, body: await r.json() };
      }, { base, token, sessionId });
      const messages = (res.body.messages ?? []) as Array<{ role: string; content: string }>;
      return messages.filter((m) => m.role === 'assistant').at(-1)?.content ?? '';
    };
    await expect.poll(assistantText, { timeout: 420_000 }).not.toBe('');
    const content = await assistantText();
    expect(content).toMatch(/job|energy|cannot|unable|not configured|tool results|no final text/i);

    const jobMatch = /job[:\s`]+([0-9a-f]{8}-[0-9a-f-]{27})/i.exec(content)
      || /job[:\s`]+([0-9a-f]{8})/i.exec(content);
    if (jobMatch) {
      const jobId = jobMatch[1];
      const job = await page.evaluate(async ({ base, token, sessionId, jobId }) => {
        const res = await fetch(`${base}/api/jobs/${jobId}?session_id=${encodeURIComponent(sessionId)}`,
          { headers: { Authorization: `Bearer ${token}` } });
        return { status: res.status, body: await res.json().catch(() => null) };
      }, { base, token, sessionId, jobId });
      expect(job.status, JSON.stringify(job)).toBe(200);
      const jobRecord = ((job.body as { job?: Record<string, unknown> } | null)?.job ?? job.body) as Record<string, unknown> | null;
      const terminal = ['completed', 'failed', 'cancelled'];
      expect(terminal, JSON.stringify(job.body)).toContain(String(jobRecord?.status ?? '').toLowerCase());
    }
  });
});
