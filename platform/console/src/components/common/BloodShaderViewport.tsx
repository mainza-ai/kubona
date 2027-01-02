'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Select, Slider } from '@/components/ui/Forms';
import { formatDecimal } from '@/lib/format-science';
import ChromosphereAgentOverlay from '@/components/chromosphere/ChromosphereAgentOverlay';
import {
  exportBloodCinemaReel,
  exportBloodJournal16,
  fetchBloodAudioSfx,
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
  type BloodShaderControlsManifest,
  type WebGpuLiveSession,
} from '@/lib/webgpu-engine';

export interface BloodShaderViewportProps {
  defaultShader?: KubonaShaderId;
  /** Optional external uniform overrides synced from the hosting scientific surface. */
  initialParams?: Record<string, number>;
  /** Compact mode when embedded inside a scientific surface card. */
  compact?: boolean;
  /** Show Co-Optical Human + AI Agent Symbiosis controls (default true). */
  showCoOptical?: boolean;
}

const SHADER_OPTIONS: { value: KubonaShaderId; label: string }[] = [
  { value: 'orbital_density', label: '1 · Volumetric Orbital (H2 / H2O / N2 / FeMoco)' },
  { value: 'pes_manifold_3d', label: '2 · 3D Morse PES Manifold & Vault Ghost' },
  { value: 'heron_cryostat_156q', label: '3 · 156-Qubit IBM Heron Cryostat (OpenPBR Brass)' },
  { value: 'bb72_tanner_lattice', label: '4 · BB-[[72,12,6]] Tanner Lattice & Parity Matrix' },
  { value: 'epistemic_orb', label: '5 · Epistemic Wavefunction & Tribunal Swarm' },
  { value: 'qec_ler_terrain', label: '6 · Cividis QEC LER Terrain (NULL-masked)' },
  { value: 'bioalign_contact', label: '7 · BioAlign v2 PAE Contact & Hinge Map' },
];

const SPATIAL_ZOOM_SCALES: Array<{ key: string; label: string; shader: KubonaShaderId }> = [
  { key: '1', label: '1 · Micro', shader: 'orbital_density' },
  { key: '2', label: '2 · Quantum', shader: 'pes_manifold_3d' },
  { key: '3', label: '3 · Hardware', shader: 'heron_cryostat_156q' },
  { key: '4', label: '4 · QEC', shader: 'bb72_tanner_lattice' },
  { key: '5', label: '5 · Epistemic', shader: 'epistemic_orb' },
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

const EPISTEMIC_STATES = [
  { id: 0, label: 'PROVED', tone: 'success' as const },
  { id: 1, label: 'HYPOTHESIS', tone: 'warning' as const },
  { id: 2, label: 'CONFLICT', tone: 'danger' as const },
  { id: 3, label: 'REFUSED', tone: 'info' as const },
];

function roundTwo(v: number): number {
  return Math.round(v * 100) / 100;
}

export default function BloodShaderViewport({
  defaultShader = 'orbital_density',
  initialParams,
  compact = false,
  showCoOptical = true,
}: BloodShaderViewportProps) {
  const [shaderId, setShaderId] = useState<KubonaShaderId>(defaultShader);
  const [speciesIdx, setSpeciesIdx] = useState<string>('0');
  const [bondDistance, setBondDistance] = useState<number>(initialParams?.bond_distance ?? 0.735);
  const [kappa, setKappa] = useState<number>(initialParams?.kappa ?? 0.18);
  const [focusRes, setFocusRes] = useState<number>(initialParams?.focus_res ?? 45);
  const [epistemicState, setEpistemicState] = useState<number>(0);
  const [chartKind, setChartKind] = useState<KubonaChartKind>('energy_benchmark');
  const [controlsManifest, setControlsManifest] = useState<BloodShaderControlsManifest | null>(null);
  const [dynamicParams, setDynamicParams] = useState<Record<string, number>>({});
  const [showVernier, setShowVernier] = useState<boolean>(false);
  const [showToolsDrawer, setShowToolsDrawer] = useState<boolean>(false);
  const [canvasLassoMode, setCanvasLassoMode] = useState<boolean>(false);
  const [canvasCursorsOn, setCanvasCursorsOn] = useState<boolean>(true);
  const [canvasLassoBox, setCanvasLassoBox] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);
  const lassoDragRef = useRef<boolean>(false);

  // Living Provenance X-Ray Loupe (`Alt/Opt` or Toggle)
  const [loupeEnabled, setLoupeEnabled] = useState<boolean>(false);
  const [loupePos, setLoupePos] = useState<{ x: number; y: number } | null>(null);
  const [camReadout, setCamReadout] = useState<{ yaw: number; pitch: number }>({ yaw: 0.45, pitch: 0.52 });

  const [renderMode, setRenderMode] = useState<'loading' | 'webgpu' | 'cpu_png' | 'unavailable' | 'error'>('loading');
  const [fps, setFps] = useState<number>(0);
  const [lumaStd, setLumaStd] = useState<number | null>(null);
  const [wgslLen, setWgslLen] = useState<number>(0);
  const [evidenceId, setEvidenceId] = useState<string>('');
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const [chartUrl, setChartUrl] = useState<string | null>(null);
  const [chartDims, setChartDims] = useState<string>('');
  const [scene, setScene] = useState<BloodVisualSceneSnapshot['scene'] | null>(null);
  const [status, setStatus] = useState<string>('Initializing Chromosphere WebGPU Optical Bench…');
  const [busy, setBusy] = useState<boolean>(false);

  // Interactive 4D Chrono-Scrubber state (`pkg/timeline` ramp + 24-frame continuous sweep)
  const [cinemaUrl, setCinemaUrl] = useState<string | null>(null);
  const [cinemaFrame, setCinemaFrame] = useState<number>(0);
  const [cinemaPlaying, setCinemaPlaying] = useState<boolean>(false);
  const [timeRampSpeed, setTimeRampSpeed] = useState<number>(1);
  const cinemaFramesCount = 24;

  // Interactive pointer orbit refs (clamped elevated pitch prevents BUG-VIS-05 under-surface slip)
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const gpuSessionRef = useRef<WebGpuLiveSession | null>(null);
  const orbitRef = useRef<{ yaw: number; pitch: number; dist: number; dragging: boolean; lastX: number; lastY: number }>({
    yaw: 0.45,
    pitch: 0.52,
    dist: 3.1,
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
          setStatus('Blood visual kernel inactive on this daemon');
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
        setControlsManifest(controls);
        if (snap?.scene) setScene(snap.scene);

        const initialOverrides: Record<string, number> = {
          ...(initialParams ?? {}),
          molecule_id: Number(speciesIdx) || 0,
          bond_distance: bondDistance,
          kappa,
          focus_res: focusRes,
          epistemic_state: epistemicState,
          cam_yaw: orbitRef.current.yaw,
          cam_pitch: Math.max(0.28, orbitRef.current.pitch),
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
            if (!stats.blank && stats.std >= 4.0) {
              gpuSessionRef.current = session;
              setLumaStd(Math.round(stats.std * 10) / 10);
              setRenderMode('webgpu');
              setStatus(`Chromosphere WebGPU live (${shaderId} · ${wgsl.length} B WGSL · drag to orbit · Alt=Loupe)`);
              return;
            }
            session.destroy();
          }
        }

        // Automatic bit-identical CPU PNG fallback when WebGPU adapter is unavailable or headless-blank
        const rendered = await renderBloodShaderPng(shaderId, compact ? 384 : 512, compact ? 224 : 304, 0.35);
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

  // Live MCP `bleed`-style SSE scene synchronization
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
        if (typeof nextScene.epistemic_state === 'number') {
          setEpistemicState(nextScene.epistemic_state);
          applyUniform('epistemic_state', nextScene.epistemic_state);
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

  if (renderMode === 'unavailable') {
    return null;
  }

  const handleRenderProof = async () => {
    setBusy(true);
    setStatus('Rendering cryptographic CPU PNG proof…');
    try {
      const rendered = await renderBloodShaderPng(shaderId, 512, 304, 0.25);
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

  const handleExport16 = async (format: 'png16' | 'tiff16') => {
    setBusy(true);
    setStatus(`Exporting 16-bit journal ${format.toUpperCase()}…`);
    try {
      const res = await exportBloodJournal16(shaderId, format, 640, 380);
      const url = URL.createObjectURL(res.blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `kubona-${shaderId.replace(':', '_')}.${format === 'tiff16' ? 'tiff' : 'png'}`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
      setEvidenceId(res.evidenceId);
      setStatus(`Exported 16-bit ${format.toUpperCase()} (${res.blob.size} B · sha256 ${res.sha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : '16-bit journal export failed');
    } finally {
      setBusy(false);
    }
  };

  const handleSonifyFlac = async () => {
    setBusy(true);
    setStatus('Synthesizing calibrated Blood pkg/audio/sfx RFC 9639 FLAC cue…');
    try {
      const cue = await fetchBloodAudioSfx('verdict_proved', 'flac');
      const url = URL.createObjectURL(cue.blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `kubona-${shaderId.replace(':', '_')}-sonification.flac`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
      setStatus(`Synthesized lossless FLAC (${cue.blob.size} B · LUFS ${cue.lufs})`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'FLAC audio synthesis failed');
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
        a.download = `kubona-${shaderId.replace(':', '_')}.kbf1`;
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
    const rect = ev.currentTarget.getBoundingClientRect();
    if (loupeEnabled || ev.altKey) {
      setLoupePos({
        x: Math.max(0, Math.min(rect.width, ev.clientX - rect.left)),
        y: Math.max(0, Math.min(rect.height, ev.clientY - rect.top)),
      });
    } else if (loupePos) {
      setLoupePos(null);
    }
    if (!orbitRef.current.dragging) return;
    const dx = ev.clientX - orbitRef.current.lastX;
    const dy = ev.clientY - orbitRef.current.lastY;
    orbitRef.current.lastX = ev.clientX;
    orbitRef.current.lastY = ev.clientY;
    orbitRef.current.yaw += dx * 0.01;
    const minPitch = shaderId === 'pes_manifold_3d' ? 0.28 : -1.15;
    orbitRef.current.pitch = Math.max(minPitch, Math.min(1.18, orbitRef.current.pitch + dy * 0.01));
    setCamReadout({ yaw: orbitRef.current.yaw, pitch: orbitRef.current.pitch });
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

  const activeEpistemic = EPISTEMIC_STATES[epistemicState] ?? EPISTEMIC_STATES[0];
  const shaderSelectOptions = SHADER_OPTIONS.some((o) => o.value === shaderId)
    ? SHADER_OPTIONS
    : [...SHADER_OPTIONS, { value: shaderId, label: `Agent Shader · ${shaderId}` }];
  const overlayCursors =
    scene?.agent_cursors && scene.agent_cursors.length > 0
      ? scene.agent_cursors
      : [
          { agent_id: 'chemist', role: 'Quantum Chemist', color: 'var(--color-info)', x: 0.44, y: 0.48, target: 'σ-bond', active: true },
          { agent_id: 'qec_theorist', role: 'QEC Theorist', color: 'var(--color-success)', x: 0.68, y: 0.36, target: 'BB-72', active: true },
          { agent_id: 'tribunal_skeptic', role: 'Tribunal Skeptic', color: 'var(--color-warning)', x: 0.54, y: 0.64, target: '1.6 mHa', active: true },
        ];

  return (
    <div
      className="chromo-optical-bench space-y-2.5 p-3 text-caption"
      data-testid="blood-shader-viewport"
    >
      {/* Razor-Thin Top Vernier Pill: Status, 5-Scale Spatial Zoom, Loupe & Collapsible Tools/Export Drawer (`DEEP-VIS-01`) */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge tone={renderMode === 'webgpu' ? 'success' : renderMode === 'cpu_png' ? 'info' : 'neutral'}>
            {renderMode === 'webgpu'
              ? `Chromosphere WebGPU · ${fps > 0 ? `${fps} FPS` : 'live'}`
              : renderMode === 'cpu_png'
                ? 'CPU PNG Proof'
                : renderMode === 'error'
                  ? 'Visual Offline'
                  : 'Compiling WGSL…'}
          </Badge>
          <Badge tone={activeEpistemic.tone}>Epistemic: {activeEpistemic.label}</Badge>
          {scene && (
            <Badge tone="neutral">
              MCP rev {scene.revision} · {scene.molecule}
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1" role="group" aria-label="5-Scale Spatial Zoom">
          {SPATIAL_ZOOM_SCALES.map((sc) => (
            <Button
              key={sc.key}
              size="compact"
              variant={shaderId === sc.shader ? 'primary' : 'ghost'}
              onClick={() => setShaderId(sc.shader)}
              className="font-mono text-caption"
              title={`Switch Optical Bench to ${sc.label}`}
            >
              {sc.label}
            </Button>
          ))}
          <Button
            variant={loupeEnabled ? 'primary' : 'ghost'}
            size="compact"
            onClick={() => setLoupeEnabled((v) => !v)}
            data-testid="chromosphere-loupe-toggle"
          >
            {loupeEnabled ? 'Loupe On' : 'X-Ray Loupe'}
          </Button>
          <Button
            variant={showToolsDrawer || showVernier ? 'primary' : 'secondary'}
            size="compact"
            onClick={() => setShowToolsDrawer((v) => !v)}
            data-testid="chromosphere-tools-drawer-toggle"
          >
            {showToolsDrawer ? 'Hide Studio Tools' : `Studio Tools & Export (${controlsManifest?.params.length ?? 0})`}
          </Button>
        </div>
      </div>

      {/* Collapsible Floating Glass Studio Tools, Instrument Selector & Export Drawer (declutters default canvas to >=85% unobstructed science) */}
      {showToolsDrawer && (
        <div className="chromo-glass rounded-card p-3 space-y-2.5" data-testid="chromosphere-tools-drawer">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-1.5">
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleRenderProof(); }}>
                Capture Proof
              </Button>
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleExport16('png16'); }}>
                16-bit PNG
              </Button>
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleExport16('tiff16'); }}>
                16-bit TIFF
              </Button>
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleCinema('gif'); }}>
                4D GIF
              </Button>
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleCinema('ffv1'); }}>
                Lossless FFV1
              </Button>
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleSonifyFlac(); }}>
                FLAC Audio
              </Button>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <Button
                variant={showVernier ? 'primary' : 'ghost'}
                size="compact"
                onClick={() => setShowVernier((v) => !v)}
              >
                {showVernier ? 'Hide Vernier' : `Vernier (${controlsManifest?.params.length ?? 0})`}
              </Button>
              <Button
                variant="ghost"
                size="compact"
                onClick={() => {
                  const next = (epistemicState + 1) % EPISTEMIC_STATES.length;
                  setEpistemicState(next);
                  applyUniform('epistemic_state', next);
                }}
              >
                Cycle Refraction
              </Button>
              {wgslLen > 0 && (
                <span className="font-mono text-caption text-muted">{wgslLen} B WGSL</span>
              )}
            </div>
          </div>

          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            <Select
              label="Blood WGSL Optical Instrument"
              value={shaderId}
              options={shaderSelectOptions}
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
        </div>
      )}

      {/* Auto-Generated Frosted-Glass `controls_json` Vernier Inspector */}
      {showVernier && controlsManifest && controlsManifest.params.length > 0 && (
        <div
          className="chromo-glass rounded-card p-3 grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5"
          data-testid="chromosphere-vernier-inspector"
        >
          {controlsManifest.params
            .filter((p) => p.type === 'f32' || p.type === 'u32' || p.type === 'i32')
            .slice(0, 9)
            .map((p) => {
              const min = p.min ?? 0;
              const max = p.max ?? 5;
              const step = p.step ?? (p.type === 'f32' ? 0.05 : 1);
              const def = Array.isArray(p.lanes) && p.lanes.length > 0
                ? Number(p.lanes[0])
                : Number(p.value ?? p.default ?? min);
              const cur = dynamicParams[p.key] ?? (Number.isFinite(def) ? def : min);
              return (
                <Slider
                  key={p.key}
                  label={`${p.label || p.key} (${roundTwo(cur)})`}
                  min={min}
                  max={max}
                  step={step}
                  value={cur}
                  onChange={(e) => {
                    const v = Number(e.target.value);
                    setDynamicParams((prev) => ({ ...prev, [p.key]: v }));
                    applyUniform(p.key, v);
                  }}
                />
              );
            })}
        </div>
      )}

      {/* Live WebGPU 60-120 FPS Viewport + Canvas-Overlaid Co-Optical Cursors/Lasers + Direct Lasso + X-Ray Loupe */}
      <div
        className={`relative overflow-hidden rounded-control border border-border bg-canvas ${
          canvasLassoMode ? 'cursor-crosshair ring-1 ring-accent' : ''
        }`}
        onPointerDown={(ev) => {
          if (!canvasLassoMode) return;
          const rect = ev.currentTarget.getBoundingClientRect();
          const x = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
          const y = Math.max(0, Math.min(1, (ev.clientY - rect.top) / rect.height));
          lassoDragRef.current = true;
          setCanvasLassoBox({ x0: x, y0: y, x1: x, y1: y });
        }}
        onPointerMove={(ev) => {
          if (!canvasLassoMode || !lassoDragRef.current) return;
          const rect = ev.currentTarget.getBoundingClientRect();
          const x = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
          const y = Math.max(0, Math.min(1, (ev.clientY - rect.top) / rect.height));
          setCanvasLassoBox((prev) => (prev ? { ...prev, x1: x, y1: y } : null));
        }}
        onPointerUp={() => {
          if (!canvasLassoMode || !lassoDragRef.current) return;
          lassoDragRef.current = false;
        }}
      >
        <canvas
          ref={canvasRef}
          width={compact ? 560 : 720}
          height={compact ? 330 : 420}
          data-testid="blood-webgpu-canvas"
          data-render-mode={renderMode}
          data-webgpu-luma-std={lumaStd !== null ? String(lumaStd) : ''}
          aria-label={`Interactive Blood WebGPU viewport rendering ${shaderId}`}
          onPointerDown={canvasLassoMode ? undefined : onPointerDown}
          onPointerMove={canvasLassoMode ? undefined : onPointerMove}
          onPointerUp={canvasLassoMode ? undefined : onPointerUp}
          onPointerLeave={() => setLoupePos(null)}
          onWheel={onWheel}
          className={`block w-full cursor-grab active:cursor-grabbing ${renderMode === 'cpu_png' ? 'hidden' : ''}`}
        />
        {renderMode === 'cpu_png' && previewUrl && (
          // eslint-disable-next-line @next/next/no-img-element
          <img
            src={previewUrl}
            alt={`Blood ${shaderId} deterministic scientific render`}
            className="block max-h-96 w-full object-contain"
          />
        )}

        {/* DEEP-VIS-04: True Canvas-Overlaid Spatial Agent Presence Cursors & Feathered Bézier Attention Lasers */}
        {showCoOptical && canvasCursorsOn && (
          <svg
            aria-hidden="true"
            viewBox="0 0 100 100"
            preserveAspectRatio="none"
            className="pointer-events-none absolute inset-0 h-full w-full z-10"
            data-testid="co-optical-canvas-lasers"
          >
            {overlayCursors.map((c) => {
              const cx = Math.round(c.x * 100);
              const cy = Math.round(c.y * 100);
              const ctrlX = Math.round((cx + 50) / 2);
              const ctrlY = Math.max(8, Math.min(92, Math.round((cy + 50) / 2) - 10));
              return (
                <g key={c.agent_id}>
                  <path
                    d={`M ${cx} ${cy} Q ${ctrlX} ${ctrlY} 50 50`}
                    fill="none"
                    stroke={c.color}
                    strokeWidth="0.45"
                    strokeDasharray="1.8 1.2"
                    opacity="0.78"
                  />
                  <circle cx={cx} cy={cy} r="1.4" fill={c.color} opacity="0.92" />
                  <circle cx={cx} cy={cy} r="3.2" fill="none" stroke={c.color} strokeWidth="0.35" opacity="0.45" />
                </g>
              );
            })}
          </svg>
        )}
        {showCoOptical && canvasCursorsOn && (
          <div className="pointer-events-none absolute inset-0 z-10" data-testid="co-optical-canvas-pins">
            {overlayCursors.map((c) => (
              <span
                key={`pin-${c.agent_id}`}
                className="chromo-glass-pill absolute -translate-x-1/2 -translate-y-full px-2 py-0.5 font-mono text-micro text-text whitespace-nowrap"
                style={{ left: `${Math.round(c.x * 100)}%`, top: `${Math.max(12, Math.round(c.y * 100) - 3)}%` }}
              >
                {c.role} · {c.target}
              </span>
            ))}
          </div>
        )}

        {/* Direct-on-Canvas Lasso ROI Bounding Marquee */}
        {canvasLassoBox && (
          <div
            data-testid="co-optical-canvas-lasso-box"
            className="pointer-events-none absolute z-20 rounded-chip border-2 border-accent bg-accent-soft/20"
            style={{
              left: `${Math.min(canvasLassoBox.x0, canvasLassoBox.x1) * 100}%`,
              top: `${Math.min(canvasLassoBox.y0, canvasLassoBox.y1) * 100}%`,
              width: `${Math.max(4, Math.abs(canvasLassoBox.x1 - canvasLassoBox.x0) * 100)}%`,
              height: `${Math.max(4, Math.abs(canvasLassoBox.y1 - canvasLassoBox.y0) * 100)}%`,
            }}
          />
        )}

        {/* Living Provenance X-Ray Loupe (`Alt/Opt` hover or Toggle) */}
        {(loupeEnabled || loupePos) && (
          <div
            data-testid="chromosphere-provenance-loupe"
            className="chromo-loupe-ring absolute z-20 flex flex-col justify-center px-3 py-2 font-mono text-micro text-text"
            style={{
              width: 184,
              height: 118,
              left: `${Math.max(10, Math.min(360, (loupePos?.x ?? 110) - 92))}px`,
              top: `${Math.max(10, Math.min(180, (loupePos?.y ?? 70) - 59))}px`,
            }}
          >
            <div className="text-accent-ink font-semibold truncate">{shaderId}</div>
            <div className="text-muted">WGSL {wgslLen} B · {activeEpistemic.label}</div>
            <div className="text-label-secondary truncate">
              cam ({formatDecimal(camReadout.yaw, 2)}, {formatDecimal(camReadout.pitch, 2)})
            </div>
            <div className="text-faint truncate">
              {evidenceId ? evidenceId.slice(0, 18) : `luma_std=${lumaStd ?? '—'}`}
            </div>
          </div>
        )}
      </div>

      {/* Phase 18 Co-Optical Human + AI Agent Visual Symbiosis Layer */}
      {showCoOptical && (
        <ChromosphereAgentOverlay
          activeShader={shaderId}
          evidenceId={evidenceId}
          agentCursors={scene?.agent_cursors}
          tapeEvents={scene?.tape_events}
          lassoModeExternal={canvasLassoMode}
          onToggleLassoExternal={() => setCanvasLassoMode((v) => !v)}
          externalLassoBox={canvasLassoBox}
          cursorsVisibleExternal={canvasCursorsOn}
          onToggleCursorsExternal={() => setCanvasCursorsOn((v) => !v)}
          onSwitchShader={(nextId) => setShaderId(nextId)}
          onStatus={(msg) => setStatus(msg)}
        />
      )}

      {/* DEEP-VIS-06: Continuous 24-Frame 4D Chrono-Scrubber (`pkg/timeline` TimeRamp) */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-border bg-surface px-2.5 py-1.5" data-testid="chromosphere-chrono-scrubber">
        <div className="flex items-center gap-1.5">
          <Button
            variant="secondary"
            size="compact"
            onClick={() => setCinemaPlaying((p) => !p)}
          >
            {cinemaPlaying ? 'Pause 4D' : 'Play 4D'}
          </Button>
          <Button
            variant="ghost"
            size="compact"
            onClick={() => setTimeRampSpeed((s) => (s === 1 ? 2 : s === 2 ? 0.5 : 1))}
            title="Cycle pkg/timeline TimeRamp playback speed"
          >
            {timeRampSpeed}×
          </Button>
        </div>
        <div className="flex-1 min-w-36">
          <Slider
            label={`4D Chrono-Scrubber (${cinemaFrame + 1}/${cinemaFramesCount})`}
            min={0}
            max={cinemaFramesCount - 1}
            step={1}
            value={cinemaFrame}
            onChange={(e) => {
              const next = Number(e.target.value);
              setCinemaFrame(next);
              applyUniform('bond_distance', 0.55 + (next / (cinemaFramesCount - 1)) * 0.9);
            }}
          />
        </div>
        <span className="font-mono text-caption text-muted">
          {scene && scene.focused_residues.length > 0
            ? `MCP focus: res ${scene.focused_residues.join(', ')}`
            : 'Drag to orbit · Alt=Loupe'}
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
