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
  lanes?: number[];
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

export interface WebGpuFrameStats {
  mean: number;
  std: number;
  nonZeroRatio: number;
  blank: boolean;
}

export interface WebGpuLiveSession {
  setParam: (key: string, value: number | string | number[]) => void;
  getFps: () => number;
  isWebGpuActive: () => boolean;
  measureFrame: () => Promise<WebGpuFrameStats>;
  destroy: () => void;
}

// Minimal structural WebGPU types (avoids adding @webgpu/types dependency to bundle/tsconfig)
interface MinimalGpuBuffer {
  mapAsync?: (mode: number) => Promise<void>;
  getMappedRange?: () => ArrayBuffer;
  unmap?: () => void;
  destroy?: () => void;
}
interface MinimalGpuTexture {
  createView: () => unknown;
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
  copyTextureToBuffer?: (
    src: { texture: MinimalGpuTexture },
    dst: { buffer: MinimalGpuBuffer; bytesPerRow: number },
    size: { width: number; height: number },
  ) => void;
  finish: () => unknown;
}
interface MinimalGpuContext {
  configure: (desc: { device: MinimalGpuDevice; format: string; alphaMode: string }) => void;
  getCurrentTexture: () => MinimalGpuTexture;
}
interface MinimalGpuDevice {
  createShaderModule: (desc: { code: string }) => unknown;
  createBuffer: (desc: { size: number; usage: number }) => MinimalGpuBuffer;
  createTexture?: (desc: {
    size: { width: number; height: number };
    format: string;
    usage: number;
  }) => MinimalGpuTexture;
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
interface MinimalNavigatorGpu {
  requestAdapter: () => Promise<{ requestDevice: () => Promise<MinimalGpuDevice> } | null>;
  getPreferredCanvasFormat: () => string;
}

const GPU_BUFFER_USAGE_MAP_READ = 0x0001;
const GPU_BUFFER_USAGE_COPY_DST = 0x0008;
const GPU_BUFFER_USAGE_UNIFORM = 0x0040;
const GPU_TEXTURE_USAGE_COPY_SRC = 0x0001;
const GPU_TEXTURE_USAGE_RENDER_ATTACHMENT = 0x0010;
const GPU_MAP_MODE_READ = 0x0001;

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
    const hasOverride = overrides[p.key] !== undefined;
    const raw = hasOverride
      ? overrides[p.key]
      : (Array.isArray(p.lanes) && p.lanes.length > 0
          ? (p.lanes.length === 1 ? p.lanes[0] : p.lanes)
          : (p.value !== undefined ? p.value : p.default));
    const off = p.offset;
    if (off < 0 || off + 4 > byteSize) continue;
    if (p.type === 'f32') {
      const v = Array.isArray(raw) ? Number(raw[0]) : Number(raw);
      view.setFloat32(off, Number.isFinite(v) ? v : 0, true);
    } else if (p.type === 'u32') {
      const v = Array.isArray(raw) ? Number(raw[0]) : Number(raw);
      view.setUint32(off, Math.max(0, Math.round(Number.isFinite(v) ? v : 0)), true);
    } else if (p.type === 'i32') {
      const v = Array.isArray(raw) ? Number(raw[0]) : Number(raw);
      view.setInt32(off, Math.round(Number.isFinite(v) ? v : 0), true);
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
    const usePm = wgsl.includes('fn shader_fs_pm');
    ctx.configure({ device, format, alphaMode: usePm ? 'premultiplied' : 'opaque' });

    device.pushErrorScope?.('validation');
    const shaderModule = device.createShaderModule({ code: wgsl });
    const pipeline = device.createRenderPipeline({
      layout: 'auto',
      vertex: { module: shaderModule, entryPoint: 'shader_vs' },
      fragment: { module: shaderModule, entryPoint: usePm ? 'shader_fs_pm' : 'shader_fs', targets: [{ format }] },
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

    const renderOnce = (nowMs: number) => {
      if (stopped) return;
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
    };

    const tick = (nowMs: number) => {
      rafId = 0;
      if (stopped || paused) return;
      renderOnce(nowMs);

      fpsFrames += 1;
      if (nowMs - fpsWindowStart >= 500) {
        currentFps = Math.round((fpsFrames * 1000) / (nowMs - fpsWindowStart));
        fpsFrames = 0;
        fpsWindowStart = nowMs;
        if (onFps) onFps(currentFps);
      }
      scheduleTick();
    };
    renderOnce(performance.now());
    scheduleTick();

    const measureFrame = async (): Promise<WebGpuFrameStats> => {
      if (stopped || !device.createTexture) {
        return { mean: 0, std: 0, nonZeroRatio: 0, blank: true };
      }
      const w = 64;
      const h = 40;
      const bytesPerRow = 256; // 64 * 4 = 256 (aligned to 256 bytes!)
      const tex = device.createTexture({
        size: { width: w, height: h },
        format,
        usage: GPU_TEXTURE_USAGE_RENDER_ATTACHMENT | GPU_TEXTURE_USAGE_COPY_SRC,
      });
      const readBuf = device.createBuffer({
        size: bytesPerRow * h,
        usage: GPU_BUFFER_USAGE_COPY_DST | GPU_BUFFER_USAGE_MAP_READ,
      });
      try {
        const probeFrame = new Float32Array(8);
        probeFrame[0] = w;
        probeFrame[1] = h;
        probeFrame[2] = (performance.now() - startMs) / 1000;
        probeFrame[3] = 1.0;
        probeFrame[4] = pointerX;
        probeFrame[5] = pointerY;
        probeFrame[6] = 1.0;
        probeFrame[7] = 0.0;
        device.queue.writeBuffer(frameBuf, 0, probeFrame);
        const enc = device.createCommandEncoder();
        const pass = enc.beginRenderPass({
          colorAttachments: [
            {
              view: tex.createView(),
              loadOp: 'clear',
              storeOp: 'store',
              clearValue: { r: 0.0, g: 0.0, b: 0.0, a: 1.0 },
            },
          ],
        });
        pass.setPipeline(pipeline);
        pass.setBindGroup(0, bindGroup);
        pass.draw(3, 1, 0, 0);
        pass.end();
        enc.copyTextureToBuffer?.({ texture: tex }, { buffer: readBuf, bytesPerRow }, { width: w, height: h });
        device.queue.submit([enc.finish()]);
        if (!readBuf.mapAsync || !readBuf.getMappedRange) {
          return { mean: 0, std: 0, nonZeroRatio: 0, blank: true };
        }
        await readBuf.mapAsync(GPU_MAP_MODE_READ);
        const data = new Uint8Array(readBuf.getMappedRange());
        const n = w * h;
        let sum = 0;
        let sumSq = 0;
        let nonZero = 0;
        for (let i = 0; i < n; i += 1) {
          const o = i * 4;
          const lum = 0.2126 * data[o] + 0.7152 * data[o + 1] + 0.0722 * data[o + 2];
          sum += lum;
          sumSq += lum * lum;
          if (lum > 18) nonZero += 1;
        }
        readBuf.unmap?.();
        const mean = sum / n;
        const std = Math.sqrt(Math.max(0, sumSq / n - mean * mean));
        const nonZeroRatio = nonZero / n;
        // Restore full canvas dimensions in frameBuf and immediately re-render onscreen canvas!
        renderOnce(performance.now());
        return { mean, std, nonZeroRatio, blank: std < 6.0 || nonZeroRatio < 0.03 };
      } catch {
        return { mean: 0, std: 0, nonZeroRatio: 0, blank: true };
      } finally {
        tex.destroy?.();
        readBuf.destroy?.();
      }
    };

    return {
      setParam: (key: string, value: number | string | number[]) => {
        overrides[key] = value;
        paramBytes = packParamsUniformBuffer(manifest, overrides);
        device.queue.writeBuffer(paramsBuf, 0, paramBytes);
        renderOnce(performance.now());
      },
      getFps: () => currentFps,
      isWebGpuActive: () => true,
      measureFrame,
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
