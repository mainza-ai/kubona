import { describe, expect, it } from 'vitest';
import {
  admetGeometry,
  bondAngle,
  builtinGeometry,
  builtinKey,
  parseXyz,
  project2D,
  recordedGeometry,
} from './molecule-geometry';

describe('molecule-geometry', () => {
  it('resolves built-in keys from formula tokens and common names', () => {
    expect(builtinKey('H2O ground state')).toBe('H2O');
    expect(builtinKey(undefined, 'LiH')).toBe('LIH');
    expect(builtinKey('liquid water dimer')).toBe('H2O');
    expect(builtinKey('molecular hydrogen')).toBe('H2');
    expect(builtinKey('lithium hydride')).toBe('LIH');
    expect(builtinKey('beryllium hydride')).toBe('BEH2');
    expect(builtinKey('ammonia inversion')).toBe('NH3');
    expect(builtinKey('methane combustion')).toBe('CH4');
    expect(builtinKey('nitrogen triple bond')).toBe('N2');
    expect(builtinKey('carbon dioxide capture')).toBe('CO2');
    expect(builtinKey('surface code [[49,1,7]]')).toBeNull();
  });

  it('returns builtinGeometry for known keys and null otherwise', () => {
    const water = builtinGeometry('H2O');
    expect(water?.atoms).toHaveLength(3);
    expect(water?.bonds).toHaveLength(2);
    expect(water?.source).toBe('builtin');
    expect(builtinGeometry('UNKNOWN')).toBeNull();
  });

  it('parses XYZ blocks with and without headers and infers covalent bonds', () => {
    expect(parseXyz('')).toBeNull();
    expect(parseXyz('not an xyz block')).toBeNull();

    const withHeader = parseXyz([
      '3',
      'Water molecule',
      'O 0.0 0.0 0.0',
      'H 0.756 0.585 0.0',
      'H -0.756 0.585 0.0',
      'bad line',
      '123 0 0 0',
      'X NaN 0 0',
    ].join('\n'));
    expect(withHeader).not.toBeNull();
    expect(withHeader?.atoms).toHaveLength(3);
    expect(withHeader?.bonds).toEqual([[0, 1], [0, 2]]);

    // Headerless XYZ + exotic element fallback radius + distant unbonded atom
    const noHeader = parseXyz([
      'Fe 0.0 0.0 0.0',
      'Fe 1.2 0.0 0.0',
      'Xe 10.0 10.0 10.0',
    ].join('\n'));
    expect(noHeader?.atoms).toHaveLength(3);
    expect(noHeader?.bonds).toEqual([[0, 1]]);
  });

  it('normalizes recorded optimized geometries and ignores malformed entries', () => {
    expect(recordedGeometry(null)).toBeNull();
    expect(recordedGeometry([])).toBeNull();
    expect(recordedGeometry([{ symbol: '', x: 0, y: 0 }, { element: 'H', x: Number.NaN, y: 0 }])).toBeNull();

    const geom = recordedGeometry([
      { symbol: 'H', x: 0, y: 0 },
      { element: 'H', x: 0.74, y: 0, z: 0 },
      { element: 'Ar', x: 5, y: 5, z: 5 },
      { x: 1, y: 2 },
    ]);
    expect(geom).not.toBeNull();
    expect(geom?.source).toBe('recorded');
    expect(geom?.atoms).toHaveLength(3);
    expect(geom?.bonds).toEqual([[0, 1]]);
  });

  it('normalizes RDKit ADMET geometries with explicit bonds and inferred fallback', () => {
    expect(admetGeometry(null)).toBeNull();
    expect(admetGeometry({ atoms: [] })).toBeNull();
    expect(admetGeometry({ atoms: [{ element: '', x: 0, y: 0 }] })).toBeNull();

    const explicit = admetGeometry({
      smiles: 'O',
      atoms: [
        { element: 'O', x: 0, y: 0 },
        { element: 'H', x: 0.75, y: 0.58, z: 0 },
        { element: 123, x: 0, y: 0 },
      ],
      bonds: [[0, 1], [0, 99], 'bad'],
    });
    expect(explicit?.source).toBe('rdkit');
    expect(explicit?.label).toBe('O');
    expect(explicit?.bonds).toEqual([[0, 1]]);

    const inferred = admetGeometry({
      atoms: [
        { element: 'H', x: 0, y: 0 },
        { element: 'H', x: 0.74, y: 0 },
      ],
      bonds: [[0, 5]],
    });
    expect(inferred?.label).toBe('SMILES geometry');
    expect(inferred?.bonds).toEqual([[0, 1]]);
  });

  it('projects 3D coordinates into a 2D viewbox and computes bond angles', () => {
    const water = builtinGeometry('H2O')!;
    const projected = project2D(water, 200, 100);
    expect(projected).toHaveLength(3);
    expect(projected.every((p) => Number.isFinite(p.px) && Number.isFinite(p.py))).toBe(true);

    const deg = bondAngle(water, 1, 0, 2);
    expect(deg).not.toBeNull();
    expect(deg!).toBeGreaterThan(100);
    expect(deg!).toBeLessThan(110);

    // Edge cases: invalid index & zero-length bond vector
    expect(bondAngle(water, 0, 1, 99)).toBeNull();
    const coincident = {
      atoms: [{ element: 'H', x: 0, y: 0 }, { element: 'H', x: 0, y: 0 }, { element: 'H', x: 1, y: 0 }],
      bonds: [] as Array<[number, number]>,
      source: 'builtin' as const,
      label: 'zero',
    };
    expect(bondAngle(coincident, 0, 1, 2)).toBeNull();
  });
});
