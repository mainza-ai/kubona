import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  packParamsUniformBuffer,
  startBloodWebGpuCanvas,
  type BloodShaderControlsManifest,
} from './webgpu-engine';

const SAMPLE_MANIFEST: BloodShaderControlsManifest = {
  v: 1,
  shader: 'orbital_density',
  name: '3D Orbital Density',
  about: 'Raymarched molecular orbital',
  animated: true,
  size: 64,
  params: [
    { key: 'bond_distance', type: 'f32', offset: 0, control: 'slider', lanes: [0.735] },
    { key: 'molecule_id', type: 'u32', offset: 4, control: 'select', default: 2 },
    { key: 'mode', type: 'i32', offset: 8, control: 'slider', value: -3 },
    { key: 'pan', type: 'vec2f', offset: 16, control: 'xy', lanes: [0.25, -0.5] },
    { key: 'tint', type: 'vec3f', offset: 32, control: 'color', value: '#ff8000' },
    { key: 'rgba', type: 'vec4f', offset: 48, control: 'color', lanes: [0.2, 0.4, 0.6, 0.8] },
  ],
};

function makeFakeCanvas() {
  const listeners = new Map<string, EventListener>();
  const ctx = {
    configure: vi.fn(),
    getCurrentTexture: vi.fn(() => ({ createView: vi.fn(() => ({})) })),
  };
  const canvas = {
    width: 320,
    height: 200,
    parentElement: null as HTMLElement | null,
    getContext: vi.fn((kind: string) => (kind === 'webgpu' ? ctx : null)),
    getBoundingClientRect: vi.fn(() => ({ left: 0, top: 0, width: 320, height: 200 })),
    addEventListener: vi.fn((ev: string, fn: EventListener) => {
      listeners.set(ev, fn);
    }),
    removeEventListener: vi.fn((ev: string) => {
      listeners.delete(ev);
    }),
  } as unknown as HTMLCanvasElement;
  return { canvas, ctx, listeners };
}

function makeFakeGpu(opts: { bright?: boolean; validationErr?: unknown; noAdapter?: boolean } = {}) {
  const pixels = new Uint8Array(256 * 40);
  if (opts.bright !== false) {
    for (let i = 0; i < 64 * 40; i += 1) {
      const o = i * 4;
      pixels[o] = (i % 2) === 0 ? 220 : 20;
      pixels[o + 1] = (i % 3) === 0 ? 200 : 30;
      pixels[o + 2] = 240;
      pixels[o + 3] = 255;
    }
  }
  const writeBuffer = vi.fn();
  const submit = vi.fn();
  const device = {
    createShaderModule: vi.fn(() => ({})),
    createBuffer: vi.fn(() => ({
      mapAsync: vi.fn(async () => {}),
      getMappedRange: vi.fn(() => pixels.buffer),
      unmap: vi.fn(),
      destroy: vi.fn(),
    })),
    createTexture: vi.fn(() => ({
      createView: vi.fn(() => ({})),
      destroy: vi.fn(),
    })),
    createRenderPipeline: vi.fn(() => ({
      getBindGroupLayout: vi.fn(() => ({})),
    })),
    createBindGroup: vi.fn(() => ({})),
    createCommandEncoder: vi.fn(() => ({
      beginRenderPass: vi.fn(() => ({
        setPipeline: vi.fn(),
        setBindGroup: vi.fn(),
        draw: vi.fn(),
        end: vi.fn(),
      })),
      copyTextureToBuffer: vi.fn(),
      finish: vi.fn(() => ({})),
    })),
    queue: { writeBuffer, submit },
    pushErrorScope: vi.fn(),
    popErrorScope: vi.fn(async () => opts.validationErr ?? null),
    destroy: vi.fn(),
  };
  const gpu = {
    requestAdapter: vi.fn(async () => (opts.noAdapter ? null : { requestDevice: vi.fn(async () => device) })),
    getPreferredCanvasFormat: vi.fn(() => 'bgra8unorm'),
  };
  return { gpu, device, writeBuffer, submit };
}

describe('webgpu-engine (VIS2-01 / VIS3-01)', () => {
  const origNav = globalThis.navigator;
  const origRaf = globalThis.requestAnimationFrame;
  const origCancelRaf = globalThis.cancelAnimationFrame;

  afterEach(() => {
    vi.restoreAllMocks();
    Object.defineProperty(globalThis, 'navigator', { value: origNav, configurable: true });
    globalThis.requestAnimationFrame = origRaf;
    globalThis.cancelAnimationFrame = origCancelRaf;
  });

  it('packs f32, u32, i32, vec2f, vec3f hex/array, and vec4f lanes with overrides at exact byte offsets', () => {
    const bytes = packParamsUniformBuffer(SAMPLE_MANIFEST, { bond_distance: 2.2, molecule_id: 3 });
    const view = new DataView(bytes.buffer);
    expect(bytes.byteLength).toBe(64);
    expect(view.getFloat32(0, true)).toBeCloseTo(2.2, 4);
    expect(view.getUint32(4, true)).toBe(3);
    expect(view.getInt32(8, true)).toBe(-3);
    expect(view.getFloat32(16, true)).toBeCloseTo(0.25, 4);
    expect(view.getFloat32(20, true)).toBeCloseTo(-0.5, 4);
    expect(view.getFloat32(32, true)).toBeCloseTo(1.0, 2);
    expect(view.getFloat32(36, true)).toBeCloseTo(128 / 255, 2);
    expect(view.getFloat32(40, true)).toBeCloseTo(0.0, 2);
    expect(view.getFloat32(48, true)).toBeCloseTo(0.2, 4);
    expect(view.getFloat32(60, true)).toBeCloseTo(0.8, 4);

    // Falls back gracefully for invalid color string and out-of-range offsets
    const fallbackBytes = packParamsUniformBuffer(
      {
        ...SAMPLE_MANIFEST,
        size: 16,
        params: [
          { key: 'c', type: 'vec3f', offset: 0, control: 'color', value: 'bad' },
          { key: 'oob', type: 'f32', offset: 99, control: 'slider', value: 1 },
        ],
      },
      {},
    );
    const fv = new DataView(fallbackBytes.buffer);
    expect(fv.getFloat32(0, true)).toBeCloseTo(0.1, 4);
  });

  it('starts WebGPU session with shader_fs_pm premultiplied alpha, verifies non-blank luminance, updates params, and destroys cleanly', async () => {
    const { gpu, device, writeBuffer } = makeFakeGpu({ bright: true });
    Object.defineProperty(globalThis, 'navigator', { value: { gpu }, configurable: true });
    globalThis.requestAnimationFrame = vi.fn(() => 1);
    globalThis.cancelAnimationFrame = vi.fn();

    const { canvas, ctx, listeners } = makeFakeCanvas();
    const session = await startBloodWebGpuCanvas(
      canvas,
      'fn shader_vs() {} fn shader_fs_pm() {}',
      SAMPLE_MANIFEST,
      { bond_distance: 1.4 },
    );
    expect(session).not.toBeNull();
    expect(ctx.configure).toHaveBeenCalledWith(expect.objectContaining({ alphaMode: 'premultiplied' }));
    expect(session?.isWebGpuActive()).toBe(true);
    expect(session?.getFps()).toBe(60);

    const stats = await session!.measureFrame();
    expect(stats.blank).toBe(false);
    expect(stats.std).toBeGreaterThan(20);

    // Exercise pointer move, contentvisibility pause/resume, and live setParam
    listeners.get('pointermove')?.({ clientX: 160, clientY: 100 } as PointerEvent);
    listeners.get('contentvisibilityautostatechange')?.({ skipped: true } as unknown as Event);
    listeners.get('contentvisibilityautostatechange')?.({ skipped: false } as unknown as Event);
    session?.setParam('bond_distance', 2.4);
    expect(writeBuffer).toHaveBeenCalled();

    session?.destroy();
    expect(device.destroy).toHaveBeenCalled();
  });

  it('detects blank headless WebGPU frames, validation errors, and missing adapters', async () => {
    const { gpu: blankGpu } = makeFakeGpu({ bright: false });
    Object.defineProperty(globalThis, 'navigator', { value: { gpu: blankGpu }, configurable: true });
    globalThis.requestAnimationFrame = vi.fn(() => 1);
    globalThis.cancelAnimationFrame = vi.fn();

    const { canvas } = makeFakeCanvas();
    const blankSession = await startBloodWebGpuCanvas(canvas, 'fn shader_vs() {} fn shader_fs() {}', SAMPLE_MANIFEST);
    expect(blankSession).not.toBeNull();
    const blankStats = await blankSession!.measureFrame();
    expect(blankStats.blank).toBe(true);
    blankSession!.destroy();

    const { gpu: errGpu } = makeFakeGpu({ validationErr: { message: 'invalid wgsl' } });
    Object.defineProperty(globalThis, 'navigator', { value: { gpu: errGpu }, configurable: true });
    expect(await startBloodWebGpuCanvas(canvas, 'broken', SAMPLE_MANIFEST)).toBeNull();

    const { gpu: noAdp } = makeFakeGpu({ noAdapter: true });
    Object.defineProperty(globalThis, 'navigator', { value: { gpu: noAdp }, configurable: true });
    expect(await startBloodWebGpuCanvas(canvas, 'fn shader_vs() {}', SAMPLE_MANIFEST)).toBeNull();
  });

  it('invokes requestAnimationFrame tick, updates FPS callback, and handles missing webgpu context or exceptions', async () => {
    const { gpu } = makeFakeGpu({ bright: true });
    Object.defineProperty(globalThis, 'navigator', { value: { gpu }, configurable: true });
    const rafQueue: FrameRequestCallback[] = [];
    globalThis.requestAnimationFrame = vi.fn((cb: FrameRequestCallback) => {
      rafQueue.push(cb);
      return rafQueue.length;
    });
    globalThis.cancelAnimationFrame = vi.fn();

    const onFps = vi.fn();
    const { canvas } = makeFakeCanvas();
    const session = await startBloodWebGpuCanvas(
      canvas,
      'fn shader_vs() {} fn shader_fs_pm() {}',
      SAMPLE_MANIFEST,
      { pan: [1.0, 2.0], tint: [0.5, 0.25, 0.75], rgba: [0.1, 0.2, 0.3, 0.9] },
      onFps,
    );
    expect(session).not.toBeNull();
    // Trigger tick past 500ms window to exercise FPS computation branch
    const now = performance.now();
    rafQueue[0]?.(now + 650);
    expect(onFps).toHaveBeenCalled();
    expect(session!.getFps()).toBeGreaterThanOrEqual(1);
    session!.destroy();

    // Missing webgpu context returns null
    const badCanvas = {
      width: 100,
      height: 100,
      getContext: vi.fn(() => null),
    } as unknown as HTMLCanvasElement;
    expect(await startBloodWebGpuCanvas(badCanvas, 'fn shader_vs() {}', SAMPLE_MANIFEST)).toBeNull();

    // No navigator.gpu returns null
    Object.defineProperty(globalThis, 'navigator', { value: {}, configurable: true });
    expect(await startBloodWebGpuCanvas(canvas, 'fn shader_vs() {}', SAMPLE_MANIFEST)).toBeNull();
  });
});
