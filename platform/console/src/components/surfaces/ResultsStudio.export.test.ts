import { describe, expect, it } from 'vitest';
import { buildBibtex, buildLatexTable, buildLeanAttestation } from './ResultsStudio';

describe('ResultsStudio export formats (F-14)', () => {
  it('builds a LaTeX table from measured points', () => {
    const tex = buildLatexTable([
      { bond_distance: 0.74, energy: -1.137, uncertainty: 0.001, delta_mha: 0.2 },
      { bond_distance: 0.9, energy: Number.NaN },
    ]);
    expect(tex).toContain('\\begin{table}');
    expect(tex).toContain('0.740000 & -1.137000 & 0.001000 & 0.200000 \\\\');
    expect((tex.match(/\\\\/g) ?? []).length).toBeGreaterThanOrEqual(2);
    expect(tex).not.toContain('NaN');
  });

  it('records provenance in a valid Lean 4 declaration without asserting a theorem', () => {
    const lean = buildLeanAttestation('abc123', true);
    expect(lean).toContain('namespace Kubona');
    expect(lean).toContain('def astHash : String := "abc123"');
    expect(lean).toContain('def claimVerified : Bool := true');
    expect(lean).not.toContain('theorem ');
    const empty = buildLeanAttestation('UNVERIFIED', false);
    expect(empty).toContain('def astHash : String := ""');
    expect(empty).toContain('Bool := false');
  });

  it('round-trips bibliography entries to BibTeX', () => {
    const bib = buildBibtex([
      { id: 'smith2024', title: 'Quantum Advantage', authors: 'Smith, A; Doe, B', year: '2024', doi: '10.1/x' },
      { title: '' },
    ]);
    expect(bib).toContain('@article{smith2024,');
    expect(bib).toContain('title = {Quantum Advantage}');
    expect(bib).toContain('doi = {10.1/x}');
    expect(bib).not.toContain('@article{entry');
  });
});
