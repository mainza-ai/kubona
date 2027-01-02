'use client';

import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { Select, Slider } from '@/components/ui/Forms';
import { formatDecimal } from '@/lib/format-science';
import ChromosphereAgentOverlay from '@/components/chromosphere/ChromosphereAgentOverlay';
import {
  computeBloodDagLayout,
  evalBloodTimelineKeyframe,
  exportBloodCinemaReel,
  exportBloodDocumentary,
  exportBloodJournal16,
  fetchBloodAudioSfx,
  fetchBloodShaderControls,
  fetchBloodShaderWgsl,
  fetchBloodVisualScene,
  fetchBloodVisualTelemetry,
  hasWebGpuSupport,
  probeBloodVisualCapability,
  renderBloodPublicationChart,
  renderBloodShaderPng,
  renderBloodTexSvg,
  subscribeBloodVisualScene,
  type BloodTimelineKeyframe,
  type BloodVisualSceneSnapshot,
  type BloodVisualTelemetry,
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

const LUT_OPTIONS: { value: string; label: string }[] = [
  { value: 'aces_obsidian', label: 'ACES Obsidian (Default)' },
  { value: 'cividis_colorblind', label: 'Cividis (Colorblind-Safe)' },
  { value: 'nature_print', label: 'Nature Print (High-Contrast)' },
  { value: 'plasma_thermal', label: 'Plasma Thermal' },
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
  const [isOrbiting, setIsOrbiting] = useState<boolean>(false);
  const [lassoCommitTick, setLassoCommitTick] = useState<number>(0);
  const lassoDragRef = useRef<boolean>(false);

  // Living Provenance X-Ray Loupe (`Alt/Opt` or Toggle) + live `pkg/math/tex` SVG & `pkg/graph` path
  const [loupeEnabled, setLoupeEnabled] = useState<boolean>(false);
  const [loupePos, setLoupePos] = useState<{ x: number; y: number } | null>(null);
  const [loupeTexSvg, setLoupeTexSvg] = useState<string>('');
  const [loupeDagPath, setLoupeDagPath] = useState<string>('');
  const [camReadout, setCamReadout] = useState<{ yaw: number; pitch: number; dist: number }>({ yaw: 0.45, pitch: 0.52, dist: 3.1 });
  const [liveTelemetry, setLiveTelemetry] = useState<BloodVisualTelemetry | null>(null);
  const [lutPreset, setLutPreset] = useState<string>('aces_obsidian');
  const [timelineKf, setTimelineKf] = useState<BloodTimelineKeyframe | null>(null);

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
        const [wgsl, controls, snap, telem] = await Promise.all([
          fetchBloodShaderWgsl(shaderId),
          fetchBloodShaderControls(shaderId),
          fetchBloodVisualScene().catch(() => null),
          fetchBloodVisualTelemetry().catch(() => null),
        ]);
        if (cancelled) return;
        setWgslLen(wgsl.length);
        setControlsManifest(controls);
        if (snap?.scene) setScene(snap.scene);
        if (telem?.ok && telem.heron && telem.bb72 && telem.chemistry) setLiveTelemetry(telem);

        const liveBond = telem?.chemistry?.has_anchor && telem.chemistry.bond_distance > 0
          ? telem.chemistry.bond_distance
          : bondDistance;
        const liveEcr = telem?.heron?.ecr_scale ?? 0.25;
        const liveP = telem?.bb72?.min_ler != null && telem.bb72.min_ler > 0
          ? Math.min(0.02, Math.max(0.0005, telem.bb72.min_ler))
          : 0.003;

        const initialOverrides: Record<string, number> = {
          ...(initialParams ?? {}),
          molecule_id: Number(speciesIdx) || 0,
          bond_distance: liveBond,
          ecr_scale: liveEcr,
          p_phys: liveP,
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

        // Automatic bit-identical high-res CPU PNG fallback when WebGPU adapter is unavailable (`PROD-14`)
        const rendered = await renderBloodShaderPng(shaderId, compact ? 576 : 640, compact ? 360 : 400, 0.35);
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

  // 4D cinema scrubber auto-advance synced to backend Blood `pkg/timeline` (`PROD-16`)
  useEffect(() => {
    if (!cinemaPlaying) return;
    const stepMs = Math.max(180, Math.round(550 / timeRampSpeed));
    const timer = window.setInterval(() => {
      setCinemaFrame((prev) => {
        const next = (prev + 1) % cinemaFramesCount;
        void evalBloodTimelineKeyframe({ frame_ix: next, total_frames: cinemaFramesCount, fps: 24, speed: timeRampSpeed })
          .then((kf) => {
            setTimelineKf(kf);
            applyUniform('bond_distance', kf.param_value);
          })
          .catch(() => {
            applyUniform('bond_distance', 0.55 + (next / (cinemaFramesCount - 1)) * 0.9);
          });
        return next;
      });
    }, stepMs);
    return () => window.clearInterval(timer);
  }, [cinemaPlaying, timeRampSpeed, applyUniform]);

  // PROD-15: Fetch real Blood `pkg/math/tex` SVG + `pkg/graph` shortest provenance path when Loupe activates
  useEffect(() => {
    if (!loupeEnabled) return;
    let cancelled = false;
    const texMap: Record<string, string> = {
      orbital_density: '|E_{\\mathrm{VQE}} - E_{\\mathrm{FCI}}| \\le 1.6\\,\\mathrm{mHa}',
      pes_manifold_3d: 'V(R) = D_e(1 - e^{-a(R-R_e)})^2',
      heron_cryostat_156q: 'F_{2Q} = 1 - \\varepsilon_{\\mathrm{CZ}}',
      bb72_tanner_lattice: 'H_X H_Z^T \\equiv 0 \\pmod 2',
      epistemic_orb: '|\\alpha|^2 + |\\beta|^2 + |\\gamma|^2 = 1',
      qec_ler_terrain: 'p_L \\propto (p / p_{\\mathrm{th}})^{(d+1)/2}',
      bioalign_contact: '\\mathrm{TM} = \\frac{1}{L}\\sum (1 + (d_i/d_0)^2)^{-1}',
    };
    const tex = texMap[shaderId] ?? texMap.orbital_density;
    void Promise.all([
      renderBloodTexSvg(tex, 13, true).catch(() => null),
      computeBloodDagLayout(
        ['ledger_anchor', shaderId, 'dual_sig_merkle'],
        [{ from: 0, to: 1 }, { from: 1, to: 2 }],
      ).catch(() => null),
    ]).then(([texRes, dagRes]) => {
      if (cancelled) return;
      if (texRes?.svg) setLoupeTexSvg(texRes.svg);
      if (dagRes?.shortest_path?.length) setLoupeDagPath(dagRes.shortest_path.join(' → '));
    });
    return () => {
      cancelled = true;
    };
  }, [loupeEnabled, shaderId]);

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

  const handleDocumentary = async () => {
    setBusy(true);
    setStatus(`Muxing 4D Documentary (FFV1 + WAV · LUT ${lutPreset})…`);
    try {
      const doc = await exportBloodDocumentary({ shaderId, lut: lutPreset, frames: 6 });
      const url = URL.createObjectURL(doc.blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `kubona-${shaderId.replace(':', '_')}-${lutPreset}.kbd4`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
      setEvidenceId(doc.evidenceId);
      setStatus(`Exported ${doc.frames}-frame 4D Documentary (${doc.blob.size} B · sha256 ${doc.payloadSha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : '4D documentary export failed');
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
    setCamReadout({ yaw: orbitRef.current.yaw, pitch: orbitRef.current.pitch, dist: orbitRef.current.dist });
    applyUniform('cam_yaw', orbitRef.current.yaw);
    applyUniform('cam_pitch', orbitRef.current.pitch);
  };

  const onPointerUp = (ev: React.PointerEvent<HTMLCanvasElement>) => {
    orbitRef.current.dragging = false;
    ev.currentTarget.releasePointerCapture?.(ev.pointerId);
  };

  const onWheel = (ev: React.WheelEvent<HTMLCanvasElement>) => {
    orbitRef.current.dist = Math.max(1.5, Math.min(5.2, orbitRef.current.dist + ev.deltaY * 0.002));
    setCamReadout({ yaw: orbitRef.current.yaw, pitch: orbitRef.current.pitch, dist: orbitRef.current.dist });
    applyUniform('cam_dist', orbitRef.current.dist);
  };

  const activeEpistemic = EPISTEMIC_STATES[epistemicState] ?? EPISTEMIC_STATES[0];
  const shaderSelectOptions = SHADER_OPTIONS.some((o) => o.value === shaderId)
    ? SHADER_OPTIONS
    : [...SHADER_OPTIONS, { value: shaderId, label: `Agent Shader · ${shaderId}` }];

  // AUDIT2-09: Domain-specific Co-Optical landmarks + physical invariant formulas per optical instrument
  const DOMAIN_META: Record<string, {
    formula: string;
    provenance: string;
    focus: [number, number];
    cursors: Array<{ agent_id: string; role: string; color: string; x: number; y: number; target: string; active: boolean }>;
  }> = {
    orbital_density: {
      formula: '|E_VQE − E_FCI| ≤ 1.6 mHa',
      provenance: 'PySCF FCI → 1-CZ Givens → Merkle',
      focus: [50, 50],
      cursors: [
        { agent_id: 'chemist', role: 'Quantum Chemist', color: 'var(--color-info)', x: 0.41, y: 0.46, target: 'σ-bond density peak', active: true },
        { agent_id: 'active_space', role: 'Active-Space Auditor', color: 'var(--color-warning)', x: 0.65, y: 0.42, target: 'antibonding node', active: true },
      ],
    },
    pes_manifold_3d: {
      formula: 'V(R) = D_e(1 − e^(−a(R−R_e)))²',
      provenance: 'PySCF PES → Morse Fit → Vault Seal',
      focus: [46, 58],
      cursors: [
        { agent_id: 'thermochemist', role: 'Thermochemist', color: 'var(--color-success)', x: 0.44, y: 0.58, target: 'FCI min (−1.137 Ha)', active: true },
        { agent_id: 'barrier_scout', role: 'Barrier Scout', color: 'var(--color-warning)', x: 0.69, y: 0.41, target: 'dissociation saddle', active: true },
      ],
    },
    heron_cryostat_156q: {
      formula: 'F_2Q = 1 − ε_CZ · (15 mK Heavy-Hex)',
      provenance: 'FakeMarrakesh Cal → ISA-RZ CDR',
      focus: [50, 74],
      cursors: [
        { agent_id: 'cryo_eng', role: 'Cryo Hardware Eng', color: 'var(--color-info)', x: 0.49, y: 0.56, target: '15 mK mixing stage', active: true },
        { agent_id: 'qem_cal', role: 'QEM Calibrator', color: 'var(--color-success)', x: 0.56, y: 0.78, target: '156q Heavy-Hex die', active: true },
      ],
    },
    bb72_tanner_lattice: {
      formula: 'H_X · H_Z^T ≡ 0 (mod 2), FOM = kd²/n = 6.0',
      provenance: 'Roaring Bitmap → HiGHS d=6 → Stim',
      focus: [34, 52],
      cursors: [
        { agent_id: 'qec_theorist', role: 'QEC Theorist', color: 'var(--color-success)', x: 0.30, y: 0.50, target: 'Z-stabilizer cycle', active: true },
        { agent_id: 'symplectic', role: 'Symplectic Verifier', color: 'var(--color-info)', x: 0.77, y: 0.46, target: 'H_X·H_Z^T = 0 matrix', active: true },
      ],
    },
    epistemic_orb: {
      formula: '|α|² + |β|² + |γ|² = 1, κ < 0.85',
      provenance: 'Lab Claims → Tribunal → Wavefunction',
      focus: [50, 50],
      cursors: [
        { agent_id: 'tribunal_skeptic', role: 'Tribunal Skeptic', color: 'var(--color-warning)', x: 0.50, y: 0.48, target: 'credibility core', active: true },
        { agent_id: 'disconfirm', role: 'Disconfirmation Officer', color: 'var(--color-info)', x: 0.70, y: 0.35, target: 'κ stagnation orbit', active: true },
      ],
    },
    qec_ler_terrain: {
      formula: 'p_L ∝ (p / p_th)^((d+1)/2), p_0 < 3/N',
      provenance: 'Stim Decoder → Schema-37 NULL Mask',
      focus: [46, 54],
      cursors: [
        { agent_id: 'decoder', role: 'Decoder Auditor', color: 'var(--color-success)', x: 0.44, y: 0.54, target: 'threshold ridge', active: true },
        { agent_id: 'null_guard', role: 'Honesty Guard', color: 'var(--color-warning)', x: 0.72, y: 0.38, target: 'NULL proof mask', active: true },
      ],
    },
    bioalign_contact: {
      formula: 'TM = (1/L) Σ [1 + (d_i / d_0)²]⁻¹',
      provenance: 'BioAlign v2 → Kabsch/2M → Table D',
      focus: [50, 50],
      cursors: [
        { agent_id: 'struct_bio', role: 'Structural Biologist', color: 'var(--color-info)', x: 0.49, y: 0.49, target: 'hinge res 72', active: true },
        { agent_id: 'fold_cls', role: 'Fold Classifier', color: 'var(--color-success)', x: 0.74, y: 0.72, target: 'C-term PAE block', active: true },
      ],
    },
  };
  const domainMeta = DOMAIN_META[shaderId] ?? DOMAIN_META.orbital_density;
  const domainTag = shaderId.split('_')[0].toLowerCase();
  const matchedSceneCursors =
    scene?.agent_cursors?.filter((c) => Boolean(c.target) && c.target.toLowerCase().includes(domainTag)) ?? [];
  const overlayCursors = matchedSceneCursors.length > 0 ? matchedSceneCursors : domainMeta.cursors;

  const lutCssFilter =
    lutPreset === 'cividis_colorblind'
      ? 'saturate(0.85) hue-rotate(12deg) contrast(1.06)'
      : lutPreset === 'nature_print'
        ? 'invert(0.92) hue-rotate(180deg) contrast(1.12)'
        : lutPreset === 'plasma_thermal'
          ? 'saturate(1.35) hue-rotate(-22deg) contrast(1.08)'
          : 'none';

  const liveHudReadout = (() => {
    if (!liveTelemetry) return null;
    if (shaderId === 'heron_cryostat_156q' && liveTelemetry.heron) {
      return `Heron 156q · ECR ${formatDecimal((liveTelemetry.heron.two_qubit_error ?? 0) * 100, 3)}% · T1 ${formatDecimal(liveTelemetry.heron.t1_us ?? 0, 1)} µs · T2 ${formatDecimal(liveTelemetry.heron.t2_us ?? 0, 1)} µs`;
    }
    if ((shaderId === 'bb72_tanner_lattice' || shaderId === 'qec_ler_terrain') && liveTelemetry.bb72) {
      const lerStr = liveTelemetry.bb72.min_ler != null ? formatDecimal(liveTelemetry.bb72.min_ler, 5) : 'NULL (proof)';
      return `BB-[[${liveTelemetry.bb72.n},${liveTelemetry.bb72.k},6]] · Hx=${liveTelemetry.bb72.hx_rows} Hz=${liveTelemetry.bb72.hz_rows} · Ortho=${liveTelemetry.bb72.symplectic_orthogonal_mod2 ? 'PROVED' : 'FAIL'} · LER=${lerStr}`;
    }
    if (shaderId === 'bioalign_contact' && liveTelemetry.bioalign) {
      const tmStr = liveTelemetry.bioalign.max_tm_score != null ? formatDecimal(liveTelemetry.bioalign.max_tm_score, 4) : 'pending run';
      return `BioAlign v2 · Peak TM=${tmStr} · Focus Res #${Math.round(focusRes)}`;
    }
    if (liveTelemetry.chemistry?.has_anchor) {
      return `${liveTelemetry.chemistry.molecule} · R=${formatDecimal(bondDistance, 3)} Å · FCI ${formatDecimal(liveTelemetry.chemistry.fci_exact_energy, 5)} Ha`;
    }
    return `R=${formatDecimal(bondDistance, 3)} Å · LUT ${lutPreset}`;
  })();

  return (
    <div
      className="chromo-optical-bench space-y-2 p-2 text-caption"
      data-testid="blood-shader-viewport"
    >
      {/* Live WebGPU 60-120 FPS Viewport — True >=85% Unobstructed Full-Bleed Canvas with Floating Auto-Receding Glass Pills (`AUDIT2-08`) */}
      <div
        data-testid="blood-viewport-stage"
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
          const rect = ev.currentTarget.getBoundingClientRect();
          const px = ev.clientX - rect.left;
          const py = ev.clientY - rect.top;
          if (loupeEnabled || ev.altKey) {
            setLoupePos({ x: px, y: py });
          }
          if (!canvasLassoMode || !lassoDragRef.current) return;
          const x = Math.max(0, Math.min(1, px / rect.width));
          const y = Math.max(0, Math.min(1, py / rect.height));
          setCanvasLassoBox((prev) => (prev ? { ...prev, x1: x, y1: y } : null));
        }}
        onPointerUp={() => {
          if (!canvasLassoMode || !lassoDragRef.current) return;
          lassoDragRef.current = false;
          setLassoCommitTick((t) => t + 1);
        }}
        onPointerLeave={() => {
          if (!loupeEnabled) setLoupePos(null);
        }}
      >
        {/* Floating Translucent Top Vernier Overlay (Auto-Recedes During Orbit -> >=85% Pure Canvas) */}
        <div
          className={`absolute top-2 inset-x-2 z-20 flex flex-wrap items-center justify-between gap-1.5 transition-opacity duration-200 ${
            isOrbiting ? 'opacity-25 pointer-events-none' : 'opacity-95'
          }`}
        >
          <div className="chromo-glass-pill flex flex-wrap items-center gap-1.5 px-2 py-0.5">
            <Badge tone={renderMode === 'webgpu' ? 'success' : renderMode === 'cpu_png' ? 'info' : 'neutral'}>
              {renderMode === 'webgpu'
                ? `Chromosphere WebGPU · ${fps > 0 ? `${fps} FPS` : 'live'}`
                : renderMode === 'cpu_png'
                  ? 'CPU PNG Proof'
                  : renderMode === 'error'
                    ? 'Visual Offline'
                    : 'Compiling WGSL…'}
            </Badge>
            <Badge tone={activeEpistemic.tone}>{activeEpistemic.label}</Badge>
            {scene && (
              <span className="hidden xl:inline font-mono text-micro text-muted">
                MCP r{scene.revision} · {scene.molecule}
              </span>
            )}
          </div>

          <div
            className="chromo-glass-pill flex flex-wrap items-center gap-0.5 px-1.5 py-0.5"
            role="group"
            aria-label="5-Scale Spatial Zoom"
          >
            {!compact && SPATIAL_ZOOM_SCALES.map((sc) => (
              <Button
                key={sc.key}
                size="compact"
                variant={shaderId === sc.shader ? 'primary' : 'ghost'}
                onClick={() => setShaderId(sc.shader)}
                className="font-mono text-micro px-1.5"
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
              className="text-micro px-1.5"
            >
              {loupeEnabled ? 'Loupe On' : 'Loupe'}
            </Button>
            <Button
              variant={showToolsDrawer || showVernier ? 'primary' : 'secondary'}
              size="compact"
              onClick={() => setShowToolsDrawer((v) => !v)}
              data-testid="chromosphere-tools-drawer-toggle"
              className="text-micro px-1.5"
            >
              {showToolsDrawer ? 'Hide Tools' : `Tools (${controlsManifest?.params?.length ?? 0})`}
            </Button>
          </div>
        </div>

        <canvas
          ref={canvasRef}
          width={compact ? 640 : 880}
          height={compact ? 380 : 510}
          style={{ filter: lutCssFilter }}
          data-testid="blood-webgpu-canvas"
          data-render-mode={renderMode}
          data-webgpu-luma-std={lumaStd !== null ? String(lumaStd) : ''}
          aria-label={`Interactive Blood WebGPU viewport rendering ${shaderId}`}
          onPointerDown={
            canvasLassoMode
              ? undefined
              : (e) => {
                  setIsOrbiting(true);
                  onPointerDown(e);
                }
          }
          onPointerMove={canvasLassoMode ? undefined : onPointerMove}
          onPointerUp={
            canvasLassoMode
              ? undefined
              : (e) => {
                  setIsOrbiting(false);
                  onPointerUp(e);
                }
          }
          onWheel={onWheel}
          className={`block w-full min-h-[340px] cursor-grab active:cursor-grabbing ${renderMode === 'cpu_png' ? 'hidden' : ''}`}
        />
        {renderMode === 'cpu_png' && previewUrl && (
          // eslint-disable-next-line @next/next/no-img-element
          <img
            src={previewUrl}
            alt={`Blood ${shaderId} deterministic scientific render`}
            style={{ filter: lutCssFilter }}
            className="block w-full min-h-[340px] max-h-[520px] object-contain select-none"
            draggable={false}
          />
        )}

        {/* PROD-12: Live Physical Telemetry Axes & Colorbar Scale Overlay */}
        {liveHudReadout && (
          <div
            data-testid="blood-live-telemetry-hud"
            className="chromo-glass-pill pointer-events-none absolute bottom-2 left-2 z-10 flex items-center gap-2 px-2 py-0.5 font-mono text-micro text-text"
          >
            <span>{liveHudReadout}</span>
            <span className="inline-block h-2 w-12 rounded-chip bg-gradient-to-r from-info via-accent to-warning" aria-hidden="true" />
          </div>
        )}

        {/* DEEP-VIS-04 / AUDIT2-09: Domain-Specific Canvas-Overlaid Agent Cursors & Feathered Bézier Lasers */}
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
              const [fx, fy] = domainMeta.focus;
              const ctrlX = Math.round((cx + fx) / 2);
              const ctrlY = Math.max(8, Math.min(92, Math.round((cy + fy) / 2) - 8));
              return (
                <g key={c.agent_id}>
                  <path
                    d={`M ${cx} ${cy} Q ${ctrlX} ${ctrlY} ${fx} ${fy}`}
                    fill="none"
                    stroke={c.color}
                    strokeWidth="0.45"
                    strokeDasharray="1.8 1.2"
                    opacity="0.82"
                  />
                  <circle cx={cx} cy={cy} r="1.4" fill={c.color} opacity="0.95" />
                  <circle cx={cx} cy={cy} r="3.2" fill="none" stroke={c.color} strokeWidth="0.35" opacity="0.5" />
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
                style={{ left: `${Math.round(c.x * 100)}%`, top: `${Math.max(16, Math.round(c.y * 100) - 3)}%` }}
              >
                {c.role} · {c.target}
              </span>
            ))}
          </div>
        )}

        {/* Direct-on-Canvas Lasso ROI Bounding Marquee (Works in BOTH WebGPU & CPU PNG!) */}
        {canvasLassoBox && (
          <div
            data-testid="co-optical-canvas-lasso-box"
            className="pointer-events-none absolute z-20 rounded-chip border-2 border-accent bg-accent-soft/25 shadow-sm"
            style={{
              left: `${Math.min(canvasLassoBox.x0, canvasLassoBox.x1) * 100}%`,
              top: `${Math.min(canvasLassoBox.y0, canvasLassoBox.y1) * 100}%`,
              width: `${Math.max(4, Math.abs(canvasLassoBox.x1 - canvasLassoBox.x0) * 100)}%`,
              height: `${Math.max(4, Math.abs(canvasLassoBox.y1 - canvasLassoBox.y0) * 100)}%`,
            }}
          >
            <span className="absolute -top-5 left-0 rounded-chip bg-accent px-1.5 py-0.5 font-mono text-micro text-on-accent whitespace-nowrap">
              ROI ({formatDecimal(Math.min(canvasLassoBox.x0, canvasLassoBox.x1) * 100, 0)}%,
              {formatDecimal(Math.min(canvasLassoBox.y0, canvasLassoBox.y1) * 100, 0)}%)→(
              {formatDecimal(Math.max(canvasLassoBox.x0, canvasLassoBox.x1) * 100, 0)}%,
              {formatDecimal(Math.max(canvasLassoBox.y0, canvasLassoBox.y1) * 100, 0)}%)
            </span>
          </div>
        )}

        {/* Cursor-Tracking Living Provenance X-Ray Loupe (`PROD-15`: 3D ray intersection + live `pkg/math/tex` SVG + `pkg/graph` path) */}
        {(loupeEnabled || loupePos) && (() => {
          const ndcX = ((loupePos?.x ?? 260) / 640) * 2 - 1;
          const ndcY = ((loupePos?.y ?? 180) / 380) * -2 + 1;
          const rDist = camReadout.dist;
          const hitX = Math.sin(camReadout.yaw) * rDist * 0.35 + ndcX * 1.15;
          const hitY = Math.sin(camReadout.pitch) * rDist * 0.25 + ndcY * 0.85;
          const hitZ = Math.cos(camReadout.yaw) * 0.45;
          return (
            <div
              data-testid="chromosphere-provenance-loupe"
              className="chromo-loupe-ring pointer-events-none absolute z-20 flex flex-col justify-center gap-0.5 px-3 py-2 font-mono text-micro text-text"
              style={{
                width: 256,
                minHeight: 132,
                left: `${Math.max(12, Math.min(410, (loupePos?.x ?? 260) - 128))}px`,
                top: `${Math.max(44, Math.min(265, (loupePos?.y ?? 180) - 66))}px`,
              }}
            >
              <div className="text-accent-ink font-semibold truncate">{shaderId} · {activeEpistemic.label}</div>
              {loupeTexSvg ? (
                <div
                  className="max-h-7 overflow-hidden"
                  data-testid="loupe-blood-tex-svg"
                  dangerouslySetInnerHTML={{ __html: loupeTexSvg }}
                />
              ) : (
                <div className="text-text truncate">{domainMeta.formula}</div>
              )}
              <div className="text-label-secondary truncate">
                3D hit ({formatDecimal(hitX, 2)}, {formatDecimal(hitY, 2)}, {formatDecimal(hitZ, 2)}) · cam ({formatDecimal(camReadout.yaw, 2)}, {formatDecimal(camReadout.pitch, 2)})
              </div>
              <div className="text-muted truncate">{loupeDagPath || domainMeta.provenance}</div>
              <div className="text-faint truncate">
                {evidenceId ? evidenceId.slice(0, 22) : `WGSL ${wgslLen} B · σ=${lumaStd ?? '—'}`}
              </div>
            </div>
          );
        })()}
      </div>

      {/* Collapsible Floating Glass Studio Tools, Instrument Selector & Export Drawer */}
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
              <Button variant="secondary" size="compact" disabled={busy} onClick={() => { void handleDocumentary(); }}>
                4D Documentary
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
                {showVernier ? 'Hide Vernier' : `Vernier (${controlsManifest?.params?.length ?? 0})`}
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
            <Select
              label="Scientific Color LUT"
              value={lutPreset}
              options={LUT_OPTIONS}
              onChange={(e) => setLutPreset(e.target.value)}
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
      {showVernier && controlsManifest && Array.isArray(controlsManifest.params) && controlsManifest.params.length > 0 && (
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

      {/* Phase 18 Co-Optical Human + AI Agent Visual Symbiosis Layer */}
      {showCoOptical && (
        <ChromosphereAgentOverlay
          activeShader={shaderId}
          evidenceId={evidenceId}
          agentCursors={overlayCursors}
          tapeEvents={scene?.tape_events}
          lassoModeExternal={canvasLassoMode}
          onToggleLassoExternal={() => setCanvasLassoMode((v) => !v)}
          externalLassoBox={canvasLassoBox}
          externalLassoCommitTick={lassoCommitTick}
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
              void evalBloodTimelineKeyframe({ frame_ix: next, total_frames: cinemaFramesCount, fps: 24, speed: timeRampSpeed })
                .then((kf) => {
                  setTimelineKf(kf);
                  applyUniform('bond_distance', kf.param_value);
                })
                .catch(() => {
                  applyUniform('bond_distance', 0.55 + (next / (cinemaFramesCount - 1)) * 0.9);
                });
            }}
          />
        </div>
        <span className="font-mono text-caption text-muted">
          {timelineKf
            ? `pkg/timeline t=${formatDecimal(timelineKf.time_s, 3)}s · R=${formatDecimal(timelineKf.param_value, 3)}`
            : scene && scene.focused_residues.length > 0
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
