import { test, expect } from '@playwright/test';

/**
 * Multi-lab negative-auth E2E verification (P1-14 / P0-01).
 *
 * When the target backend runs in multi_lab posture (KUBONA_SINGLE_LAB=0),
 * anonymous requests to M1-M4 lab endpoints, QEC spool ingest, and session
 * missions MUST fail closed with 401/403 (never returning data or 200 OK).
 * In local_private single-lab posture, the test skips cleanly after confirming
 * /api/access mode.
 */
test('multi-lab posture fails closed on anonymous M1-M4, spool, and mission routes', async ({ request }) => {
  const apiUrl = process.env.KUBONA_E2E_API_URL || 'http://127.0.0.1:8080';
  const accessRes = await request.get(`${apiUrl}/api/access`);
  expect(accessRes.ok()).toBe(true);
  const access = (await accessRes.json()) as { mode?: string };
  test.skip(access.mode !== 'multi_lab', 'Multi-lab auth matrix runs only when KUBONA_SINGLE_LAB=0');

  const getEndpoints = [
    '/api/qec/runs',
    '/api/qec/claims',
    '/api/qec/disputes',
    '/api/lab/board',
    '/api/lab/tasks',
    '/api/sessions/nonexistent-session/missions',
  ];
  for (const path of getEndpoints) {
    const res = await request.get(`${apiUrl}${path}`);
    expect([401, 403], `GET ${path} must fail closed`).toContain(res.status());
  }

  const postChecks: Array<{ path: string; body: Record<string, unknown> }> = [
    { path: '/api/qec/spool/ingest', body: { session_id: 's1', run_id: 'r1', spool_path: 'test.jsonl' } },
    { path: '/api/lab/tasks/lease', body: { action: 'lease', owner: 'anon' } },
    { path: '/api/research/run', body: { kind: 'reproduce_run', payload: { root: 'x' } } },
    { path: '/api/qec/runs/nonexistent/card', body: {} },
    { path: '/api/qec/runs/nonexistent/verify-proof', body: { bundle: { dimacs_cnf: 'p cnf 1 1\n1 0\n' } } },
    { path: '/api/evals/llm/bootstrap', body: { confirm: false } },
  ];
  for (const check of postChecks) {
    const res = await request.post(`${apiUrl}${check.path}`, { data: check.body });
    expect([401, 403], `POST ${check.path} must fail closed`).toContain(res.status());
  }
});
