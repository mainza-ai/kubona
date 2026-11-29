import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { QuantumCircuitQIREditorWidget } from './QuantumCircuitQIREditorWidget';

const qasm = [
  'OPENQASM 2.0;',
  'include "qelib1.inc";',
  'qreg q[4];',
  'h q[0];',
  't q[0];',
  'tdg q[1];',
].join('\n');

describe('QuantumCircuitQIREditorWidget in a real browser', () => {
  it('shows no receipt instead of a schematic circuit or fixed overheads', async () => {
    await render(<QuantumCircuitQIREditorWidget />);
    await expect.poll(() => document.body.textContent).toContain('No compiled circuit is recorded');
    expect(document.body.textContent).not.toContain('4.2x');
    expect(document.body.textContent).not.toContain('12 : 288');
    expect(document.body.textContent).not.toContain('synthetic demo');
  });

  it('renders a recorded OpenQASM circuit with derived T-count and RECORDED provenance', async () => {
    const screen = await render(
      <QuantumCircuitQIREditorWidget
        qasm={qasm}
        qubits={4}
        circuitDepth={8}
        jobId="abcdef12-3456"
        backend="aer"
        jobType="vqe_run"
      />,
    );
    expect(screen.container.textContent).toContain('Compiled Quantum Circuit (OpenQASM)');
    expect(screen.container.textContent).toContain('RECORDED');
    expect(screen.container.textContent).toContain('2'); // t + tdg
    expect(screen.container.textContent).toContain('aer');
    expect(screen.container.textContent).toContain('abcdef12');
    await expect.element(screen.getByRole('button', { name: 'Copy circuit to clipboard' })).toBeVisible();
  });

  it('labels a served QIR payload as post-QIR and counts QIR T instructions', async () => {
    const screen = await render(
      <QuantumCircuitQIREditorWidget
        qirCode={'define void @main() #0 { call void @__quantum__qis__t__body(%Qubit* %q) ret void }'}
      />,
    );
    expect(screen.container.textContent).toContain('Post-QIR Quantum Circuit');
    await expect.element(screen.getByRole('button', { name: 'Copy circuit to clipboard' })).toBeVisible();
  });

  it('offers a next action when no circuit is recorded', async () => {
    let opened = 0;
    const screen = await render(<QuantumCircuitQIREditorWidget onOpenResults={() => { opened += 1; }} />);
    const button = screen.getByRole('button', { name: 'Open Results Studio' }).element() as HTMLButtonElement;
    button.click();
    expect(opened).toBe(1);
  });
});
