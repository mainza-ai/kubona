import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  packParamsUniformBuffer,
  startBloodWebGpuCanvas,
  type BloodShaderControlsManifest,
} from './webgpu-engine';

describe('webgpu-engine (VIS2-01)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('packs Params uniform buffer using exact controls_json byte offsets & 16-byte alignment', () => {
    const manifest: BloodShaderControlsManifest = {
      v: 1,
      shader: 'orbital_density',
      name: 'Orbital Density',
      about: '3D volumetric molecular orbital',
      animated: true,
      size: 20,
      params: [
        { key: 'bond_distance', type: 'f32', offset: 0, control: 'slider', default: 0.735 },
        { key: 'species', type: 'u32', offset: 4, control: 'slider', default: 0 },
        { key: 'tint', type: 'vec3f', offset: 8, control: 'color', default: '#336699' },
      ],
    };

    const bytes = packParamsUniformBuffer(manifest, { bond_distance: 1.25, species: 3 });
    expect(bytes.byteLength).toBe(32); // padded up to 16-byte multiple
    const view = new DataView(bytes.buffer);
    expect(view.getFloat32(0, true)).toBeCloseTo(1.25, 5);
    expect(view.getUint32(4, true)).toBe(3);
    expect(view.getFloat32(8, true)).toBeCloseTo(0x33 / 255, 3);
    expect(view.getFloat32(12, true)).toBeCloseTo(0x66 / 255, 3);
    expect(view.getFloat32(16, true)).toBeCloseTo(0x99 / 255, 3);
  });

  it('returns null cleanly when navigator.gpu is absent (triggers CPU PNG fallback)', async () => {
    const fakeCanvas = {} as HTMLCanvasElement;
    const manifest: BloodShaderControlsManifest = {
      v: 1,
      shader: 'pes_manifold_3d',
      name: 'PES',
      about: 'Morse PES',
      animated: true,
      size: 16,
      params: [],
    };
    const session = await startBloodWebGpuCanvas(fakeCanvas, 'fn shader_fs() {}', manifest);
    expect(session).toBeNull();
  });
});
