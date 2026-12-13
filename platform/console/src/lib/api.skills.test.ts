import { afterEach, describe, expect, it, vi } from 'vitest';
import { fetchSkills } from './api';

afterEach(() => vi.unstubAllGlobals());

const respond = (body: unknown) => vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(body), {
  status: 200, headers: { 'Content-Type': 'application/json' },
})));

describe('fetchSkills contract guard', () => {
  it('returns the catalogue when the payload has arrays and numeric limits', async () => {
    respond({
      skills: [{ name: 's', description: 'd', role: 'research', tools: [], source: 'seed', enabled: true }],
      faults: [],
      limits: { max_skills: 8, max_skill_bytes: 65536, max_description: 240 },
    });
    const catalog = await fetchSkills();
    expect(catalog?.skills).toHaveLength(1);
    expect(catalog?.limits.max_skills).toBe(8);
  });

  it('treats a drifted payload as unavailable instead of throwing', async () => {
    respond({});
    await expect(fetchSkills()).resolves.toBeNull();
  });

  it('treats missing numeric limits as unavailable', async () => {
    respond({ skills: [], faults: [], limits: { max_skills: 8 } });
    await expect(fetchSkills()).resolves.toBeNull();
  });
});
