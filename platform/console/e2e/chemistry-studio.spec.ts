import { test, expect, type Page } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

// Real backend Chemistry Studio regression (no route mocks): the governed
// experiment rail returns lowercase job.status ("completed"); the UI must
// normalize it and render the real SQD/challenger claim ladder + export.
const OUT = process.env.CHEM_E2E_OUT || '';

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
  const labId = `chem-${Date.now().toString(36)}`;
  await page.getByLabel('New lab ID').fill(labId);
  await page.getByLabel('New lab display name').fill('Chemistry real UI lab');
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
  if (!sessionId) throw new Error('could not create campaign for chemistry UI');
  await page.goto('/');
  await expectReady(page);
  await expect(page.getByText(title).first()).toBeVisible({ timeout: 30_000 });
  return { sessionId, base, token: token! };
}

test('Chemistry Studio runs real backend SQD/challenger via UI and renders non-claimable results + QCSchema export', async ({ page }) => {
  test.setTimeout(360_000);
  const { sessionId, base, token } = await loginAndCreateCampaign(page, `Chem UI ${Date.now().toString(36)}`);
  await page.goto('/?surface=chemistry');
  await expect(page.getByRole('heading', { name: /Chemistry Studio/ })).toBeVisible();
  await page.getByRole('button', { name: /Load H2 example/ }).click();
  await expect(page.getByLabel('Geometry data')).toHaveValue(/H 0 0 0; H 0 0 0.7414/);

  // 1. Offline SQD through the governed experiment rail.
  const sqdSubmitted = page.waitForResponse((r) => r.url().includes('/api/experiments') && r.request().method() === 'POST' && r.status() === 201, { timeout: 120_000 });
  await page.getByRole('button', { name: /Run offline SQD/ }).click();
  const sqdBody = await (await sqdSubmitted).json() as { job?: { id?: string; job_type?: string } };
  expect(sqdBody.job?.job_type).toBe('sqd_offline');
  await expect(page.getByText(/completed; result is not claimable/i).first()).toBeVisible({ timeout: 120_000 });
  await expect(page.getByText(/Claimable: claimable=false \(not a claim\)/)).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText(/Measured: measured=true/)).toBeVisible();
  await expect(page.locator('body')).not.toContainText(/ended completed/);

  const jobs = await page.evaluate(async ({ base, token, sid }) => {
    const r = await fetch(`${base}/api/jobs?session_id=${encodeURIComponent(sid)}`, { headers: { Authorization: `Bearer ${token}` } });
    return ((await r.json()).jobs ?? []) as Array<{ id: string; job_type: string; status: string; result_json?: Record<string, unknown> }>;
  }, { base, token, sid: sessionId });
  const sqd = jobs.find((j) => j.job_type === 'sqd_offline');
  expect(sqd, JSON.stringify(jobs)).toBeTruthy();
  expect(sqd!.status.toLowerCase()).toBe('completed');
  expect(sqd!.result_json?.kind).toBe('sqd_offline');
  expect(sqd!.result_json?.measured).toBe(true);
  expect(sqd!.result_json?.hardware).toBe(false);
  expect(sqd!.result_json?.claimable).toBe(false);
  expect(Number(sqd!.result_json?.delta_mha)).toBeLessThanOrEqual(1.6);

  // E-17: build/verify a real RO-Crate 1.2 publication bundle from the SQD
  // result, sign it with the operator key, verify the detached signature in
  // the UI, and prove a tampered bundle is refused (never shown verified).
  await page.getByRole('tab', { name: /Export & provenance/ }).click();
  const buildResp = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/build') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Build publication bundle' }).click();
  expect((await buildResp).status()).toBe(200);
  await expect(page.getByTestId('publication-status')).toContainText(/Built RO-Crate 1\.2 publication bundle .* self_verified=true signed=false/i, { timeout: 60_000 });
  const verifyResp = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/verify') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Verify publication bundle' }).click();
  expect((await verifyResp).status()).toBe(200);
  await expect(page.getByTestId('publication-status')).toContainText(/Verified bundle .* verified=true signature_verified=false/i);
  await page.getByLabel('Operator token \(signing only; kept in memory\)').fill(token);
  const signResp = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/sign') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Sign publication bundle' }).click();
  expect((await signResp).status()).toBe(200);
  await expect(page.getByTestId('publication-status')).toContainText(/Signed bundle .* signed=true kid=ed25519:/i, { timeout: 60_000 });
  const verifySignedResp = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/verify') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Verify signed publication', exact: true }).click();
  expect((await verifySignedResp).status()).toBe(200);
  await expect(page.getByTestId('publication-status')).toContainText(/Signed publication verified: signature_verified=true/i, { timeout: 60_000 });
  const tamperResp = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/verify') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Verify tampered publication \(must fail\)' }).click();
  expect([200, 409]).toContain((await tamperResp).status());
  await expect(page.getByTestId('publication-status')).toContainText(/Signed verify failed \(tampered\)/i, { timeout: 60_000 });
  await expect(page.getByRole('alert').filter({ hasText: /Signed publication verify failed \(tampered bundle refused\)/i })).toBeVisible();
  // Download the signed bundle through the real browser download path.
  const downloadP = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download signed bundle' }).click();
  const download = await downloadP;
  expect(download.suggestedFilename()).toBe('kubona-chemistry-publication.signed.json');
  const signedPath = await download.path();
  expect(signedPath).toBeTruthy();
  if (signedPath) {
    const signedJson = JSON.parse(fs.readFileSync(signedPath, 'utf8')) as Record<string, unknown>;
    expect(signedJson.schema).toBe('kubona.chemistry.signed_publication_bundle/v1');
    expect(signedJson.signed).toBe(true);
    expect(typeof signedJson.signature_domain).toBe('string');
    expect(signedJson.signature).toBeTruthy();
  }
  // Restore the publication status for the later export step (no state leak).
  await expect(page.getByRole('alert').filter({ hasText: /tampered/i })).toBeVisible();

  // QCSchema export through the real UI direct route.
  await page.getByRole('button', { name: /Export QCSchema projection/ }).click();
  await expect(page.getByText(/Format: qcschema/)).toBeVisible({ timeout: 60_000 });
  await expect(page.getByText(/content sha256: [0-9a-f]{64}/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Download qcschema' })).toBeEnabled();
  // After selecting an export projection, publication build stays pinned to the
  // last provenanced computational result instead of sending the export (400).
  await expect(page.getByTestId('publication-source')).toContainText(/sqd_offline/i);
  const rebuildP = page.waitForResponse((r) => r.url().includes('/api/chemistry/publication/build') && r.request().method() === 'POST');
  await page.getByRole('button', { name: 'Build publication bundle' }).click();
  expect((await rebuildP).status()).toBe(200);
  await expect(page.getByTestId('publication-status')).toContainText(/Built RO-Crate 1\.2 publication bundle/);

  // 2. Classical challenger uses the same lower-case job status path.
  await page.getByRole('tab', { name: /Problem & challenger/ }).click();
  const challengerSubmitted = page.waitForResponse((r) => r.url().includes('/api/experiments') && r.request().method() === 'POST' && r.status() === 201, { timeout: 120_000 });
  await page.getByRole('button', { name: /Run classical challenger/ }).click();
  const challengerBody = await (await challengerSubmitted).json() as { job?: { id?: string; job_type?: string } };
  expect(challengerBody.job?.job_type).toBe('classical_challenger');
  await expect(page.getByText(/Classical challenger · H2 completed; result is not claimable/i)).toBeVisible({ timeout: 120_000 });
  await expect(page.locator('body')).not.toContainText(/ended completed/);

  // 3. Active-space selection through the governed rail.
  await page.getByRole('tab', { name: /Active space/ }).click();
  const activeSubmitted = page.waitForResponse((r) => r.url().includes('/api/experiments') && r.request().method() === 'POST' && r.status() === 201, { timeout: 120_000 });
  await page.getByRole('button', { name: 'Select active space' }).click();
  const activeBody = await (await activeSubmitted).json() as { job?: { id?: string; job_type?: string } };
  expect(activeBody.job?.job_type).toBe('chemistry_active_space');
  await expect(page.getByText(/Active-space selection · H2 completed; result is not claimable/i)).toBeVisible({ timeout: 120_000 });
  await expect(page.getByText(/Recommended: CAS\(/)).toBeVisible();
  await expect(page.locator('body')).not.toContainText(/ended completed/);

  if (OUT) {
    fs.mkdirSync(OUT, { recursive: true });
    await page.screenshot({ path: path.join(OUT, 'chemistry-studio-real-ui.png'), fullPage: false, animations: 'disabled' });
    fs.writeFileSync(path.join(OUT, 'chemistry-studio-real-ui.json'), JSON.stringify({
      sessionId,
      sqdJob: sqd,
      challengerJobId: challengerBody.job?.id,
      activeSpaceJobId: activeBody.job?.id,
      notice: await page.locator('body').innerText().then((t) => t.slice(0, 2000)),
    }, null, 2));
  }
});

test('Chemistry Studio direct routes hit the real bridge (QSE/SKQD/export/frontier/embedding/PBC/chem-bio)', async ({ page }) => {
  test.setTimeout(420_000);
  await loginAndCreateCampaign(page, `Chem direct ${Date.now().toString(36)}`);
  await page.goto('/?surface=chemistry');
  await expect(page.getByRole('heading', { name: /Chemistry Studio/ })).toBeVisible();
  await page.getByRole('button', { name: /Load H2 example/ }).click();

  const clickDirect = async (buttonName: string | RegExp, label: string, apiPath: string) => {
    const responseP = page.waitForResponse((r) => r.url().includes(apiPath) && r.request().method() === 'POST');
    await page.getByRole('button', { name: buttonName }).click();
    await expect(page.getByText(new RegExp(`${label} · H2 completed; result is not claimable`, 'i')).first()).toBeVisible({ timeout: 120_000 });
    const res = await responseP;
    expect(res.status(), `${apiPath} HTTP ${res.status()}`).toBe(200);
    await expect(page.locator('body')).not.toContainText(/404: This page could not be found/);
  };

  // QSE spectrum + SKQD circuit sampling (direct chemistry routes).
  await page.getByRole('tab', { name: /QSE spectrum/ }).click();
  await clickDirect(/Run QSE spectrum/, 'QSE spectrum', '/api/chemistry/qse');
  await expect(page.getByText(/Ground -1\.137270 Ha/)).toBeVisible();
  await clickDirect(/Run SKQD sampling/, 'SKQD circuit sampling', '/api/chemistry/skqd');
  await expect(page.getByText(/unique bitstrings/)).toBeVisible();

  // Exports, vibrational analysis, NMR.
  await page.getByRole('tab', { name: /Export & provenance/ }).click();
  await clickDirect(/Export FCIDUMP/, 'FCIDUMP export', '/api/chemistry/export');
  await expect(page.getByText(/Format: fcidump/)).toBeVisible();
  await clickDirect(/Vibrational analysis/, 'Vibrational analysis', '/api/chemistry/vibrational');
  await clickDirect(/GIAO-RHF NMR shielding/, 'NMR shielding', '/api/chemistry/nmr');
  await expect(page.getByText(/Isotropic shielding \(ppm\)/)).toBeVisible();

  // Frontier circuits: QPE + AIMD through direct routes.
  await page.getByRole('tab', { name: /PES · reaction · frontier/ }).click();
  await clickDirect('Run QPE circuit', 'QPE circuit', '/api/chemistry/qpe');
  await expect(page.getByText(/phase bits/)).toBeVisible();
  await expect(page.getByTestId('qpe-accuracy-warning')).toBeVisible();
  await expect(page.getByTestId('qpe-accuracy-warning')).toContainText(/mHa|n_eval/i);
  await expect(page.getByText(/Resolution \d+\.\d+ mHa/).first()).toBeVisible();
  await expect(page.getByText(/accuracy bound \d+\.\d+ mHa/).first()).toBeVisible();
  await clickDirect('Run AIMD NVE', 'AIMD NVE', '/api/chemistry/aimd');
  await expect(page.getByText(/AIMD drift/)).toBeVisible();

  // DMET embedding from the Problem tab.
  await page.getByRole('tab', { name: /Problem & challenger/ }).click();
  await clickDirect(/Run DMET embedding/, 'DMET embedding', '/api/chemistry/embedding');
  await expect(page.getByText(/DMET dmet_oneshot_fci_v1/)).toBeVisible();

  // Periodic PBC DFT and plane-wave DFT.
  await page.getByRole('tab', { name: /PBC & plane wave/ }).click();
  await clickDirect(/Run Gaussian PBC DFT\/HF/, 'Gaussian PBC DFT/HF', '/api/chemistry/pbc-dft');
  await expect(page.getByText(/Band gap:/)).toBeVisible();
  await clickDirect(/Run plane-wave DFT/, 'Plane-wave DFT', '/api/chemistry/plane-wave-dft');
  await expect(page.getByText(/Pseudopotential:/)).toBeVisible();

  // Chem-bio contact + ADMET lead.
  await page.getByRole('tab', { name: /Chem-bio lead/ }).click();
  const pdb = 'ATOM      1  CA  ALA A   1       1.000   0.000   0.000  1.00 20.00           C\nEND\n';
  await page.getByLabel('Protein PDB/mmCIF').fill(pdb);
  await page.getByLabel('Ligand SMILES').fill('CCO');
  await clickDirect(/Run chem-bio contact/, 'Chem-bio lead', '/api/chemistry/chem-bio');
  await expect(page.getByText(/Binding: not_assessed/)).toBeVisible();

  if (OUT) {
    await page.screenshot({ path: path.join(OUT, 'chemistry-direct-routes.png'), fullPage: false, animations: 'disabled' });
  }
});
