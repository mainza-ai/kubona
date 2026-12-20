import type { Page, Route } from '@playwright/test';

// Shared mocked 300+ object workbench fixtures for browser evidence.

export const BASE = process.env.KUBONA_CONSOLE_URL || 'http://localhost:3000';
export const LOOPS = 160;
export const JOBS = 160;
export const OBLIGATIONS = 32;

function session() {
  return {
    id: 'perf-session', title: 'Performance campaign', status: 'active',
    created_at: '2026-11-01T00:00:00Z', updated_at: '2026-11-01T00:00:00Z',
    spend_limit_usd: 100, current_spend_usd: 0,
  };
}

function campaign() {
  return {
    session_id: 'perf-session', research_goal: 'Perf campaign', target_system: 'H2',
    quantum_factors: {
      target_molecule: 'H2', molecular_formula: 'H2', bond_distance: 0.735,
      active_electrons: 2, active_orbitals: 2, fermion_mapping: 'jw', qubit_count: 4,
      circuit_depth: 12, two_qubit_gates: 8, ansatz_family: 'uccsd', meyer_wallach_q: 0.5,
      gradient_variance: 0.1, barren_plateau_risk: 'low', clifford_fidelity: 0.99,
      recommended_backend: 'local_simulator', estimated_spend_usd: 0, qasm: '',
      dag_nodes: [], dag_edges: [], wire_cuts: [],
    },
    classical_anchor: {
      method: 'FCI', rhf_mean_field_energy: -1.1, fci_exact_energy: -1.137,
      vqe_expectation_energy: -1.13, discrepancy_mha: 7, chemical_accuracy_passed: true,
      chemical_accuracy_limit: 1.6, anchor_computed: true, anchor_source: 'perf',
    },
    trajectory: [], branches: [],
    epistemics: {
      alpha_corroborated: 0.9, beta_contested: 0.1, gamma_unverified: 0.2,
      p_correlated: 0.8, status: 'corroborated', literature_drift_mha: 0.2,
      statement: 'H2 ground state', sources: [],
    },
    notebook: {
      id: 'nb', title: 'Perf notebook', created_at: '2026-11-01T00:00:00Z',
      classical_anchor: 'FCI', quantum_energy: -1.13, classical_energy: -1.137,
      delta_mha: 7, chemical_accuracy: true, provenance_hash: 'perf',
      epistemic_verdict: 'corroborated', sections: [],
    },
    updated_at: '2026-11-01T00:00:00Z',
  };
}

function loops(count = LOOPS) {
  return Array.from({ length: count }, (_, index) => ({
    id: `loop-${index.toString().padStart(3, '0')}`, session_id: 'perf-session',
    status: index % 7 === 0 ? 'paused' : 'running', step_count: index, max_steps: 50,
    diverged: index % 31 === 0, created_at: '2026-11-01T00:00:00Z', updated_at: '2026-11-01T00:00:00Z',
  }));
}

function jobs(count = JOBS) {
  return Array.from({ length: count }, (_, index) => ({
    id: `job-${index.toString().padStart(3, '0')}`, session_id: 'perf-session',
    status: 'COMPLETED', job_type: `perf-job-${index}`, params_json: '{}',
    result_json: '{}', created_at: '2026-11-01T00:00:00Z', completed_at: '2026-11-01T00:01:00Z',
    compiler_used: 'perf',
  }));
}

function obligations(count = OBLIGATIONS) {
  return Array.from({ length: count }, (_, index) => ({
    id: `obligation-${index.toString().padStart(3, '0')}`, subject_kind: 'job',
    subject_id: `job-${index.toString().padStart(3, '0')}`, owner: 'operator',
    disposition: 'open', required_cases: [], required_authorities: [],
    close_ready: false, close_reasons: [],
  }));
}

export async function mockApi(
  page: Page,
  counts: {
    loops?: number;
    jobs?: number;
    obligations?: number;
    workbench?: boolean;
    workbenchView?: { view_revision: number; view: Record<string, unknown> };
    /** Simulate a signed-in lab session so protected projections fetch. */
    authenticated?: boolean;
  } = {},
) {
  await page.route('**/api/**', async (route: Route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    const json = (body: unknown) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
    if (path === '/api/config') return json({ apiUrl: BASE, workbench: counts.workbench ?? true });
    if (path === '/api/sessions') return json({ sessions: [session()] });
    if (path === '/api/auth/whoami') return json({ authenticated: counts.authenticated === true });
    if (path === '/api/sessions/perf-session') return json(session());
    if (path === '/api/loops') return json({ loops: loops(counts.loops) });
    if (path === '/api/jobs') {
      const rows = jobs(counts.jobs);
      return json({ total: rows.length, jobs: rows });
    }
    if (path === '/api/agents/custom') return json({ ok: true, agents: [] });
    if (/^\/api\/sessions\/[^/]+\/tool-approvals$/.test(path)) {
      return json({
        session_id: 'perf-session', pending: [], recent: [],
        counts: { pending: 0, approved: 0, denied: 0, used: 0, expired: 0 },
      });
    }
    if (path === '/api/obligations/open') return json({ obligations: obligations(counts.obligations) });
    if (path === '/api/tasks') return json({ tasks: [] });
    if (path === '/api/events') return json({ events: [] });
    if (path === '/api/events/stream') return route.fulfill({ status: 204, body: '' });
    if (path === '/api/sessions/perf-session/agentic') {
      return json({
        session_id: 'perf-session',
        agentic_enabled: true,
        agentic_locked: false,
        stages: { hypothesize: 'suggest', plan: 'suggest', execute: 'suggest', collapse: 'suggest' },
        max_act_budget_usd: 1,
      });
    }
    if (path === '/api/notifications') {
      return json({
        session_id: 'perf-session',
        notifications: [],
        unread: 0,
        preferences: { quiet: false, muted_kinds: [], updated_at: '2026-11-01T00:00:00Z' },
        generated_at: '2026-11-01T00:00:00Z',
      });
    }
    if (path === '/api/notifications/preferences') {
      return json({
        ok: true,
        preferences: { quiet: false, muted_kinds: [], updated_at: '2026-11-01T00:00:00Z' },
      });
    }
    if (path === '/api/chat/feedback') return json({ feedback: [] });
    if (/^\/api\/loops\/[^/]+\/parts$/.test(path)) {
      const loopId = decodeURIComponent(path.split('/')[3] || 'perf-loop');
      return json({ ok: true, loop_id: loopId, parts: [], count: 0 });
    }
    if (path === '/api/sessions/perf-session/campaign') return json(campaign());
    if (path === '/api/sessions/context' || path === '/api/sessions/perf-session/context') {
      return json({
        session_id: 'perf-session', turns: 0, turn_cap: 50,
        history_chars: 0, history_chars_cap: 100000, would_drop: 0,
        pressure_pct: 0, prompt_tokens: 0, completion_tokens: 0,
      });
    }
    if (path === '/api/sessions/perf-session/messages') return json({ messages: [] });
    if (path === '/api/workbench/layout') {
      if (route.request().method() === 'PUT') return json({ status: 'saved', session_id: 'perf-session', revision: 1 });
      return json({ session_id: 'perf-session', revision: 0, document: {} });
    }
    if (path === '/api/workbench/view') {
      if (route.request().method() === 'PUT' || route.request().method() === 'POST') {
        return json({ status: 'saved', session_id: 'perf-session', view_revision: 1 });
      }
      return json({
        session_id: 'perf-session',
        view_revision: counts.workbenchView?.view_revision ?? 0,
        view: counts.workbenchView?.view ?? {},
      });
    }
    if (path === '/api/canvas/layout') return json({});
    if (path === '/api/health' || path === '/api/ready') return json({ ok: true, status: 'ready', ready: true });
    if (path === '/api/cost/summary') return json({ cap_usd: 100, spent_usd: 0, remaining_usd: 100, unmetered_count: 0, by_provider: {}, active_provider: 'local', local_bypass: true, heuristic: false, currency: 'USD', track_only: false });
    if (path === '/api/llm/settings') return json({ active_provider: 'local', active_model: '', providers: {}, role_assignments: {}, air_gapped: false, disable_dsml_fallback: false, temperature: 0, max_tokens: 0 });
    if (path === '/api/skills') return json({
      skills: [{
        name: 'kubona-research', description: 'Research evidence kernel', role: 'research',
        tools: ['research_capabilities'], source: 'seed', enabled: true,
      }],
      faults: [],
      limits: { max_skills: 8, max_skill_bytes: 65536, max_description: 240 },
    });
    if (path === '/api/llm/models') return json({ models: [] });
    if (path === '/api/llm/discover') return json({ servers: [], ports_scanned: [8000, 11434, 1234], checked_at: '2026-11-11T00:00:00Z' });
    if (path.startsWith('/api/llm/providers/') && path.endsWith('/verify')) {
      const provider = decodeURIComponent(path.split('/')[4] || 'local');
      return json({
        verification: { ok: true, provider, wire: 'openai_chat', key_status: 'not_required', latency_ms: 12, models: [], check_generation: 1 },
        settings: { active_provider: 'local', active_model: '', providers: {}, role_assignments: {}, air_gapped: false, disable_dsml_fallback: false, temperature: 0, max_tokens: 0 },
      });
    }
    if (path.startsWith('/api/llm/providers/') && path.endsWith('/key') && route.request().method() === 'DELETE') {
      return json({ ok: true });
    }
    if (path === '/api/quantum/backends') return json({ backends: [] });
    if (path === '/api/quantum/settings') return json({ default_backend: 'local-simulator', harness_backends: {} });
    if (path === '/api/access') {
      return json({
        mode: 'single-lab', role: 'operator', single_lab: true, anonymous_chat: true,
        llm_local: true, campaign_create: true, auth_required: false,
      });
    }
    if (path === '/api/tenants') return json({ tenants: [] });
    if (path === '/api/codesign/verified') {
      return json({
        ok: true,
        items: [{ id: 'rs-dec', name: 'Verified RS decoder', toffoli: 12, qubits: 8, tq_k1: 96, verified: true }],
      });
    }
    if (path === '/api/codesign/packs') return json({ ok: true, packs: [] });
    if (path === '/api/vault/leases') return json({ leases: [] });
    if (path === '/api/system/readiness') return json({ ok: true, checks: [] });
    if (path === '/api/fleet/calibration') return json({ profiles: [] });

    return json({});
  });
}
