import { describe, expect, it } from 'vitest';
import { moleculeGeometry } from './SpatialCanvas3D';

describe('moleculeGeometry', () => {
  it('gives H2O three atoms and the 104.5° bond angle', () => {
    const g = moleculeGeometry('H2O');
    expect(g.atoms).toHaveLength(3);
    const [o, h1, h2] = g.atoms;
    const v1 = [h1.x - o.x, h1.y - o.y, h1.z - o.z];
    const v2 = [h2.x - o.x, h2.y - o.y, h2.z - o.z];
    const dot = v1[0] * v2[0] + v1[1] * v2[1] + v1[2] * v2[2];
    const n1 = Math.hypot(...v1);
    const n2 = Math.hypot(...v2);
    const angle = (Math.acos(dot / (n1 * n2)) * 180) / Math.PI;
    expect(angle).toBeCloseTo(104.5, 1);
    expect(g.bonds).toEqual([[0, 1], [0, 2]]);
  });

  it('refuses an unknown target instead of substituting H2', () => {
    expect(moleculeGeometry('unknown').atoms).toEqual([]);
    expect(moleculeGeometry('QEC surface d5').atoms).toEqual([]);
  });
});
