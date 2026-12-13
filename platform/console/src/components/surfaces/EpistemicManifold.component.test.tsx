import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { EpistemicManifold } from './EpistemicManifold';
import type { CampaignState } from '@/types';

// Migrated from react-test-renderer (EpistemicManifold.test.tsx). The old
// suite asserted against JSON.stringify(tree.toJSON()), which could not tell
// visible chrome from serialized props; these assertions read the rendered
// container's text, i.e. what the operator actually sees.
afterEach(() => {
  vi.unstubAllGlobals();
});

function campaignWith(status: string, alpha: number, anchorComputed = true): CampaignState {
  return {
    target_system: 'H2',
    epistemics: {
      statement: 'projection statement',
      alpha_corroborated: alpha,
      beta_contested: 0.05,
      gamma_unverified: 0.1,
      p_correlated: alpha * alpha * 100,
      status,
      literature_drift_mha: 0.4,
      sources: [],
    },
    classical_anchor: {
      discrepancy_mha: 0.4,
      chemical_accuracy_limit: 1.6,
      method: anchorComputed ? 'PySCF STO-3G' : 'uncomputed',
      anchor_computed: anchorComputed,
    },
  } as unknown as CampaignState;
}

describe('EpistemicManifold verification chrome in a real browser', () => {
  it('withholds verified chrome from high-amplitude projections', async () => {
    const screen = await render(<EpistemicManifold campaign={campaignWith('PROJECTED', 0.95)} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('No verified claim');
    expect(text).not.toContain('FCI Ground State Energy Verified');
  });

  it('verifies only on explicit collapse', async () => {
    const screen = await render(<EpistemicManifold campaign={campaignWith('COLLAPSED_VERIFIED', 0.95)} />);
    expect(screen.container.textContent ?? '').toContain('FCI Ground State Energy Verified');
  });

  it('reports no anchor measured when anchor_computed is false', async () => {
    const screen = await render(<EpistemicManifold campaign={campaignWith('PROJECTED', 0.5, false)} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('No anchor measured for this session');
    expect(text).not.toContain('Corroborated within chemical accuracy');
  });

  it('gates the Ring 1 badge on live verified state (H3)', async () => {
    const projected = await render(<EpistemicManifold campaign={campaignWith('PROJECTED', 0.95)} />);
    const projectedText = projected.container.textContent ?? '';
    expect(projectedText).toContain('Gate unattested — no live claim');
    expect(projectedText).not.toContain('Ring 1 Epistemic Gate Active');

    const collapsed = await render(<EpistemicManifold campaign={campaignWith('COLLAPSED_VERIFIED', 0.95)} />);
    const collapsedText = collapsed.container.textContent ?? '';
    expect(collapsedText).toContain('Ring 1 Epistemic Gate Active');
    expect(collapsedText).not.toContain('Gate unattested');
  });

  it('aligns the headline percent with Born-rule α² probability and displays α explicitly (P5.0)', async () => {
    const screen = await render(<EpistemicManifold campaign={campaignWith('COLLAPSED_VERIFIED', 0.95)} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('α² prob');
    expect(text).toContain('α = 0.993');
  });

  it('shows a loading line, never a fallback claim, while the fetch is pending', async () => {
    // Never-settling fetch: first paint must be a skeleton, not fallback data.
    vi.stubGlobal('fetch', () => new Promise(() => {}));
    const screen = await render(<EpistemicManifold sessionId="sess-loading-test" />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Loading epistemics');
    expect(text).not.toContain('H₂ ground state equilibrium energy');
  });

  it('clears the loading line into an honest empty state after a settled empty fetch', async () => {
    vi.stubGlobal('fetch', async () => ({ ok: true, status: 200, json: async () => ({}) }));
    const screen = await render(<EpistemicManifold sessionId="sess-settled-test" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No evaluated epistemic claim for this session.');
    const text = screen.container.textContent ?? '';
    expect(text).not.toContain('Loading epistemics');
    expect(text).not.toContain('illustrative');
  });

  it('guards sentinel -1 amplitudes so -100% and unnormalized bars never render (E2E-07)', async () => {
    const sentinel = campaignWith('COLLAPSED_VERIFIED', -1);
    sentinel.epistemics!.beta_contested = -1;
    sentinel.epistemics!.gamma_unverified = -1;
    const screen = await render(<EpistemicManifold campaign={sentinel} />);
    const text = screen.container.textContent ?? '';
    expect(text).not.toContain('-100%');
    expect(text).toContain('Tripartite amplitudes (α, β, γ) have not been evaluated yet');
  });

  it('normalizes unnormalized non-negative amplitudes to unit probability sum (E2E-07)', async () => {
    const unnorm = campaignWith('PROJECTED', 1);
    unnorm.epistemics!.beta_contested = 1;
    unnorm.epistemics!.gamma_unverified = 1;
    const screen = await render(<EpistemicManifold campaign={unnorm} />);
    const text = screen.container.textContent ?? '';
    // 1 / sqrt(3) ≈ 0.5774 -> α² = 1/3 ≈ 33% prob (matches chart), α = 0.577
    expect(text).toContain('33%');
    expect(text).toContain('α = 0.577');
    expect(text).not.toContain('-100%');
  });
});

describe('EpistemicManifold actions (F-17)', () => {
  it('evaluates, inspects the record and challenges in the Tribunal', async () => {
    vi.stubGlobal('fetch', async () => ({
      ok: false, status: 404, json: async () => ({}), text: async () => '{}',
    }));
    const onOpenTribunal = vi.fn();
    const screen = await render(
      <EpistemicManifold
        campaign={campaignWith('PROJECTED', 0.8)}
        sessionId="s1"
        onOpenTribunal={onOpenTribunal}
      />,
    );
    await screen.getByRole('button', { name: 'Evaluate' }).click();
    await screen.getByRole('button', { name: 'Inspect record' }).click();
    await expect.poll(() => screen.container.textContent ?? '').toContain('Epistemic Wavefunction Mathematics');
    await screen.getByRole('button', { name: 'Challenge in Tribunal' }).click();
    expect(onOpenTribunal).toHaveBeenCalledTimes(1);
  });
});
