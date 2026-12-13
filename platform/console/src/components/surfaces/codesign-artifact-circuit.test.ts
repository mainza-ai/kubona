import { describe, expect, it } from 'vitest';
import { artifactToQasm } from './CodesignCockpit';

describe('artifactToQasm', () => {
  it('renders a multi-qubit artifact as OpenQASM 2', () => {
    const qasm = artifactToQasm([['ccx', [0, 1, 2], []], ['rz', [2], [0.5]]]);
    expect(qasm).toContain('qreg q[3];');
    expect(qasm).toContain('ccx q[0],q[1],q[2];');
    expect(qasm).toContain('rz(0.5) q[2];');
  });
  it('returns an empty string for a non-array artifact', () => {
    expect(artifactToQasm({})).toBe('');
  });
});
