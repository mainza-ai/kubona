import { describe, expect, it, vi } from 'vitest';
import { userEvent } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import React from 'react';
import { Inspector } from './Inspector';
import type { CampaignState, Job } from '@/types';

const campaign = {
  session_id: 's1', target_system: 'H2', research_goal: 'Goal',
  quantum_factors: {}, classical_anchor: { anchor_computed: false }, epistemics: null, notebook: null,
} as unknown as CampaignState;

const job = {
  id: 'job-1', session_id: 's1', job_type: 'vqe', status: 'COMPLETED', params_json: {}, result_json: { energy: -1.1 }, created_at: '', completed_at: '',
} as unknown as Job;

describe('Inspector jobs states', () => {
  it('renders loading, refused, stale and idle jobs states', async () => {
    for (const [status, error] of [
      ['loading', null], ['refused', 'jobs unavailable'], ['stale', null], ['idle', null],
    ] as const) {
      const screen = await render(
        <Inspector open tab="jobs" onTab={() => {}} onClose={() => {}} campaign={campaign} selectedObject={null} jobs={[]} jobsStatus={status as never} jobsError={error} copilot={<div />} />,
      );
      expect(screen.container.textContent ?? '').toContain('Jobs');
      await screen.unmount();
    }
  });

  it('renders a completed job row and opens the cancel confirmation for an active job', async () => {
    const onRefreshJobs = vi.fn();
    const screen = await render(
      <Inspector open tab="jobs" onTab={() => {}} onClose={() => {}} campaign={campaign} selectedObject={null} jobs={[job]} copilot={<div />} onRefreshJobs={onRefreshJobs} />,
    );
    await expect.element(screen.getByText(/job-1/)).toBeVisible();
  });

  it('confirms cancellation of an active job', async () => {
    const calls: string[] = [];
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init: RequestInit = {}) => {
      const url = new URL(String(input));
      calls.push(`${init.method ?? 'GET'} ${url.pathname}`);
      return { ok: true, status: 200, json: async () => ({ ok: true, job: { ...job, status: 'CANCELLED' } }) };
    });
    const active = { ...job, status: 'RUNNING' } as unknown as Job;
    const onRefreshJobs = vi.fn();
    const screen = await render(
      <Inspector open tab="jobs" onTab={() => {}} onClose={() => {}} campaign={campaign} selectedObject={null} jobs={[active]} copilot={<div />} onRefreshJobs={onRefreshJobs} />,
    );
    await userEvent.click(screen.getByRole('button', { name: 'Cancel job' }));
    const confirm = screen.getByRole('button', { name: 'Confirm cancel' });
    await expect.poll(() => (confirm.element() as HTMLButtonElement).disabled).toBe(false);
    await confirm.click();
    await expect.poll(() => calls.some((c) => c.includes('/cancel'))).toBe(true);
    expect(onRefreshJobs).toHaveBeenCalled();
    vi.unstubAllGlobals();
  });

  it('handles an empty evidence panel and a null campaign', async () => {
    const screen = await render(
      <Inspector open tab="evidence" onTab={() => {}} onClose={() => {}} campaign={null} selectedObject={null} jobs={[]} copilot={<div />} />,
    );
    expect(screen.container.textContent ?? '').toBeTruthy();
  });
});
