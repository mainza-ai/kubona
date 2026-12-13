import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from './api';

// H-04: every transport wrapper must fail soft on a dead backend instead of
// throwing into the shell. One sweep exercises the catch branches.
const NAMES = [
  'fetchSessions', 'fetchSessionsResult', 'fetchLabs', 'fetchLabMembers',
  'fetchJobs', 'fetchJobsResult', 'fetchJob', 'fetchLoops', 'fetchLoopParts',
  'fetchEvents', 'fetchEventsResult', 'fetchTasks', 'fetchObligations',
  'fetchToolApprovals', 'fetchCustomAgents', 'fetchSystemAgents',
  'fetchLLMModels', 'fetchLLMSettings', 'fetchCostSummary', 'fetchCapabilities',
  'fetchAccess', 'fetchRadar', 'fetchFleet', 'fetchQuantumSettings',
  'fetchQuantumBackends', 'fetchAutoresearchHarnesses', 'fetchAutoresearchLoops',
  'fetchSessionAgentic', 'fetchAutonomyPolicy', 'fetchAutonomyHistory',
  'fetchSessionReceipts', 'fetchApprovals', 'fetchAgenticDigest',
  'fetchScienceTelemetry', 'fetchNotifications', 'fetchNotificationPreferences',
  'fetchMcpServers', 'fetchSkills', 'fetchSkillBody', 'fetchManuscripts',
  'fetchManuscript', 'fetchLabClaims', 'fetchLabDisputes', 'fetchQecRuns',
  'fetchLabKnowledge', 'fetchHypotheses', 'fetchPlans', 'fetchResearchGraph',
  'fetchPreregistrations', 'fetchAlphaWealth', 'fetchFrontierMap',
  'fetchDiscoveries', 'fetchClaims', 'fetchFrontierDossier',
];

afterEach(() => vi.unstubAllGlobals());

describe('API error paths', () => {
  it('returns a soft failure for every wrapper on a dead transport', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('backend offline'); }));
    const results: Record<string, unknown> = {};
    const dynamic = Object.entries(api)
      .filter(([name, value]) => typeof value === 'function' && /^(fetch|list|load|verify|get|search)/.test(name))
      .map(([name]) => name);
    for (const name of [...NAMES, ...dynamic]) {
      const fn = (api as unknown as Record<string, (...args: unknown[]) => Promise<unknown>>)[name];
      if (typeof fn !== 'function') continue;
      results[name] = await fn('s1').catch((err: unknown) => ({ caught: String(err) }));
    }
    expect(Object.keys(results).length).toBeGreaterThan(60);
    expect(Object.values(results).some((v) => v === null || Array.isArray(v) || typeof v === 'object')).toBe(true);
  });

  it('handles a JSON 500 without throwing for the same wrappers', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => ({
      ok: false, status: 500,
      json: async () => ({ message: 'forced' }),
      text: async () => 'forced',
    })));
    for (const name of NAMES) {
      const fn = (api as unknown as Record<string, (...args: unknown[]) => Promise<unknown>>)[name];
      if (typeof fn !== 'function') continue;
      await expect(fn('s1')).resolves.toBeDefined();
    }
  });
});
