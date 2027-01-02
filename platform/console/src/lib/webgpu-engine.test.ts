import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  packParamsUniformBuffer,
  startBloodWebGpuCanvas,
  type BloodShaderControlsManifest,
} from './webgpu-engine';

describe('webgpu-engine uniform packing & live GPU session lifecycle', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    Object.defineProperty(globalThis, 'navigator', { value: undefined, configurable: true });
    Object.defineProperty(globalThis, 'requestAnimationFrame', { value: undefined, configurable: true });
    Object.defineProperty(globalThis, 'cancelAnimationFrame', { value: undefined, configurable: true });
  });

  it('packs f32, u32, i32, vec2f, vec3f (hex + array), and vec4f uniforms with 16-byte alignment', () => {
    const manifest: BloodShaderControlsManifest = {
      v: 1,
      shader: 'heron_cryostat_156q',
      name: 'Heron',
      about: '156Q Cryostat',
      animated: true,
      size: 64,
      params: [
        { key: 'gain', type: 'f32', offset: 0, control: 'slider', lanes: [1.5] },
        { key: 'mode', type: 'u32', offset: 4, control: 'select', value: 2 },
        { key: 'step', type: 'i32', offset: 8, control: 'slider', default: -3 },
        { key: 'pan', type: 'vec2f', offset: 12, control: 'xy', lanes: [0.25, 0.75] },
        { key: 'tint', type: 'vec3f', offset: 20, control: 'color', value: '#38bdf8' },
        { key: 'rgba', type: 'vec4f', offset: 36, control: 'color', value: [0.2, 0.4, 0.6, 0.8] },
        { key: 'bad_off', type: 'f32', offset: 999, control: 'slider', value: 1 },
      ],
    };

    const buf = packParamsUniformBuffer(manifest, { gain: 2.25, mode: 3, step: -5 });
    expect(buf.byteLength).toBe(64);
    const dv = new DataView(buf.buffer);
    expect(dv.getFloat32(0, true)).toBeCloseTo(2.25, 4);
    expect(dv.getUint32(4, true)).toBe(3);
    expect(dv.getInt32(8, true)).toBe(-5);
    expect(dv.getFloat32(12, true)).toBeCloseTo(0.25, 4);
    expect(dv.getFloat32(16, true)).toBeCloseTo(0.75, 4);
    expect(dv.getFloat32(20, true)).toBeCloseTo(0x38 / 255, 3);
    expect(dv.getFloat32(36, true)).toBeCloseTo(0.2, 4);
    expect(dv.getFloat32(48, true)).toBeCloseTo(0.8, 4);

    // Non-hex vec3f falls back cleanly
    const fallbackBuf = packParamsUniformBuffer(
      { ...manifest, size: 16, params: [{ key: 'c', type: 'vec3f', offset: 0, control: 'color', value: 'invalid' }] },
      {},
    );
    expect(new DataView(fallbackBuf.buffer).getFloat32(0, true)).toBeCloseTo(0.1, 3);
  });

  it('returns null safely when navigator.gpu is unavailable', async () => {
    const res = await startBloodWebGpuCanvas(
      {} as HTMLCanvasElement,
      'fn shade() {}',
      { v: 1, shader: 's', name: 's', about: '', animated: false, size: 16, params: [] },
    );
    expect(res).toBeNull();
  });

  it('runs a full mock WebGPU pipeline lifecycle (render, setParam, measureFrame, visibility pause, destroy)', async () => {
    const listeners = new Map<string, (ev: Event) => void>();
    const fakeCanvas = {
      width: 128,
      height: 80,
      parentElement: {
        addEventListener: (k: string, fn: (ev: Event) => void) => listeners.set(`host:${k}`, fn),
        removeEventListener: vi.fn(),
      },
      addEventListener: (k: string, fn: (ev: Event) => void) => listeners.set(`canvas:${k}`, fn),
      removeEventListener: vi.fn(),
      getBoundingClientRect: () => ({ left: 0, top: 0, width: 128, height: 80 }),
      getContext: () => ({
        configure: vi.fn(),
        getCurrentTexture: () => ({ createView: () => ({}) }),
      }),
    } as unknown as HTMLCanvasElement;

    const pixelData = new Uint8Array(64 * 40 * 4);
    for (let i = 0; i < 64 * 40; i += 1) {
      const v = (i % 2 === 0 ? 220 : 40);
      pixelData[i * 4] = v;
      pixelData[i * 4 + 1] = v;
      pixelData[i * 4 + 2] = v;
      pixelData[i * 4 + 3] = 255;
    }

    const device = {
      pushErrorScope: vi.fn(),
      popErrorScope: vi.fn().mockResolvedValue(null),
      createShaderModule: vi.fn().mockReturnValue({}),
      createRenderPipeline: vi.fn().mockReturnValue({ getBindGroupLayout: () => ({}) }),
      createBuffer: vi.fn().mockImplementation(() => ({
        mapAsync: vi.fn().mockResolvedValue(undefined),
        getMappedRange: () => pixelData.buffer,
        unmap: vi.fn(),
        destroy: vi.fn(),
      })),
      createTexture: vi.fn().mockReturnValue({ createView: () => ({}), destroy: vi.fn() }),
      createBindGroup: vi.fn().mockReturnValue({}),
      createCommandEncoder: vi.fn().mockImplementation(() => ({
        beginRenderPass: () => ({ setPipeline: vi.fn(), setBindGroup: vi.fn(), draw: vi.fn(), end: vi.fn() }),
        copyTextureToBuffer: vi.fn(),
        finish: () => ({}),
      })),
      queue: { writeBuffer: vi.fn(), submit: vi.fn() },
      destroy: vi.fn(),
    };

    Object.defineProperty(globalThis, 'navigator', {
      value: {
        gpu: {
          requestAdapter: vi.fn().mockResolvedValue({ requestDevice: vi.fn().mockResolvedValue(device) }),
          getPreferredCanvasFormat: () => 'bgra8unorm',
        },
      },
      configurable: true,
    });
    const rafQueue: Array<(t: number) => void> = [];
    Object.defineProperty(globalThis, 'requestAnimationFrame', {
      value: (cb: (t: number) => void) => { rafQueue.push(cb); return rafQueue.length; },
      configurable: true,
    });
    Object.defineProperty(globalThis, 'cancelAnimationFrame', { value: vi.fn(), configurable: true });

    const onFps = vi.fn();
    const manifest: BloodShaderControlsManifest = {
      v: 1,
      shader: 'orbital_density',
      name: 'Orbital',
      about: 'Orbital',
      animated: true,
      size: 16,
      params: [{ key: 'bond_distance', type: 'f32', offset: 0, control: 'slider', default: 0.735 }],
    };

    const session = await startBloodWebGpuCanvas(fakeCanvas, 'fn shader_vs() {} fn shader_fs_pm() {}', manifest, {}, onFps);
    expect(session).not.toBeNull();
    expect(session?.isWebGpuActive()).toBe(true);
    expect(session?.getFps()).toBe(60);

    // Exercise pointer move, param update, RAF tick, visibility pause/resume, and frame measurement
    listeners.get('canvas:pointermove')?.({ clientX: 64, clientY: 40 } as unknown as Event);
    session?.setParam('bond_distance', 1.25);
    rafQueue[0]?.(performance.now() + 600);
    expect(onFps).toHaveBeenCalled();

    listeners.get('host:contentvisibilityautostatechange')?.({ skipped: true } as unknown as Event);
    listeners.get('host:contentvisibilityautostatechange')?.({ skipped: false } as unknown as Event);

    const stats = await session!.measureFrame();
    expect(stats.blank).toBe(false);
    expect(stats.std).toBeGreaterThan(20);

    session?.destroy();
    expect(device.destroy).toHaveBeenCalled();
  });

  it('returns null cleanly when WebGPU validation fails', async () => {
    const fakeCanvas = { getContext: () => ({ configure: vi.fn() }) } as unknown as HTMLCanvasElement;
    const device = {
      pushErrorScope: vi.fn(),
      popErrorScope: vi.fn().mockResolvedValue({ message: 'wgsl error' }),
      createShaderModule: vi.fn().mockReturnValue({}),
      createRenderPipeline: vi.fn().mockReturnValue({}),
      destroy: vi.fn(),
    };
    Object.defineProperty(globalThis, 'navigator', {
      value: {
        gpu: {
          requestAdapter: vi.fn().mockResolvedValue({ requestDevice: vi.fn().mockResolvedValue(device) }),
          getPreferredCanvasFormat: () => 'bgra8unorm',
        },
      },
      configurable: true,
    });
    const session = await startBloodWebGpuCanvas(
      fakeCanvas,
      'invalid wgsl',
      { v: 1, shader: 's', name: 's', about: '', animated: false, size: 16, params: [] },
    );
    expect(session).toBeNull();
    expect(device.destroy).toHaveBeenCalled();
  });
});
