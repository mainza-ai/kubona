import { describe, expect, it } from 'vitest';
import { pesMarkerCoordinates } from './SpatialCanvas3D';

// F-16: measured PES points map onto the terrain's x axis using the same
// (R - R_eq)/0.4 scale and carry their ±uncertainty half-height.
describe('pesMarkerCoordinates', () => {
  it('maps bond distances and uncertainty onto terrain coordinates', () => {
    const out = pesMarkerCoordinates([
      { bond_distance: 0.735, energy: -1.13, uncertainty_mha: 4 },
      { bond_distance: 0.935, energy: -1.1, uncertainty_mha: 6 },
    ], 0.735);
    expect(out).toHaveLength(2);
    expect(out[0].x).toBeCloseTo(0, 10);
    expect(out[1].x).toBeCloseTo(0.5, 10);
    expect(out[0].halfHeight).toBeCloseTo(0.004, 10);
    expect(out[1].halfHeight).toBeCloseTo(0.006, 10);
  });

  it('drops non-finite rows instead of drawing garbage', () => {
    const out = pesMarkerCoordinates([
      { bond_distance: Number.NaN, energy: -1 },
      { bond_distance: 0.8, energy: -1.1 },
    ], 0.735);
    expect(out).toHaveLength(1);
    expect(out[0].x).toBeCloseTo((0.8 - 0.735) / 0.4, 10);
  });
});
