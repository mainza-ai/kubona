import { describe, expect, it, vi } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { CryptographicMandateCardWidget } from './CryptographicMandateCardWidget';

const base = {
  actionDescription: 'Quantum job on ibm_fez (1024 shots)',
  estimatedCostUsd: 1.25,
  targetBackend: 'ibm_fez',
  tenantId: 'lab-1',
  sessionId: 'sess-1',
  programQasm: 'OPENQASM 2.0;',
};

describe('Spend mandate card in a real browser', () => {
  it('states the gap and offers no control without a proposal', async () => {
    const screen = await render(<CryptographicMandateCardWidget />);
    expect(screen.container.textContent).toContain('No action proposed');
    expect(screen.container.textContent).not.toContain('FeMoco');
    expect(screen.container.textContent).not.toContain('48.50');
    expect(screen.container.querySelector('button')).toBeNull();
  });

  it('never signs for a simulator dispatch and says so', async () => {
    const screen = await render(
      <CryptographicMandateCardWidget
        actionDescription="Dispatch H2 Bell to local simulator"
        estimatedCostUsd={0}
        targetBackend="local_simulator"
        tenantId="lab-1"
        sessionId="sess-1"
        programQasm="OPENQASM 2.0;"
      />,
    );
    expect(screen.container.textContent).toContain('Dispatch H2 Bell to local simulator');
    expect(screen.container.textContent).toContain('No mandate required');
    expect(screen.container.textContent).not.toContain('Authorize via Ed25519 Card');
    expect(screen.container.textContent).not.toContain('Review at Action Gate');
  });

  it('routes a bound metered proposal to the Action Gate without signing', async () => {
    const onReviewAtGate = vi.fn();
    const screen = await render(
      <CryptographicMandateCardWidget {...base} onReviewAtGate={onReviewAtGate} />,
    );
    const review = screen.getByRole('button', { name: 'Review at Action Gate' }).element() as HTMLButtonElement;
    expect(review.disabled).toBe(false);
    review.click();
    expect(onReviewAtGate).toHaveBeenCalledTimes(1);
    expect(screen.container.textContent).not.toContain('Authorize via Ed25519 Card');
    expect(screen.container.textContent).toContain('Signing, denial, and downgrade happen only in the gate.');
  });

  it('names the missing binding and disables the gate route', async () => {
    const screen = await render(
      <CryptographicMandateCardWidget {...base} programQasm="" tenantId="" onReviewAtGate={() => {}} />,
    );
    const review = screen.getByRole('button', { name: 'Review at Action Gate' }).element() as HTMLButtonElement;
    expect(review.disabled).toBe(true);
    expect(screen.container.textContent).toContain('a bound program (no QASM)');
    expect(screen.container.textContent).toContain('a bound lab tenant');
  });

  it('renders the recorded gate decision instead of an action', async () => {
    const authorized = await render(<CryptographicMandateCardWidget {...base} gateStatus="authorized" />);
    expect(authorized.container.textContent).toContain('Authorized at the Action Gate');
    expect(authorized.container.querySelector('button')).toBeNull();
    await authorized.unmount();

    const denied = await render(<CryptographicMandateCardWidget {...base} gateStatus="denied" />);
    expect(denied.container.textContent).toContain('Denied at the Action Gate');
    await denied.unmount();

    const downgraded = await render(<CryptographicMandateCardWidget {...base} gateStatus="downgraded" />);
    expect(downgraded.container.textContent).toContain('Downgraded to the local simulator');
  });

  it('keeps the manual-dispatch signing mode explicit and disables an unpriced request', async () => {
    const screen = await render(
      <CryptographicMandateCardWidget
        {...base}
        estimatedCostUsd={Number.NaN}
        onAuthorize={() => {}}
      />,
    );
    expect(screen.container.textContent).toContain('AP2 High-Friction Spend Mandate Card');
    expect(screen.container.textContent).toContain('UNPRICED — authorization disabled');
    const authorize = screen.getByRole('button', { name: /Authorize via Ed25519 Card/ }).element() as HTMLButtonElement;
    expect(authorize.disabled).toBe(true);
    expect(screen.container.textContent).toContain('a cost estimate');
  });
});
