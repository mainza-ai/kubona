'use client';

import React from 'react';

export interface CircuitGate {
  name: string;
  qubits: number[];
  params: number[];
  column: number;
}

export interface ParsedCircuit {
  qubits: number;
  gates: CircuitGate[];
  measures: Array<{ qubit: number; column: number }>;
}

const ONE_Q = new Set(['h', 'x', 'y', 'z', 's', 'sdg', 't', 'tdg', 'sx', 'sxdg', 'rx', 'ry', 'rz', 'u1', 'u2', 'u3', 'id']);
const TWO_Q = new Set(['cx', 'cnot', 'cz', 'swap', 'rzz']);
const THREE_Q = new Set(['ccx', 'toffoli']);

function parseArgs(raw: string): { name: string; args: number[]; operands: string } {
  const match = raw.match(/^([A-Za-z][A-Za-z0-9_]*)\s*(?:\(([^)]*)\))?\s*(.*)$/);
  if (!match) return { name: '', args: [], operands: '' };
  const args = match[2]
    ? match[2].split(',').map((v) => {
        const t = v.trim();
        if (t === 'pi') return Math.PI;
        if (t === '-pi') return -Math.PI;
        if (t === 'pi/2') return Math.PI / 2;
        const n = Number(t);
        return Number.isFinite(n) ? n : Number.NaN;
      })
    : [];
  return { name: match[1].toLowerCase(), args, operands: match[3] ?? '' };
}

/** Parse the OpenQASM 2/3 subset this console renders (registers + standard gates). */
export function parseCircuitQasm(qasm: string): ParsedCircuit {
  const registers = new Map<string, number>();
  const qubitMap = new Map<string, number>();
  const gates: CircuitGate[] = [];
  const measures: Array<{ qubit: number; column: number }> = [];
  let qubits = 0;
  let column = 0;
  for (const rawLine of qasm.split(/\r?\n/)) {
    const line = rawLine.replace(/\/\/.*$/, '').trim();
    if (!line || line.startsWith('OPENQASM') || line.startsWith('include')) continue;
    const reg = line.match(/^(?:qreg|qubit)\s+([A-Za-z_]\w*)\s*\[(\d+)\]/);
    if (reg) {
      const size = Number(reg[2]);
      const base = qubits;
      registers.set(reg[1], base);
      registers.set(`${reg[1]}:size`, size);
      for (let i = 0; i < size; i++) qubitMap.set(`${reg[1]}[${i}]`, base + i);
      qubits += size;
      continue;
    }
    if (line.startsWith('creg') || line.startsWith('bit[') || line.startsWith('barrier')) continue;
    const statement = parseArgs(line);
    if (!statement.name) continue;
    const refs = Array.from(statement.operands.matchAll(/([A-Za-z_]\w*)\s*\[(\d+)\]/g)).map((m) => {
      const base = registers.get(m[1]);
      return base == null ? Number.NaN : base + Number(m[2]);
    });
    if (statement.name === 'measure' && refs.length === 0) {
      for (const regName of Array.from(statement.operands.matchAll(/([A-Za-z_]\w*)\s*(?:->|,|$)/g)).map((m) => m[1])) {
        const base = registers.get(regName);
        const size = registers.get(`${regName}:size`);
        if (base == null || size == null) continue;
        for (let i = 0; i < size; i++) measures.push({ qubit: base + i, column });
        column += 1;
      }
      continue;
    }
    if (refs.length === 0 || refs.some((v) => Number.isNaN(v))) continue;
    if (statement.name === 'measure') {
      measures.push({ qubit: refs[0], column });
      column += 1;
      continue;
    }
    const arity = ONE_Q.has(statement.name) ? 1 : TWO_Q.has(statement.name) ? 2 : THREE_Q.has(statement.name) ? 3 : 0;
    if (!arity || refs.length < arity) continue;
    gates.push({ name: statement.name, qubits: refs.slice(0, arity), params: statement.args, column });
    column += 1;
  }
  return { qubits, gates, measures };
}

export function CircuitDiagram({ qasm, ariaLabel = 'Circuit diagram' }: { qasm: string; ariaLabel?: string }) {
  const circuit = parseCircuitQasm(qasm);
  const columns = Math.max(1, ...circuit.gates.map((g) => g.column + 1), ...circuit.measures.map((m) => m.column + 1));
  const wireGap = 34;
  const colGap = 54;
  const left = 54;
  const top = 24;
  const width = left + columns * colGap + 20;
  const height = top + Math.max(1, circuit.qubits) * wireGap;
  const xOf = (column: number) => left + column * colGap + colGap / 2;
  const yOf = (qubit: number) => top + qubit * wireGap;
  if (circuit.qubits === 0) {
    return <p className="text-caption text-muted">No qreg/qubit declaration found in this OpenQASM source.</p>;
  }
  return (
    <svg role="img" aria-label={ariaLabel} viewBox={`0 0 ${width} ${height}`} className="w-full max-w-3xl" data-testid="circuit-diagram">
      {Array.from({ length: circuit.qubits }, (_, q) => (
        <g key={`wire-${q}`}>
          <text x={8} y={yOf(q) + 4} className="fill-current text-caption font-mono">q[{q}]</text>
          <line x1={left} y1={yOf(q)} x2={width - 12} y2={yOf(q)} stroke="currentColor" strokeOpacity="0.35" strokeWidth="1" />
        </g>
      ))}
      {circuit.gates.map((gate, i) => {
        const x = xOf(gate.column);
        if (gate.qubits.length === 1) {
          return (
            <g key={`g-${i}`} data-gate={gate.name}>
              <rect x={x - 17} y={yOf(gate.qubits[0]) - 13} width={34} height={26} rx={4} className="fill-surface" stroke="currentColor" />
              <text x={x} y={yOf(gate.qubits[0]) + 4} textAnchor="middle" className="fill-current text-caption font-mono">{gate.name}</text>
            </g>
          );
        }
        const ys = gate.qubits.map(yOf);
        return (
          <g key={`g-${i}`} data-gate={gate.name}>
            <line x1={x} y1={Math.min(...ys)} x2={x} y2={Math.max(...ys)} stroke="currentColor" strokeWidth="1.5" />
            {gate.qubits.map((q, qi) => (
              <g key={`${i}-${qi}`}>
                <circle cx={x} cy={yOf(q)} r={4} className="fill-current" />
                {qi === 0 && gate.qubits.length === 2 && <text x={x + 8} y={yOf(q) - 6} className="fill-current text-caption font-mono">{gate.name}</text>}
              </g>
            ))}
          </g>
        );
      })}
      {circuit.measures.map((m, i) => {
        const x = xOf(m.column);
        return (
          <g key={`m-${i}`} data-gate="measure">
            <rect x={x - 15} y={yOf(m.qubit) - 12} width={30} height={24} rx={3} className="fill-surface" stroke="currentColor" />
            <text x={x} y={yOf(m.qubit) + 4} textAnchor="middle" className="fill-current text-caption font-mono">M</text>
          </g>
        );
      })}
    </svg>
  );
}
