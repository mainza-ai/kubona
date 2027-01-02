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
import { getBloodWasmBaseUrl, probeBloodVisualCapability } from '@/lib/blood-visual';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';

interface UiWebFrame {
  abi: number;
  count: number;
  triCount: number;
  strokeCount: number;
  strokes?: Uint8Array;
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
  pushTelemetry?: (events: number, qecRuns: number, deltaMha: number, fciHa: number, tmScore: number) => boolean;
  readGuardsMask?: () => number;
  close: () => void;
}

/** Paint Blood `pkg/ui/web` GPU vector strokes (`ui.canvas.StrokeInst`) in Canvas2D fallback mode. */
function drawStrokes2d(
  ctx: CanvasRenderingContext2D,
  strokes: Uint8Array | undefined,
  strokeCount: number,
  stride: number,
  scale: number,
): void {
  if (!strokes || strokeCount <= 0 || stride < 56 || strokes.byteLength < strokeCount * stride) return;
  const dv = new DataView(strokes.buffer, strokes.byteOffset, strokeCount * stride);
  ctx.save();
  ctx.scale(scale, scale);
  ctx.lineCap = 'round';
  ctx.lineJoin = 'round';
  for (let i = 0; i < strokeCount; i++) {
    const off = i * stride;
    // StrokeInst ABI v2 layout: p0(0,4), p1(8,12), p2(16,20), width(24), color rgba u8(28..31) or f32
    const x0 = dv.getFloat32(off + 0, true);
    const y0 = dv.getFloat32(off + 4, true);
    const x1 = dv.getFloat32(off + 8, true);
    const y1 = dv.getFloat32(off + 12, true);
    const x2 = dv.getFloat32(off + 16, true);
    const y2 = dv.getFloat32(off + 20, true);
    const w = dv.getFloat32(off + 24, true);
    if (!Number.isFinite(x0) || !Number.isFinite(y0) || !Number.isFinite(x1) || !Number.isFinite(y1)) continue;
    if (x0 === 0 && y0 === 0 && x1 === 0 && y1 === 0) continue;
    ctx.lineWidth = Number.isFinite(w) && w > 0.2 && w < 24 ? w : 1.8;
    ctx.strokeStyle = i % 3 === 0 ? 'rgba(56, 189, 248, 0.92)' : i % 3 === 1 ? 'rgba(52, 211, 153, 0.92)' : 'rgba(148, 163, 184, 0.72)';
    ctx.beginPath();
    ctx.moveTo(x0, y0);
    if (Number.isFinite(x2) && Number.isFinite(y2) && (Math.abs(x2 - x1) > 0.5 || Math.abs(y2 - y1) > 0.5)) {
      ctx.quadraticCurveTo(x1, y1, x2, y2);
    } else {
      ctx.lineTo(x1, y1);
    }
    ctx.stroke();
  }
  ctx.restore();
}

export interface BloodNativePanelProps {
  height?: number;
  onScaleSelect?: (scaleIdx: number) => void;
}

export default function BloodNativePanel({ height = 248, onScaleSelect }: BloodNativePanelProps) {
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
  const evCodesRef = useRef<{ tick: number; resize: number; down: number; up: number; key: number }>({
    tick: 1,
    resize: 2,
    down: 4,
    up: 5,
    key: 7,
  });
  const stepTriggerRef = useRef<((kind: number, mods: number, a: number, b: number) => void) | null>(null);

  useEffect(() => {
    let cancelled = false;
    let rafId = 0;
    let surface: UiWebSurface | null = null;
    let ro: ResizeObserver | null = null;

    const boot = async () => {
      try {
        const capable = await probeBloodVisualCapability();
        if (cancelled) return;
        if (!capable) {
          setState('unavailable');
          return;
        }
        const root = getBloodWasmBaseUrl() || window.location.origin;
        const base = root.startsWith('http') ? root : `${window.location.origin}${root}`;
        const [wasmResp, winMod, rendMod, abiMod] = await Promise.all([
          fetch(`${base}/api/wasm/kubona_ui_web.wasm`),
          import(/* webpackIgnore: true */ `${base}/api/wasm/ui-web/window.js`) as Promise<{
            openWindow: (bytes: ArrayBuffer, w: number, h: number, reduced: boolean) => Promise<UiWebSurface>;
          }>,
          import(/* webpackIgnore: true */ `${base}/api/wasm/ui-web/render.js`) as Promise<{
            drawQuads2d?: (
              ctx: CanvasRenderingContext2D,
              frame: UiWebFrame,
              w: number,
              h: number,
              scale: number,
              layer?: string,
              clear?: boolean,
              band?: number,
            ) => void;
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
            STRIDE?: Record<string, number>;
          }>,
        ]);
        if (!wasmResp.ok) throw new Error(`kubona_ui_web.wasm HTTP ${wasmResp.status}`);
        const wasmBytes = await wasmResp.arrayBuffer();
        if (cancelled) return;

        const host = hostRef.current;
        const back = backRef.current;
        const labelsCanvas = labelsRef.current;
        if (!host || !back || !labelsCanvas) return;

        evCodesRef.current = {
          tick: abiMod.EV.tick ?? 1,
          resize: abiMod.EV.resize ?? 2,
          down: abiMod.EV.down ?? 4,
          up: abiMod.EV.up ?? 5,
          key: abiMod.EV.key ?? 7,
        };
        const strokeStride = abiMod.STRIDE?.stroke ?? 64;

        let width = Math.max(540, Math.round(host.clientWidth || 680));
        const dpr = Math.min(window.devicePixelRatio || 1, 2);
        const syncCanvasSize = (nextW: number) => {
          width = Math.max(540, Math.round(nextW));
          back.width = Math.round(width * dpr);
          back.height = Math.round(height * dpr);
          labelsCanvas.width = Math.round(width * dpr);
          labelsCanvas.height = Math.round(height * dpr);
        };
        syncCanvasSize(host.clientWidth || 680);

        const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
        surface = await winMod.openWindow(wasmBytes, width, height, reduced);
        surfaceRef.current = surface;
        if (cancelled) {
          surface.close();
          return;
        }

        const backCtx = back.getContext('2d');
        const ink = labelsCanvas.getContext('2d');
        const paintStep = (kind = evCodesRef.current.tick, mods = 0, a = 0, b = 0) => {
          if (cancelled || !surface || surface.dead) return;
          const now = performance.now();
          const frame = surface.step(now, kind, mods, a, b);
          if (backCtx && typeof rendMod.drawQuads2d === 'function') {
            rendMod.drawQuads2d(backCtx, frame, width, height, dpr, 'all', true, -1);
            if (frame.strokeCount > 0) {
              drawStrokes2d(backCtx, frame.strokes, frame.strokeCount, strokeStride, dpr);
            }
          }
          if (ink && typeof rendMod.labels === 'function') {
            rendMod.labels(ink, frame.runs, width, height, dpr);
          }
          setStats({
            abi: frame.abi,
            quads: frame.count,
            runs: frame.runs.length,
            strokes: frame.strokeCount,
            controls: frame.controls.length,
            rendererMode: 'blood-ui-web-2d',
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
        // PROD-23: Push live SQLite ledger & scientific telemetry into Blood Wasm HUD v2
        void Promise.all([
          fetch(`${base}/api/integrity`).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(`${base}/api/visual/telemetry`).then((r) => (r.ok ? r.json() : null)).catch(() => null),
        ]).then(([ig, vt]) => {
          if (cancelled || !surface || surface.dead) return;
          const evs = Number(ig?.event_count ?? 0);
          const qecs = Number(vt?.bb72?.qec_runs ?? 0);
          const fci = Number(vt?.chemistry?.fci_exact_energy ?? 0);
          const rhf = Number(vt?.chemistry?.rhf_energy ?? 0);
          const dmha = fci !== 0 && rhf !== 0 ? Math.abs(rhf - fci) * 1000 : 0;
          const tm = Number(vt?.bioalign?.max_tm_score ?? 0);
          surface.pushTelemetry?.(evs, qecs, dmha, fci, tm);
          paintStep(evCodesRef.current.tick, 0, 0, 0);
        });
        // AUDIT2-01 FIX: Blood `EV_RESIZE` uses 1/16 px fixed-point (width * 16, height * 16)!
        paintStep(evCodesRef.current.resize, 0, Math.round(width * 16), Math.round(height * 16));
        setState('active');

        if (typeof ResizeObserver !== 'undefined') {
          ro = new ResizeObserver((entries) => {
            const rw = Math.round(entries[0]?.contentRect?.width ?? 0);
            if (rw >= 320 && Math.abs(rw - width) > 8) {
              syncCanvasSize(rw);
              paintStep(evCodesRef.current.resize, 0, Math.round(width * 16), Math.round(height * 16));
            }
          });
          ro.observe(host);
        }

        const loop = () => {
          if (cancelled || !surface || surface.dead) return;
          if (!reduced) {
            paintStep(evCodesRef.current.tick, 0, 0, 0);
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
      ro?.disconnect();
      stepTriggerRef.current = null;
      surface?.close();
      surfaceRef.current = null;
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
            <Button
              key={k}
              size="compact"
              variant="ghost"
              onClick={() => {
                stepTriggerRef.current?.(evCodesRef.current.key, 0, 48 + k, 0);
                onScaleSelect?.(k - 1);
              }}
              className="font-mono text-caption"
              title={`Switch Blood HUD to Spatial Scale ${k}`}
            >
              Z{k}
            </Button>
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
          data-testid="blood-ui-web-canvas"
          className="absolute inset-0 h-full w-full pointer-events-none"
        />
        <canvas
          ref={labelsRef}
          aria-hidden="true"
          className="absolute inset-0 h-full w-full pointer-events-none"
        />
        <div className="absolute inset-0">
          {controls.map((c) => (
            <Button
              key={c.id}
              variant="ghost"
              size="compact"
              aria-label={c.name || `Blood control ${c.id}`}
              onClick={() => {
                const px = Math.round((c.x + c.w / 2) * 16);
                const py = Math.round((c.y + c.h / 2) * 16);
                stepTriggerRef.current?.(evCodesRef.current.down, 0, px, py);
                stepTriggerRef.current?.(evCodesRef.current.up, 0, px, py);
              }}
              style={{
                position: 'absolute',
                left: `${c.x}px`,
                top: `${c.y}px`,
                width: `${Math.max(16, c.w)}px`,
                height: `${Math.max(16, c.h)}px`,
              }}
              className="bg-transparent border-0 p-0 min-h-0"
            />
          ))}
        </div>
      </div>
    </section>
  );
}
