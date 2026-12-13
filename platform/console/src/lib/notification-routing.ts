// G-07: one typed mapping from a notification action to the surface that owns
// it. Before this, `workflow:`, `memory:` and `allowance:` actions did nothing
// and the entity ids were dropped on the way.

export type NotificationTarget =
  | { surface: 'needs-you' }
  | { surface: 'guardrails'; cockpitTab: 'oversight' | 'automation'; focusId?: string }
  | { surface: 'recorder'; inspectorTab: 'jobs'; focusId?: string }
  | { surface: 'manifold'; focusId?: string }
  | { surface: 'arena'; inspector: true; focusId?: string }
  | { surface: 'copilot-memory'; focusId?: string }
  | { surface: 'none' };

/**
 * Route one notification action (`kind:id`) to its owning surface.
 *
 * Unknown or empty actions return `none` instead of guessing a destination.
 * The id is preserved whenever the action carries one so the target can
 * highlight the exact entity.
 */
export function routeNotification(action: string): NotificationTarget {
  const raw = (action || '').trim();
  if (!raw) return { surface: 'none' };
  const idx = raw.indexOf(':');
  const kind = (idx < 0 ? raw : raw.slice(0, idx)).toLowerCase();
  const id = idx < 0 ? '' : raw.slice(idx + 1).trim();
  const focus = id ? { focusId: id } : {};
  switch (kind) {
    case 'obligation':
      return { surface: 'needs-you' };
    case 'plan':
      // Plan approvals live in the Guardrails oversight inbox.
      return { surface: 'guardrails', cockpitTab: 'oversight', ...focus };
    case 'workflow':
      // Workflow runs live in Guardrails → Automation.
      return { surface: 'guardrails', cockpitTab: 'automation', ...focus };
    case 'allowance':
      // Run allowances are spend authority, reviewed with oversight.
      return { surface: 'guardrails', cockpitTab: 'oversight', ...focus };
    case 'job':
    case 'run':
      return { surface: 'recorder', inspectorTab: 'jobs', ...focus };
    case 'claim':
      return { surface: 'manifold', ...focus };
    case 'proposal':
      return { surface: 'arena', inspector: true, ...focus };
    case 'memory':
      // Memory rows are read in the copilot drawer.
      return { surface: 'copilot-memory', ...focus };
    default:
      return { surface: 'none' };
  }
}
