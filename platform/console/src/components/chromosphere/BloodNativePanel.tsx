'use client';

/**
 * Kubona Chromosphere Native 12-Plane Blood `pkg/ui/web` Wasm32 HUD (`UIW-01` / `UIW-02`).
 *
 * Dynamically loads `/api/wasm/kubona_ui_web.wasm` alongside Blood's official
 * `/api/wasm/ui-web/{window,render,abi}.js` runtime, driving zero-import Wasm layout,
 * spring-interpolated epistemic meters, zero-alloc GPU vector strokes, and live DOM
 * accessibility controls directly inside the Observatory Console.
 */

import React, { useEffect, useRef, useState } from 'react';
import { API_BASE } from '@/lib/api';
import { probeBloodVisualCapability } from '@/lib/blood-visual';
import { Badge } from '@/components/ui/Badge';

interface UiWebFrame {
  abi: number;
  count: number;
  triCount: number;
  strokeCount: number;
  runs: unknown[];
  controls: Array<{
    id: bigint;
    role: number;
    name: string;
    rect: Float32Array;
  }>;
  memoryBytes: number;
  wakeup?: { kind: string; deadlineMs?: number };
}

interface UiWebSurface {
  dead: boolean;
  step: (nowMs: number, kind?: number, mods?: number, a?: number, b?: number) => UiWebFrame;
  close: () => void;
}

interface UiWebRenderer {
  mode?: string;
  draw: (frame: UiWebFrame, width: number, height: number, scale: number) => void;
  destroy?: () => void;
}

export interface BloodNativePanelProps {
  height?: number;
  onScaleSelect?: (scaleIdx: number) => void;
}

export default function BloodNativePanel({ height = 228, onScaleSelect }: BloodNativePanelProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const backRef = useRef<HTMLCanvasElement | null>(null);
  const labelsRef = useRef<HTMLCanvasElement | null>(null);

  const [state, setState] = useState<'loading' | 'active' | 'unavailable' | 'error'>('loading');
  const [stats, setStats] = useState<{
    abi: number;
    quads: number;
    runs: number;
    strokes: number;
    controls: number;
    rendererMode: string;
    memKb: number;
  } | null>(null);
  const [controls, setControls] = useState<Array<{ id: string; name: string; x: number; y: number; w: number; h: number }>>([]);
  const [errorMsg, setErrorMsg] = useState<string>('');
  const surfaceRef = useRef<UiWebSurface | null>(null);
  const stepTriggerRef = useRef<((kind: number, mods: number, a: number, b: number) => void) | null>(null);

  useEffect(() => {
    let cancelled = false;
    let rafId = 0;
    let surface: UiWebSurface | null = null;
    let rend: UiWebRenderer | null = null;

    const boot = async () => {
      try {
        const capable = await probeBloodVisualCapability();
        if (cancelled) return;
        if (!capable) {
          setState('unavailable');
          return;
        }
        const root = API_BASE || window.location.origin;
        const base = root.startsWith('http') ? root : `${window.location.origin}${root}`;
        const [wasmResp, winMod, rendMod, abiMod] = await Promise.all([
          fetch(`${base}/api/wasm/kubona_ui_web.wasm`),
          import(/* webpackIgnore: true */ `${base}/api/wasm/ui-web/window.js`) as Promise<{
            openWindow: (bytes: ArrayBuffer, w: number, h: number, reduced: boolean) => Promise<UiWebSurface>;
          }>,
          import(/* webpackIgnore: true */ `${base}/api/wasm/ui-web/render.js`) as Promise<{
            renderer: (canvas: HTMLCanvasElement, fail: (err: unknown) => void) => Promise<UiWebRenderer>;
            labels: (
              ctx: CanvasRenderingContext2D,
              runs: unknown[],
              w: number,
              h: number,
              scale: number,
            ) => void;
          }>,
          import(/* webpackIgnore: true */ `${base}/api/wasm/ui-web/abi.js`) as Promise<{
            EV: Record<string, number>;
          }>,
        ]);
        if (!wasmResp.ok) throw new Error(`kubona_ui_web.wasm HTTP ${wasmResp.status}`);
        const wasmBytes = await wasmResp.arrayBuffer();
        if (cancelled) return;

        const host = hostRef.current;
        const back = backRef.current;
        const labelsCanvas = labelsRef.current;
        if (!host || !back || !labelsCanvas) return;

        const width = Math.max(480, Math.round(host.clientWidth || 680));
        const dpr = Math.min(window.devicePixelRatio || 1, 2);
        back.width = Math.round(width * dpr);
        back.height = Math.round(height * dpr);
        labelsCanvas.width = Math.round(width * dpr);
        labelsCanvas.height = Math.round(height * dpr);

        const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
        surface = await winMod.openWindow(wasmBytes, width, height, reduced);
        surfaceRef.current = surface;
        rend = await rendMod.renderer(back, (err) => {
          if (!cancelled) setErrorMsg(String(err));
        });
        if (cancelled) {
          surface.close();
          rend?.destroy?.();
          return;
        }

        const ink = labelsCanvas.getContext('2d');
        const paintStep = (kind = 0, mods = 0, a = 0, b = 0) => {
          if (cancelled || !surface || surface.dead) return;
          const now = performance.now();
          const frame = surface.step(now, kind, mods, a, b);
          rend?.draw(frame, width, height, dpr);
          if (ink) rendMod.labels(ink, frame.runs, width, height, dpr);
          setStats({
            abi: frame.abi,
            quads: frame.count,
            runs: frame.runs.length,
            strokes: frame.strokeCount,
            controls: frame.controls.length,
            rendererMode: rend?.mode ?? 'webgpu/2d',
            memKb: Math.round(frame.memoryBytes / 1024),
          });
          setControls(
            frame.controls.map((c) => ({
              id: c.id.toString(),
              name: c.name,
              x: c.rect[0] ?? 0,
              y: c.rect[1] ?? 0,
              w: c.rect[2] ?? 0,
              h: c.rect[3] ?? 0,
            })),
          );
        };

        stepTriggerRef.current = (kind, mods, a, b) => paintStep(kind, mods, a, b);
        paintStep(abiMod.EV.resize ?? 0, 0, width, height);
        setState('active');

        const loop = () => {
          if (cancelled || !surface || surface.dead) return;
          if (!reduced) {
            paintStep(0, 0, 0, 0);
            rafId = window.setTimeout(() => {
              rafId = requestAnimationFrame(loop);
            }, 140) as unknown as number;
          }
        };
        if (!reduced) {
          rafId = requestAnimationFrame(loop);
        }
      } catch (err) {
        if (!cancelled) {
          setErrorMsg(err instanceof Error ? err.message : String(err));
          setState('error');
        }
      }
    };

    void boot();
    return () => {
      cancelled = true;
      cancelAnimationFrame(rafId);
      clearTimeout(rafId);
      stepTriggerRef.current = null;
      surface?.close();
      surfaceRef.current = null;
      rend?.destroy?.();
    };
  }, [height]);

  if (state === 'unavailable') return null;

  return (
    <section
      className="chromo-glass rounded-panel p-3 space-y-2"
      data-testid="blood-ui-web-native-hud"
      aria-label="Blood Native 12-Plane Wasm32 HUD"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone={state === 'active' ? 'success' : state === 'error' ? 'warning' : 'info'}>
            Blood pkg/ui/web · Wasm32 HUD
          </Badge>
          {stats && (
            <>
              <Badge tone="neutral">ABI v{stats.abi}</Badge>
              <Badge tone="neutral">
                {stats.quads} quads · {stats.strokes} strokes · {stats.runs} runs · {stats.controls} a11y
              </Badge>
              <Badge tone="neutral">{stats.memKb} KiB linear</Badge>
            </>
          )}
        </div>
        <div className="flex items-center gap-1.5">
          {[1, 2, 3, 4, 5].map((k) => (
            <button
              key={k}
              type="button"
              onClick={() => {
                stepTriggerRef.current?.(5, 0, 48 + k, 0);
                onScaleSelect?.(k - 1);
              }}
              className="rounded-chip border border-border bg-fill px-2 py-0.5 font-mono text-[11px] text-label-secondary hover:bg-fill-hover"
              title={`Switch Blood HUD to Spatial Scale ${k}`}
            >
              Z{k}
            </button>
          ))}
        </div>
      </div>

      {state === 'error' && (
        <p className="text-caption text-warning-ink font-mono">
          Native Wasm HUD unavailable: {errorMsg || 'kubona_ui_web.wasm not built'}
        </p>
      )}

      <div
        ref={hostRef}
        className="relative w-full overflow-hidden rounded-card border border-border bg-canvas"
        style={{ height }}
      >
        <canvas
          ref={backRef}
          aria-hidden="true"
          className="absolute inset-0 h-full w-full pointer-events-none"
        />
        <canvas
          ref={labelsRef}
          aria-hidden="true"
          className="absolute inset-0 h-full w-full pointer-events-none"
        />
        <div className="absolute inset-0">
          {controls.map((c) => (
            <button
              key={c.id}
              type="button"
              aria-label={c.name || `Blood control ${c.id}`}
              onClick={() => stepTriggerRef.current?.(1, 0, Math.round(c.x + c.w / 2), Math.round(c.y + c.h / 2))}
              style={{
                position: 'absolute',
                left: `${c.x}px`,
                top: `${c.y}px`,
                width: `${Math.max(16, c.w)}px`,
                height: `${Math.max(16, c.h)}px`,
              }}
              className="bg-transparent border-0 cursor-pointer focus-visible:outline focus-visible:outline-2 focus-visible:outline-accent rounded-chip"
            />
          ))}
        </div>
      </div>
    </section>
  );
}
