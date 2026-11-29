import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { Lean4GoalTreeInspectorWidget } from './Lean4GoalTreeInspectorWidget';

const receipt = {
  event_id: 780,
  timestamp: '2026-11-18T00:00:00Z',
  proof_hash: '4762a59cdeadbeef',
  theorem_names: ['ThreeStateSupercritical'],
  axioms_used: ['propext', 'Quot.sound'],
  verdict: 'live_kernel_proven',
};

describe('Lean4GoalTreeInspectorWidget in a real browser', () => {
  it('states the absence and offers a comparator run', async () => {
    let opened = 0;
    const screen = await render(<Lean4GoalTreeInspectorWidget onOpenTribunal={() => { opened += 1; }} />);
    expect(screen.container.textContent).toContain('No comparator receipt');
    expect(screen.container.textContent).not.toContain('Lean v4.34.1');
    expect(screen.container.textContent).not.toContain('ρ =');
    await screen.getByRole('button', { name: 'Run a comparator verification' }).click();
    expect(opened).toBe(1);
  });

  it('renders a recorded receipt without inventing a tactic ladder', async () => {
    const screen = await render(<Lean4GoalTreeInspectorWidget receipts={[receipt]} />);
    const text = screen.container.textContent ?? '';
    expect(text).toContain('Formal verification receipts');
    expect(text).toContain('ThreeStateSupercritical');
    expect(text).toContain('live_kernel_proven');
    expect(text).toContain('4762a59cdeadbeef');
    expect(text).toContain('propext, Quot.sound');
    expect(text).toContain('#780');
    expect(text).toContain('tactic trace is not served');
    // No fabricated purity metric or hardcoded toolchain version.
    expect(text).not.toContain('ρ = 1.000000');
    expect(text).not.toContain('Lean v4.34.1');
    expect(text).not.toContain('Axiom Whitelist');
  });

  it('keeps the tactic trace mode when steps are supplied and shows recorded axioms only', async () => {
    const screen = await render(
      <Lean4GoalTreeInspectorWidget
        theoremName="ThreeStateSupercritical"
        theoremSignature="theorem x : True"
        astHash="ast-abc"
        proofSteps={[
          { step: 1, tactic: 'intro', state: '⊢ True', note: 'opening goal' },
          { step: 2, tactic: 'trivial', state: 'no goals', note: 'closed' },
        ]}
        axioms={['propext']}
        sorryAx={0}
      />,
    );
    expect(screen.container.textContent).toContain('0 sorryAx');
    expect(screen.container.textContent).toContain('axioms: propext');
    expect(screen.container.textContent).toContain('theorem x : True');
    expect(screen.container.textContent).not.toContain('Axiom Whitelist: propext, Quot.sound, Classical.choice');
    const step2 = screen.getByRole('button', { name: 'Select tactic step 2' }).element();
    (step2 as HTMLElement).click();
    await expect.poll(() => screen.container.textContent).toContain('no goals');
  });
});
