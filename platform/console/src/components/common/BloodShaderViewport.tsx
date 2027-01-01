'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Select, Slider } from '@/components/ui/Forms';
import {
  exportBloodCinemaReel,
  fetchBloodShaderControls,
  fetchBloodShaderWgsl,
  fetchBloodVisualScene,
  hasWebGpuSupport,
  probeBloodVisualCapability,
  renderBloodPublicationChart,
  renderBloodShaderPng,
  subscribeBloodVisualScene,
  type BloodVisualSceneSnapshot,
  type KubonaChartKind,
  type KubonaShaderId,
} from '@/lib/blood-visual';
import {
  startBloodWebGpuCanvas,
  type WebGpuLiveSession,
} from '@/lib/webgpu-engine';

export interface BloodShaderViewportProps {
  defaultShader?: KubonaShaderId;
  /** Optional external uniform overrides synced from the hosting scientific surface. */
  initialParams?: Record<string, number>;
  /** Compact mode when embedded inside a scientific surface card. */
  compact?: boolean;
}

const SHADER_OPTIONS: { value: KubonaShaderId; label: string }[] = [
  { value: 'orbital_density', label: '3D Orbital Density (Raymarched Volumetric)' },
  { value: 'pes_manifold_3d', label: '3D Morse PES Manifold & Vault Ghost' },
  { value: 'epistemic_orb', label: '3D Epistemic Wavefunction & Swarm Rings' },
  { value: 'qec_ler_terrain', label: 'Cividis QEC LER Terrain (NULL-masked)' },
  { value: 'bioalign_contact', label: 'BioAlign v2 PAE Contact & Hinge Map' },
];

const SPECIES_OPTIONS: { value: string; label: string }[] = [
  { value: '0', label: 'H2 (Dihydrogen · 0.735 Å)' },
  { value: '1', label: 'H2O (Water · 104.5° bent)' },
  { value: '2', label: 'N2 (Dinitrogen · σ + π)' },
  { value: '3', label: 'FeMoco ([Fe7MoS9C] cofactor)' },
];

const CHART_OPTIONS: { value: KubonaChartKind; label: string }[] = [
  { value: 'energy_benchmark', label: 'Energy Benchmark (1.6 mHa + 95% CI)' },
  { value: 'qec_threshold', label: 'QEC Threshold & Rule-of-Three <3/N' },
  { value: 'qec_pareto', label: 'QEC Pareto (Collision-Free Labels)' },
  { value: 'provenance_dag', label: 'Cryptographic Provenance DAG' },
];

function roundTwo(v: number): number {
  return Math.round(v * 100) / 100;
}

export default function BloodShaderViewport({
  defaultShader = 'orbital_density',
  initialParams,
  compact = false,
}: BloodShaderViewportProps) {
  const [shaderId, setShaderId] = useState<KubonaShaderId>(defaultShader);
  const [speciesIdx, setSpeciesIdx] = useState<string>('0');
  const [bondDistance, setBondDistance] = useState<number>(initialParams?.bond_distance ?? 0.735);
  const [kappa, setKappa] = useState<number>(initialParams?.kappa ?? 0.18);
  const [focusRes, setFocusRes] = useState<number>(initialParams?.focus_res ?? 45);
  const [chartKind, setChartKind] = useState<KubonaChartKind>('energy_benchmark');

  const [renderMode, setRenderMode] = useState<'loading' | 'webgpu' | 'cpu_png' | 'unavailable' | 'error'>('loading');
  const [fps, setFps] = useState<number>(0);
  const [lumaStd, setLumaStd] = useState<number | null>(null);
  const [wgslLen, setWgslLen] = useState<number>(0);
  const [evidenceId, setEvidenceId] = useState<string>('');
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const [chartUrl, setChartUrl] = useState<string | null>(null);
  const [chartDims, setChartDims] = useState<string>('');
  const [scene, setScene] = useState<BloodVisualSceneSnapshot['scene'] | null>(null);
  const [status, setStatus] = useState<string>('Initializing Blood GPU viewport…');
  const [busy, setBusy] = useState<boolean>(false);

  // Interactive 4D cinema scrubber state
  const [cinemaUrl, setCinemaUrl] = useState<string | null>(null);
  const [cinemaFrame, setCinemaFrame] = useState<number>(0);
  const [cinemaPlaying, setCinemaPlaying] = useState<boolean>(false);
  const cinemaFramesCount = 6;

  // Interactive pointer orbit refs
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const gpuSessionRef = useRef<WebGpuLiveSession | null>(null);
  const orbitRef = useRef<{ yaw: number; pitch: number; dist: number; dragging: boolean; lastX: number; lastY: number }>({
    yaw: 0.45,
    pitch: 0.35,
    dist: 2.8,
    dragging: false,
    lastX: 0,
    lastY: 0,
  });

  const webgpuCapable = hasWebGpuSupport();

  const applyUniform = useCallback((key: string, value: number) => {
    gpuSessionRef.current?.setParam(key, value);
  }, []);

  // Boot live WebGPU shader pipeline (or deterministic high-res CPU PNG fallback) on shader switch
  useEffect(() => {
    let cancelled = false;
    gpuSessionRef.current?.destroy();
    gpuSessionRef.current = null;

    const boot = async () => {
      try {
        const supported = await probeBloodVisualCapability();
        if (cancelled) return;
        if (!supported) {
          setRenderMode('unavailable');
          setStatus('Blood visual kernel inactive on this daemon (enable kubonad-blood)');
          return;
        }
        setRenderMode('loading');
        setStatus(`Compiling Blood WGSL (${shaderId})…`);
        const [wgsl, controls, snap] = await Promise.all([
          fetchBloodShaderWgsl(shaderId),
          fetchBloodShaderControls(shaderId),
          fetchBloodVisualScene().catch(() => null),
        ]);
        if (cancelled) return;
        setWgslLen(wgsl.length);
        if (snap?.scene) setScene(snap.scene);

        const initialOverrides: Record<string, number> = {
          ...(initialParams ?? {}),
          molecule_id: Number(speciesIdx) || 0,
          bond_distance: bondDistance,
          kappa,
          focus_res: focusRes,
          cam_yaw: orbitRef.current.yaw,
          cam_pitch: orbitRef.current.pitch,
          cam_dist: orbitRef.current.dist,
        };

        const canvas = canvasRef.current;
        if (canvas && webgpuCapable) {
          const session = await startBloodWebGpuCanvas(
            canvas,
            wgsl,
            controls,
            initialOverrides,
            (measuredFps) => {
              if (!cancelled) setFps(measuredFps);
            },
          );
          if (cancelled) {
            session?.destroy();
            return;
          }
          if (session) {
            const stats = await session.measureFrame();
            if (cancelled) {
              session.destroy();
              return;
            }
            if (!stats.blank) {
              gpuSessionRef.current = session;
              setLumaStd(Math.round(stats.std * 10) / 10);
              setRenderMode('webgpu');
              setStatus(`Live WebGPU pipeline active (${shaderId} · ${wgsl.length} B WGSL · drag to orbit)`);
              return;
            }
            // Blank headless WebGPU adapter detected: cleanly dispose & fall back to bit-identical CPU PNG
            session.destroy();
          }
        }

        // Automatic bit-identical CPU PNG fallback when WebGPU adapter is unavailable or headless-blank
        const rendered = await renderBloodShaderPng(shaderId, compact ? 420 : 640, compact ? 260 : 380, 0.35);
        if (cancelled) return;
        const url = URL.createObjectURL(rendered.blob);
        setPreviewUrl((prev) => {
          if (prev) URL.revokeObjectURL(prev);
          return url;
        });
        setEvidenceId(rendered.evidenceId);
        setRenderMode('cpu_png');
        setStatus(`CPU PNG bit-identical proof active (${shaderId} · ${wgsl.length} B WGSL)`);
      } catch (err) {
        if (!cancelled) {
          setRenderMode('error');
          setStatus(err instanceof Error ? err.message : 'Blood visual runtime unavailable');
        }
      }
    };

    void boot();
    return () => {
      cancelled = true;
      gpuSessionRef.current?.destroy();
      gpuSessionRef.current = null;
    };
    // Intentionally re-compile GPU pipeline only on shaderId change; parameter updates push live via setParam
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shaderId, webgpuCapable, compact]);

  // Live MCP `bleed`-style SSE scene synchronization (only when daemon advertises blood_visual)
  useEffect(() => {
    let active = true;
    let unsubscribe: (() => void) | null = null;
    void probeBloodVisualCapability().then((supported) => {
      if (!active || !supported) return;
      unsubscribe = subscribeBloodVisualScene((nextScene) => {
        setScene(nextScene);
        if (Number.isFinite(nextScene.bond_distance) && nextScene.bond_distance > 0) {
          setBondDistance(nextScene.bond_distance);
          applyUniform('bond_distance', nextScene.bond_distance);
        }
        if (Number.isFinite(nextScene.kappa) && nextScene.kappa >= 0) {
          setKappa(nextScene.kappa);
          applyUniform('kappa', nextScene.kappa);
        }
        if (Array.isArray(nextScene.focused_residues) && nextScene.focused_residues.length > 0) {
          const res = nextScene.focused_residues[0];
          setFocusRes(res);
          applyUniform('focus_res', res);
        }
      });
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [applyUniform]);

  // Sync external hosting surface parameters into live WebGPU uniforms
  useEffect(() => {
    if (!initialParams) return;
    for (const [k, v] of Object.entries(initialParams)) {
      if (Number.isFinite(v)) applyUniform(k, v);
    }
  }, [initialParams, applyUniform]);

  // 4D cinema scrubber auto-advance when playing
  useEffect(() => {
    if (!cinemaPlaying) return;
    const timer = window.setInterval(() => {
      setCinemaFrame((prev) => {
        const next = (prev + 1) % cinemaFramesCount;
        const t = 0.55 + (next / (cinemaFramesCount - 1)) * 0.9;
        applyUniform('bond_distance', t);
        return next;
      });
    }, 550);
    return () => window.clearInterval(timer);
  }, [cinemaPlaying, applyUniform]);

  // Clean up object URLs on unmount
  useEffect(() => {
    return () => {
      if (previewUrl) URL.revokeObjectURL(previewUrl);
      if (chartUrl) URL.revokeObjectURL(chartUrl);
      if (cinemaUrl) URL.revokeObjectURL(cinemaUrl);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleRenderProof = async () => {
    setBusy(true);
    setStatus('Rendering cryptographic CPU PNG proof…');
    try {
      const rendered = await renderBloodShaderPng(shaderId, 640, 380, 0.25);
      const url = URL.createObjectURL(rendered.blob);
      setPreviewUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev);
        return url;
      });
      setEvidenceId(rendered.evidenceId);
      setStatus(`Proof captured (${shaderId} · sha256 ${rendered.pngSha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'Proof render failed');
    } finally {
      setBusy(false);
    }
  };

  const handleRenderChart = async () => {
    setBusy(true);
    setStatus(`Rendering pure-Blood publication chart (${chartKind})…`);
    try {
      const rendered = await renderBloodPublicationChart(chartKind, 1040, true);
      const url = URL.createObjectURL(rendered.blob);
      setChartUrl((prev) => {
        if (prev) URL.revokeObjectURL(prev);
        return url;
      });
      setChartDims(rendered.dims);
      setStatus(`Rendered ${chartKind} (${rendered.dims} · sha256 ${rendered.pngSha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'Chart render failed');
    } finally {
      setBusy(false);
    }
  };

  const handleCinema = async (format: 'png' | 'gif' | 'ffv1') => {
    setBusy(true);
    setStatus(`Generating 4D ${format.toUpperCase()} discovery reel…`);
    try {
      const reel = await exportBloodCinemaReel({ shaderId, format, numFrames: cinemaFramesCount });
      const url = URL.createObjectURL(reel.blob);
      if (format === 'png' || format === 'gif') {
        setCinemaUrl((prev) => {
          if (prev) URL.revokeObjectURL(prev);
          return url;
        });
      } else {
        const a = document.createElement('a');
        a.href = url;
        a.download = `kubona-${shaderId}.kbf1`;
        a.click();
        URL.revokeObjectURL(url);
      }
      setEvidenceId(reel.evidenceId);
      setStatus(`Exported ${reel.frames}-frame ${reel.format} reel (sha256 ${reel.payloadSha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : '4D cinema export failed');
    } finally {
      setBusy(false);
    }
  };

  const onPointerDown = (ev: React.PointerEvent<HTMLCanvasElement>) => {
    orbitRef.current.dragging = true;
    orbitRef.current.lastX = ev.clientX;
    orbitRef.current.lastY = ev.clientY;
    ev.currentTarget.setPointerCapture?.(ev.pointerId);
  };

  const onPointerMove = (ev: React.PointerEvent<HTMLCanvasElement>) => {
    if (!orbitRef.current.dragging) return;
    const dx = ev.clientX - orbitRef.current.lastX;
    const dy = ev.clientY - orbitRef.current.lastY;
    orbitRef.current.lastX = ev.clientX;
    orbitRef.current.lastY = ev.clientY;
    orbitRef.current.yaw += dx * 0.01;
    orbitRef.current.pitch = Math.max(-1.2, Math.min(1.2, orbitRef.current.pitch + dy * 0.01));
    applyUniform('cam_yaw', orbitRef.current.yaw);
    applyUniform('cam_pitch', orbitRef.current.pitch);
  };

  const onPointerUp = (ev: React.PointerEvent<HTMLCanvasElement>) => {
    orbitRef.current.dragging = false;
    ev.currentTarget.releasePointerCapture?.(ev.pointerId);
  };

  const onWheel = (ev: React.WheelEvent<HTMLCanvasElement>) => {
    orbitRef.current.dist = Math.max(1.5, Math.min(5.2, orbitRef.current.dist + ev.deltaY * 0.002));
    applyUniform('cam_dist', orbitRef.current.dist);
  };

  return (
    <div
      className="space-y-3 rounded-card border border-border bg-field p-3 text-caption"
      data-testid="blood-shader-viewport"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone={renderMode === 'webgpu' ? 'success' : renderMode === 'cpu_png' ? 'info' : 'neutral'}>
            {renderMode === 'webgpu'
              ? `WebGPU · ${fps > 0 ? `${fps} FPS` : 'live'}`
              : renderMode === 'cpu_png'
                ? 'CPU PNG Proof'
                : renderMode === 'error'
                  ? 'Visual Offline'
                  : 'Compiling WGSL…'}
          </Badge>
          {scene && (
            <Badge tone="neutral">
              MCP scene rev {scene.revision} · {scene.molecule}
            </Badge>
          )}
          {wgslLen > 0 && (
            <span className="font-mono text-caption text-muted">{wgslLen} B WGSL</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleRenderProof(); }}>
            Capture Proof
          </Button>
          <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleCinema('gif'); }}>
            4D GIF
          </Button>
          <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleCinema('ffv1'); }}>
            Lossless FFV1
          </Button>
        </div>
      </div>

      <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
        <Select
          label="Blood WGSL Shader"
          value={shaderId}
          options={SHADER_OPTIONS}
          onChange={(e) => setShaderId(e.target.value as KubonaShaderId)}
        />
        {shaderId === 'orbital_density' && (
          <Select
            label="Molecular Species"
            value={speciesIdx}
            options={SPECIES_OPTIONS}
            onChange={(e) => {
              setSpeciesIdx(e.target.value);
              applyUniform('molecule_id', Number(e.target.value) || 0);
            }}
          />
        )}
        {(shaderId === 'orbital_density' || shaderId === 'pes_manifold_3d') && (
          <Slider
            label={`Bond Distance R (${roundTwo(bondDistance)} Å)`}
            min={0.45}
            max={2.4}
            step={0.05}
            value={bondDistance}
            onChange={(e) => {
              const v = Number(e.target.value);
              setBondDistance(v);
              applyUniform('bond_distance', v);
            }}
          />
        )}
        {shaderId === 'epistemic_orb' && (
          <Slider
            label={`Dispute Pressure κ (${roundTwo(kappa)})`}
            min={0}
            max={1}
            step={0.02}
            value={kappa}
            onChange={(e) => {
              const v = Number(e.target.value);
              setKappa(v);
              applyUniform('kappa', v);
            }}
          />
        )}
        {shaderId === 'bioalign_contact' && (
          <Slider
            label={`Focused Residue (#${Math.round(focusRes)})`}
            min={1}
            max={150}
            step={1}
            value={focusRes}
            onChange={(e) => {
              const v = Number(e.target.value);
              setFocusRes(v);
              applyUniform('focus_res', v);
            }}
          />
        )}
      </div>

      {/* Live WebGPU 60-120 FPS Viewport (always mounted so canvasRef is ready; hidden only when CPU fallback is shown) */}
      <div className="relative overflow-hidden rounded-control border border-border bg-canvas">
        <canvas
          ref={canvasRef}
          width={compact ? 520 : 640}
          height={compact ? 300 : 380}
          data-testid="blood-webgpu-canvas"
          data-render-mode={renderMode}
          data-webgpu-luma-std={lumaStd !== null ? String(lumaStd) : ''}
          aria-label={`Interactive Blood WebGPU viewport rendering ${shaderId}`}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          onWheel={onWheel}
          className={`block w-full cursor-grab active:cursor-grabbing ${renderMode === 'cpu_png' || renderMode === 'unavailable' ? 'hidden' : ''}`}
        />
        {renderMode === 'cpu_png' && previewUrl && (
          // eslint-disable-next-line @next/next/no-img-element
          <img
            src={previewUrl}
            alt={`Blood ${shaderId} deterministic scientific render`}
            className="block max-h-96 w-full object-contain"
          />
        )}
      </div>

      {/* Interactive 4D Cinema Scrubber */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-surface px-2.5 py-1.5">
        <div className="flex items-center gap-1.5">
          <Button
            variant="secondary"
            size="compact"
            onClick={() => setCinemaPlaying((p) => !p)}
          >
            {cinemaPlaying ? 'Pause 4D Sweep' : 'Play 4D Sweep'}
          </Button>
          <Button
            variant="secondary"
            size="compact"
            onClick={() => {
              const next = (cinemaFrame + 1) % cinemaFramesCount;
              setCinemaFrame(next);
              applyUniform('bond_distance', 0.55 + (next / (cinemaFramesCount - 1)) * 0.9);
            }}
          >
            Step Frame ({cinemaFrame + 1}/{cinemaFramesCount})
          </Button>
        </div>
        <span className="font-mono text-caption text-muted">
          {scene && scene.focused_residues.length > 0
            ? `MCP focus: res ${scene.focused_residues.join(', ')}`
            : 'Drag canvas to orbit · scroll to zoom'}
        </span>
      </div>

      {cinemaUrl && (
        <div className="rounded-control border border-border bg-surface p-2">
          <div className="mb-1 font-mono text-caption text-muted">4D Cinema Reel Preview</div>
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={cinemaUrl} alt="Blood 4D discovery cinema reel" className="max-h-48 w-auto rounded-control border border-border" />
        </div>
      )}

      {/* Pure-Blood Outlined Publication Charts */}
      {!compact && (
        <div className="space-y-2 border-t border-border pt-2">
          <div className="flex flex-wrap items-end justify-between gap-2">
            <Select
              label="Pure-Blood Publication Chart (Vector-Outlined)"
              value={chartKind}
              options={CHART_OPTIONS}
              onChange={(e) => setChartKind(e.target.value as KubonaChartKind)}
              className="min-w-64"
            />
            <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleRenderChart(); }}>
              Render Chart PNG
            </Button>
          </div>
          {chartUrl && (
            <div className="rounded-control border border-border bg-canvas p-2">
              <div className="mb-1 font-mono text-caption text-muted">
                Pure-Blood Vector-Outlined Chart · {chartDims}
              </div>
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={chartUrl} alt={`Blood publication chart ${chartKind}`} className="w-full rounded-control border border-border" />
            </div>
          )}
        </div>
      )}

      <p className="font-mono text-caption text-label-secondary" role="status">
        {status}
        {evidenceId ? ` · ${evidenceId.slice(0, 20)}…` : ''}
      </p>
    </div>
  );
}
