import { describe, expect, it } from 'vitest';
import { routeNotification } from './notification-routing';

describe('routeNotification (G-07)', () => {
  it('routes every known kind to its owning surface', () => {
    expect(routeNotification('obligation:abc')).toEqual({ surface: 'needs-you' });
    expect(routeNotification('plan:plan_1')).toEqual({ surface: 'guardrails', cockpitTab: 'oversight', focusId: 'plan_1' });
    expect(routeNotification('workflow:wf_1')).toEqual({ surface: 'guardrails', cockpitTab: 'automation', focusId: 'wf_1' });
    expect(routeNotification('allowance:al_1')).toEqual({ surface: 'guardrails', cockpitTab: 'oversight', focusId: 'al_1' });
    expect(routeNotification('job:job_9')).toEqual({ surface: 'recorder', inspectorTab: 'jobs', focusId: 'job_9' });
    expect(routeNotification('run:run_9')).toEqual({ surface: 'recorder', inspectorTab: 'jobs', focusId: 'run_9' });
    expect(routeNotification('claim:c1')).toEqual({ surface: 'manifold', focusId: 'c1' });
    expect(routeNotification('proposal:p1')).toEqual({ surface: 'arena', inspector: true, focusId: 'p1' });
    expect(routeNotification('memory:m1')).toEqual({ surface: 'copilot-memory', focusId: 'm1' });
  });

  it('keeps ids that contain colons', () => {
    expect(routeNotification('plan:a:b')).toEqual({ surface: 'guardrails', cockpitTab: 'oversight', focusId: 'a:b' });
  });

  it('never guesses for unknown or empty actions', () => {
    expect(routeNotification('')).toEqual({ surface: 'none' });
    expect(routeNotification('mystery:1')).toEqual({ surface: 'none' });
    expect(routeNotification('obligation')).toEqual({ surface: 'needs-you' });
  });
});
