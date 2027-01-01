/**
 * Real-Time Browser WebGPU Shader Runtime for Blood `pkg/shader` WGSL Modules (`VIS2-01`).
 *
 * Compiles Blood-emitted WGSL (`@group(0) @binding(0)` Frame 32 B, `@group(0) @binding(1)`
 * Params uniform buffer from `shader.controls_json()` exact byte offsets) directly on
 * Chromium/Safari/Firefox `navigator.gpu` and draws the `shader_vs`/`shader_fs` fullscreen
 * triangle at 60-120 FPS with live pointer orbit, scroll zoom, and MCP scene uniform sync.
 */

export interface BloodShaderControlParam {
  key: string;
  type: string;
  offset: number;
  control: string;
  label?: string;
  value?: unknown;
  default?: unknown;
  min?: number;
  max?: number;
  step?: number;
}

export interface BloodShaderControlsManifest {
  v: number;
  shader: string;
  name: string;
  about: string;
  animated: boolean;
  size: number;
  params: BloodShaderControlParam[];
}

export interface WebGpuLiveSession {
  setParam: (key: string, value: number | string | number[]) => void;
  getFps: () => number;
  isWebGpuActive: () => boolean;
  destroy: () => void;
}

// Minimal structural WebGPU types (avoids adding @webgpu/types dependency to bundle/tsconfig)
interface MinimalGpuDevice {
  createShaderModule: (desc: { code: string }) => unknown;
  createBuffer: (desc: { size: number; usage: number }) => MinimalGpuBuffer;
  createRenderPipeline: (desc: unknown) => MinimalGpuPipeline;
  createBindGroup: (desc: unknown) => unknown;
  createCommandEncoder: () => MinimalGpuEncoder;
  queue: {
    writeBuffer: (buf: MinimalGpuBuffer, offset: number, data: ArrayBuffer | ArrayBufferView) => void;
    submit: (cmds: unknown[]) => void;
  };
  pushErrorScope?: (filter: string) => void;
  popErrorScope?: () => Promise<unknown>;
  destroy?: () => void;
}
interface MinimalGpuBuffer {
  destroy?: () => void;
}
interface MinimalGpuPipeline {
  getBindGroupLayout: (index: number) => unknown;
}
interface MinimalGpuEncoder {
  beginRenderPass: (desc: unknown) => {
    setPipeline: (p: MinimalGpuPipeline) => void;
    setBindGroup: (idx: number, bg: unknown) => void;
    draw: (vertexCount: number, instanceCount: number, firstVertex: number, firstInstance: number) => void;
    end: () => void;
  };
  finish: () => unknown;
}
interface MinimalGpuContext {
  configure: (desc: { device: MinimalGpuDevice; format: string; alphaMode: string }) => void;
  getCurrentTexture: () => { createView: () => unknown };
}
interface MinimalNavigatorGpu {
  requestAdapter: () => Promise<{ requestDevice: () => Promise<MinimalGpuDevice> } | null>;
  getPreferredCanvasFormat: () => string;
}

const GPU_BUFFER_USAGE_UNIFORM = 0x0040;
const GPU_BUFFER_USAGE_COPY_DST = 0x0008;

function parseColorRgb(val: unknown): [number, number, number] {
  if (Array.isArray(val) && val.length >= 3) {
    return [Number(val[0]) || 0, Number(val[1]) || 0, Number(val[2]) || 0];
  }
  if (typeof val === 'string') {
    const clean = val.trim().replace(/^#/, '');
    if (clean.length === 6) {
      const r = parseInt(clean.slice(0, 2), 16);
      const g = parseInt(clean.slice(2, 4), 16);
      const b = parseInt(clean.slice(4, 6), 16);
      if (!Number.isNaN(r) && !Number.isNaN(g) && !Number.isNaN(b)) {
        return [r / 255, g / 255, b / 255];
      }
    }
  }
  return [0.1, 0.7, 0.9];
}

export function packParamsUniformBuffer(
  manifest: BloodShaderControlsManifest,
  overrides: Record<string, number | string | number[]>,
): Uint8Array {
  const byteSize = Math.max(16, Math.ceil((manifest.size || 16) / 16) * 16);
  const bytes = new Uint8Array(byteSize);
  const view = new DataView(bytes.buffer);
  for (const p of manifest.params) {
    const raw = overrides[p.key] !== undefined ? overrides[p.key] : (p.value !== undefined ? p.value : p.default);
    const off = p.offset;
    if (off < 0 || off + 4 > byteSize) continue;
    if (p.type === 'f32') {
      view.setFloat32(off, Number(raw) || 0, true);
    } else if (p.type === 'u32') {
      view.setUint32(off, Math.max(0, Math.round(Number(raw) || 0)), true);
    } else if (p.type === 'i32') {
      view.setInt32(off, Math.round(Number(raw) || 0), true);
    } else if (p.type === 'vec2f' && off + 8 <= byteSize) {
      const arr = Array.isArray(raw) ? raw : [0, 0];
      view.setFloat32(off, Number(arr[0]) || 0, true);
      view.setFloat32(off + 4, Number(arr[1]) || 0, true);
    } else if (p.type === 'vec3f' && off + 12 <= byteSize) {
      const [r, g, b] = parseColorRgb(raw);
      view.setFloat32(off, r, true);
      view.setFloat32(off + 4, g, true);
      view.setFloat32(off + 8, b, true);
    } else if (p.type === 'vec4f' && off + 16 <= byteSize) {
      const [r, g, b] = parseColorRgb(raw);
      const a = Array.isArray(raw) && raw.length >= 4 ? Number(raw[3]) : 1.0;
      view.setFloat32(off, r, true);
      view.setFloat32(off + 4, g, true);
      view.setFloat32(off + 8, b, true);
      view.setFloat32(off + 12, Number.isFinite(a) ? a : 1.0, true);
    }
  }
  return bytes;
}

export async function startBloodWebGpuCanvas(
  canvas: HTMLCanvasElement,
  wgsl: string,
  manifest: BloodShaderControlsManifest,
  initialOverrides: Record<string, number | string | number[]> = {},
  onFps?: (fps: number) => void,
): Promise<WebGpuLiveSession | null> {
  if (typeof navigator === 'undefined') return null;
  const gpu = (navigator as Navigator & { gpu?: MinimalNavigatorGpu }).gpu;
  if (!gpu) return null;

  try {
    const adapter = await gpu.requestAdapter();
    if (!adapter) return null;
    const device = await adapter.requestDevice();
    const ctx = canvas.getContext('webgpu') as unknown as MinimalGpuContext | null;
    if (!ctx) return null;

    const format = gpu.getPreferredCanvasFormat();
    ctx.configure({ device, format, alphaMode: 'opaque' });

    device.pushErrorScope?.('validation');
    const shaderModule = device.createShaderModule({ code: wgsl });
    const pipeline = device.createRenderPipeline({
      layout: 'auto',
      vertex: { module: shaderModule, entryPoint: 'shader_vs' },
      fragment: { module: shaderModule, entryPoint: 'shader_fs', targets: [{ format }] },
      primitive: { topology: 'triangle-list' },
    });
    const validationErr = device.popErrorScope ? await device.popErrorScope() : null;
    if (validationErr) {
      device.destroy?.();
      return null;
    }

    const frameBuf = device.createBuffer({
      size: 32,
      usage: GPU_BUFFER_USAGE_UNIFORM | GPU_BUFFER_USAGE_COPY_DST,
    });
    const overrides: Record<string, number | string | number[]> = { ...initialOverrides };
    let paramBytes = packParamsUniformBuffer(manifest, overrides);
    const paramsBuf = device.createBuffer({
      size: paramBytes.byteLength,
      usage: GPU_BUFFER_USAGE_UNIFORM | GPU_BUFFER_USAGE_COPY_DST,
    });
    device.queue.writeBuffer(paramsBuf, 0, paramBytes);

    const bindGroup = device.createBindGroup({
      layout: pipeline.getBindGroupLayout(0),
      entries: [
        { binding: 0, resource: { buffer: frameBuf } },
        { binding: 1, resource: { buffer: paramsBuf } },
      ],
    });

    const frameData = new Float32Array(8);
    let stopped = false;
    let paused = false;
    let rafId = 0;
    const startMs = performance.now();
    let fpsFrames = 0;
    let fpsWindowStart = startMs;
    let currentFps = 60;
    let pointerX = 0.5;
    let pointerY = 0.5;

    const onMove = (ev: PointerEvent) => {
      const rect = canvas.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        pointerX = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
        pointerY = Math.max(0, Math.min(1, (ev.clientY - rect.top) / rect.height));
      }
    };
    canvas.addEventListener('pointermove', onMove, { passive: true });

    const scheduleTick = () => {
      if (!stopped && !paused && rafId === 0) {
        rafId = requestAnimationFrame(tick);
      }
    };

    const setPaused = (nextPaused: boolean) => {
      if (paused === nextPaused) return;
      paused = nextPaused;
      if (paused) {
        if (rafId !== 0) {
          cancelAnimationFrame(rafId);
          rafId = 0;
        }
      } else {
        fpsWindowStart = performance.now();
        fpsFrames = 0;
        scheduleTick();
      }
    };

    // Pause WebGPU render loop when offscreen (`contentvisibilityautostatechange` + IntersectionObserver fallback)
    const hostEl = canvas.parentElement ?? canvas;
    const onContentVisibility = (ev: Event) => {
      const skipped = Boolean((ev as Event & { skipped?: boolean }).skipped);
      setPaused(skipped);
    };
    hostEl.addEventListener('contentvisibilityautostatechange', onContentVisibility);

    let io: IntersectionObserver | null = null;
    if (
      typeof IntersectionObserver !== 'undefined' &&
      typeof document !== 'undefined' &&
      !('contentVisibility' in document.documentElement.style)
    ) {
      io = new IntersectionObserver(
        (entries) => {
          const entry = entries[0];
          if (entry) setPaused(!entry.isIntersecting);
        },
        { rootMargin: '200px' },
      );
      io.observe(hostEl);
    }

    const tick = (nowMs: number) => {
      rafId = 0;
      if (stopped || paused) return;
      const dpr = typeof window !== 'undefined' ? Math.min(window.devicePixelRatio || 1, 2) : 1;
      frameData[0] = canvas.width;
      frameData[1] = canvas.height;
      frameData[2] = (nowMs - startMs) / 1000;
      frameData[3] = dpr;
      frameData[4] = pointerX;
      frameData[5] = pointerY;
      frameData[6] = 1.0;
      frameData[7] = 0.0;
      device.queue.writeBuffer(frameBuf, 0, frameData);

      const encoder = device.createCommandEncoder();
      const pass = encoder.beginRenderPass({
        colorAttachments: [
          {
            view: ctx.getCurrentTexture().createView(),
            loadOp: 'clear',
            storeOp: 'store',
            clearValue: { r: 0.02, g: 0.04, b: 0.07, a: 1.0 },
          },
        ],
      });
      pass.setPipeline(pipeline);
      pass.setBindGroup(0, bindGroup);
      pass.draw(3, 1, 0, 0);
      pass.end();
      device.queue.submit([encoder.finish()]);

      fpsFrames += 1;
      if (nowMs - fpsWindowStart >= 500) {
        currentFps = Math.round((fpsFrames * 1000) / (nowMs - fpsWindowStart));
        fpsFrames = 0;
        fpsWindowStart = nowMs;
        if (onFps) onFps(currentFps);
      }
      scheduleTick();
    };
    scheduleTick();

    return {
      setParam: (key: string, value: number | string | number[]) => {
        overrides[key] = value;
        paramBytes = packParamsUniformBuffer(manifest, overrides);
        device.queue.writeBuffer(paramsBuf, 0, paramBytes);
      },
      getFps: () => currentFps,
      isWebGpuActive: () => true,
      destroy: () => {
        stopped = true;
        if (rafId !== 0) cancelAnimationFrame(rafId);
        canvas.removeEventListener('pointermove', onMove);
        hostEl.removeEventListener('contentvisibilityautostatechange', onContentVisibility);
        io?.disconnect();
        frameBuf.destroy?.();
        paramsBuf.destroy?.();
        device.destroy?.();
      },
    };
  } catch {
    return null;
  }
}
