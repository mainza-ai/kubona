import { describe, expect, it } from 'vitest';
import { render } from 'vitest-browser-react';
import React from 'react';
import { CircuitDiagram, parseCircuitQasm } from './CircuitDiagram';

const QASM = `OPENQASM 2.0;
include "qelib1.inc";
qreg q[3];
creg c[3];
h q[0];
cx q[0], q[1];
ccx q[0], q[1], q[2];
rzz(pi/2) q[1], q[2];
measure q -> c;`;

describe('CircuitDiagram (F-06/F-15 shared renderer)', () => {
  it('parses arbitrary registers and standard gates', () => {
    const parsed = parseCircuitQasm(QASM);
    expect(parsed.qubits).toBe(3);
    expect(parsed.gates.map((g) => g.name)).toEqual(['h', 'cx', 'ccx', 'rzz']);
    expect(parsed.gates[3].params[0]).toBeCloseTo(Math.PI / 2);
    expect(parsed.measures).toHaveLength(3);
  });

  it('renders aligned gates on shared wires', async () => {
    const screen = await render(<CircuitDiagram qasm={QASM} />);
    const svg = screen.container.querySelector('[data-testid="circuit-diagram"]');
    expect(svg).toBeTruthy();
    expect(svg?.querySelectorAll('[data-gate="cx"]').length).toBe(1);
    expect(svg?.querySelectorAll('[data-gate="ccx"]').length).toBe(1);
    expect(svg?.querySelectorAll('[data-gate="measure"]').length).toBe(3);
    expect(screen.container.textContent).not.toContain('undefined');
  });

  it('states honestly when no register is declared', async () => {
    const screen = await render(<CircuitDiagram qasm="h q[0];" />);
    await expect.poll(() => screen.container.textContent ?? '').toContain('No qreg/qubit declaration');
  });
});
