import { test, expect } from '@playwright/test';

// Live research-evidence acceptance. No route mocks: every call goes to the
// real console/API stack. The operator token is required because the write
// surface is bearer-gated (same posture as the rest of Kubona).
test('research evidence kernel is live and persistent', async ({ page }) => {
  test.setTimeout(420_000);
  const token = process.env.E2E_OPERATOR_TOKEN;
  test.skip(!token, 'E2E_OPERATOR_TOKEN not set: bearer-gated research writes skipped');

  await page.goto('/');
  const apiUrl = await page.evaluate(async () => {
    const cfg = await (await fetch('/api/config')).json() as { apiUrl?: string };
    return cfg.apiUrl || 'http://localhost:8080';
  });

  const call = (kind: string, payload: unknown) => page.evaluate(async ({ base, token, kind, payload }) => {
    const res = await fetch(`${base}/api/research/run`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ kind, payload }),
    });
    return { status: res.status, body: await res.json() };
  }, { base: apiUrl, token, kind, payload });

  const caps = await page.evaluate(async (base) => {
    const res = await fetch(`${base}/api/research/capabilities`);
    return { status: res.status, body: await res.json() };
  }, apiUrl);
  expect(caps.status).toBe(200);
  expect(caps.body.go).toHaveLength(24);
  expect(caps.body.python).toHaveLength(10);

  const conformal = await call('conformal', {
    residuals: Array.from({ length: 20 }, (_, i) => i + 1), alpha: 0.1, predictions: [10],
  });
  expect(conformal.status, JSON.stringify(conformal.body)).toBe(200);
  expect(conformal.body.quantile).toBe(19);

  const causal = await call('causal', {
    nodes: ['noise', 'readout', 'energy'],
    edges: [{ from: 'noise', to: 'readout' }, { from: 'readout', to: 'energy' }],
    target: 'energy',
  });
  expect(causal.status).toBe(200);
  expect(causal.body).toEqual(['readout']);

  const backend = `pw-${Date.now()}`;
  const saved = await call('twin', { state: { backend, metrics: { t1: 100 } } });
  expect(saved.status, JSON.stringify(saved.body)).toBe(200);
  const got = await call('twin_get', { backend });
  expect(got.status).toBe(200);
  expect(got.body.state.metrics.t1).toBe(100);

  const negative = `pw-negative-${Date.now()}`;
  const added = await call('negatives_add', {
    path: '/tmp/ignored.jsonl', item: { cause: 'other', summary: negative },
  });
  expect(added.status).toBe(200);
  const listed = await call('negatives_list', { path: '/tmp/ignored.jsonl', cause: 'other' });
  expect(listed.status).toBe(200);
  expect(listed.body.some((x: { summary: string }) => x.summary === negative)).toBe(true);
});

test('research evidence LLM rails are live and persistent', async ({ page }) => {
  test.setTimeout(900_000);
  const token = process.env.E2E_OPERATOR_TOKEN;
  test.skip(!token, 'E2E_OPERATOR_TOKEN not set: bearer-gated research writes skipped');
  test.skip(process.env.E2E_LIVE_LLM !== '1', 'E2E_LIVE_LLM not set: live LLM rails skipped');

  await page.goto('/');
  const apiUrl = await page.evaluate(async () => {
    const cfg = await (await fetch('/api/config')).json() as { apiUrl?: string };
    return cfg.apiUrl || 'http://localhost:8080';
  });

  const settings = await page.evaluate(async (base) => {
    const res = await fetch(`${base}/api/llm/settings`);
    return await res.json() as { active_provider: string; active_model: string };
  }, apiUrl);
  const inference = await page.evaluate(async ({ base, token, provider, model }) => {
    const res = await fetch(`${base}/api/llm/test`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ role: 'copilot', provider, model, prompt: 'Reply with exactly: pw-research-ok' }),
    });
    return { status: res.status, body: await res.json() };
  }, { base: apiUrl, token, provider: settings.active_provider, model: settings.active_model });
  expect(inference.status, JSON.stringify(inference.body)).toBe(200);
  expect(inference.body.success).toBe(true);
  expect(typeof inference.body.cost_usd).toBe('number');

  const session = await page.evaluate(async ({ base, token }) => {
    const res = await fetch(`${base}/api/sessions`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ title: `pw-llm-${Date.now()}` }),
    });
    return { status: res.status, body: await res.json() };
  }, { base: apiUrl, token });
  expect(session.status, JSON.stringify(session.body)).toBe(201);
  const sid = session.body.id as string;

  const chat = await page.evaluate(async ({ base, token, sid }) => {
    const res = await fetch(`${base}/api/chat/stream?session_id=${encodeURIComponent(sid)}`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ session_id: sid, role: 'user', content: 'In one sentence, state a falsifiable H2 VQE test with a classical anchor.' }),
    });
    const text = await res.text();
    const doneLine = text.split('\n').find((line) => line.startsWith('data:') && line.includes('"assistant"'));
    return { status: res.status, done: doneLine ? JSON.parse(doneLine.slice(5).trim()) : null, raw: text.slice(-500) };
  }, { base: apiUrl, token, sid });
  expect(chat.status, chat.raw).toBe(200);
  expect(chat.done?.assistant?.content?.length ?? 0).toBeGreaterThan(20);
  expect((chat.done?.citations?.observations ?? []).length).toBeGreaterThan(0);

  const hypotheses = await page.evaluate(async ({ base, token, sid }) => {
    const res = await fetch(`${base}/api/sessions/${encodeURIComponent(sid)}/hypotheses`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ goal: 'Test the H2 bond length with a measured VQE and classical anchor', count: 4, use_llm: true }),
    });
    return { status: res.status, body: await res.json() };
  }, { base: apiUrl, token, sid });
  expect(hypotheses.status, JSON.stringify(hypotheses.body)).toBe(201);
  expect(hypotheses.body.llm?.used).toBe(true);
  expect(hypotheses.body.hypotheses?.length ?? 0).toBeGreaterThan(0);

  const tribunal = await page.evaluate(async ({ base, token, sid }) => {
    const res = await fetch(`${base}/api/chat/tribunal`, {
      method: 'POST',
      credentials: 'omit',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream', Authorization: `Bearer ${token}` },
      body: JSON.stringify({ session_id: sid, stream: true, prompt: 'Review the measured campaign and propose a falsifiable next experiment with a classical anchor.' }),
    });
    if (!res.ok) return { status: res.status, error: await res.text(), turns: [], done: null as Record<string, unknown> | null };
    const reader = res.body?.getReader();
    if (!reader) return { status: res.status, error: 'missing SSE stream body', turns: [], done: null };
    const decoder = new TextDecoder();
    let buffer = '';
    const turns: Array<Record<string, unknown>> = [];
    let done: Record<string, unknown> | null = null;
    let streamError: string | null = null;
    const handleFrame = (frame: string) => {
      let event = 'message';
      const dataLines: string[] = [];
      for (const line of frame.split(/\r?\n/)) {
        if (line.startsWith('event:')) event = line.slice(6).trim();
        else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
      }
      if (!dataLines.length) return;
      try {
        const parsed = JSON.parse(dataLines.join('\n')) as Record<string, unknown>;
        if (event === 'turn') turns.push(parsed);
        else if (event === 'done') done = parsed;
        else if (event === 'error') streamError = String(parsed.error || 'tribunal stream error');
      } catch { /* partial frame */ }
    };
    for (;;) {
      const { value, done: streamDone } = await reader.read();
      if (value) {
        buffer += decoder.decode(value, { stream: !streamDone });
        const parts = buffer.split(/\r?\n\r?\n/);
        buffer = parts.pop() ?? '';
        for (const frame of parts) if (frame.trim()) handleFrame(frame);
      }
      if (streamDone) {
        if (buffer.trim()) handleFrame(buffer);
        break;
      }
    }
    return { status: res.status, error: streamError, turns, done };
  }, { base: apiUrl, token, sid });
  expect(tribunal.error, JSON.stringify(tribunal)).toBeNull();
  expect(tribunal.status, JSON.stringify(tribunal)).toBe(200);
  expect(tribunal.turns).toHaveLength(4);
  expect(tribunal.turns.map((t) => String(t.verdict))).toEqual(['PROPOSED', 'ANCHORED', 'AUDITED', 'COLLAPSED']);
  for (const turn of tribunal.turns) expect(String(turn.content ?? '').length).toBeGreaterThan(20);
  const done = tribunal.done as {
    process_eval?: { steps?: number };
    tribunal_consensus?: { consensus?: unknown };
    tribunal?: { consensus_passed?: boolean; turns?: Array<{ content?: string }> };
  };
  expect(done?.process_eval?.steps).toBe(4);
  expect(done?.tribunal_consensus?.consensus).toBeDefined();
  expect(done?.tribunal?.consensus_passed).toBe(true);
  expect((done?.tribunal?.turns ?? []).some((t) => (t.content ?? '').length > 0)).toBe(true);
});

test('Research Evidence panel is live and read-only', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=research');
  await expect(page.getByRole('heading', { name: 'Research Evidence' })).toBeVisible();
  const capSection = page.getByTestId('research-capabilities');
  const cards = capSection.getByRole('article');
  await expect(cards).toHaveCount(24);
  await expect(capSection.getByText('PRA-24')).toBeVisible();
  await expect(capSection.getByText('PRA-01')).toBeVisible();
});

test('Mission Control surface is live', async ({ page }) => {
  await page.goto('/?surface=proofs&tab=missions');
  await expect(page.getByRole('heading', { name: 'Mission Control' })).toBeVisible();
  await expect(page.getByText(/Select a campaign|No missions/)).toBeVisible();
});
