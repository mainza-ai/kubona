import { describe, expect, it } from 'vitest';
import { admetGeometry, bondAngle, builtinGeometry, builtinKey, parseXyz, project2D } from './molecule-geometry';

describe('shared molecule geometry', () => {
  it('recognizes built-ins and keeps the H2O experimental angle', () => {
    expect(builtinKey('H2O')).toBe('H2O');
    expect(builtinKey('water campaign')).toBe('H2O');
    expect(builtinKey('QEC surface d5')).toBeNull();
    const water = builtinGeometry('H2O')!;
    expect(water.atoms).toHaveLength(3);
    expect(bondAngle(water, 1, 0, 2)).toBeCloseTo(104.5, 1);
  });

  it('parses an XYZ block and infers bonds', () => {
    const geom = parseXyz('3\nwater\nO 0 0 0\nH 0.756 0.585 0\nH -0.756 0.585 0\n')!;
    expect(geom.atoms.map((a) => a.element)).toEqual(['O', 'H', 'H']);
    expect(geom.bonds).toHaveLength(2);
    expect(project2D(geom, 384, 180)).toHaveLength(3);
  });

  it('uses RDKit-served atoms and bonds when present', () => {
    const geom = admetGeometry({
      smiles: 'CCO', atoms: [{ element: 'C', x: 0, y: 0 }, { element: 'O', x: 1, y: 0 }],
      bonds: [[0, 1]],
    })!;
    expect(geom.source).toBe('rdkit');
    expect(geom.atoms).toHaveLength(2);
    expect(geom.bonds).toEqual([[0, 1]]);
  });

  it('returns null for a payload with no atoms', () => {
    expect(admetGeometry({ smiles: 'C' })).toBeNull();
  });
});
