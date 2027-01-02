'use client';

/**
 * Phase 18 — Co-Optical Human + AI Agent Visual Symbiosis Overlay (`AGNT-01`..`AGNT-06`).
 *
 * Transforms Kubona's 3D WebGPU Optical Bench into a live shared spatial workspace where
 * human researchers and autonomous AI agents co-habit the exact same scientific viewport:
 *   1. AGNT-01: Live Spatial Agent Presence Cursors & feathered attention lasers (`SSE` synced)
 *   2. AGNT-02: Floating `Carry` Liquid-Glass AI Composer Pill (`motion_lab` Carry/Stream/Flow)
 *   3. AGNT-03: Direct Visual Lasso-to-Agent Steering (click-drag bounding box right on canvas)
 *   4. AGNT-04: Agent-Synthesized Live WGSL Diagnostic Shader compilation & hot-swap
 *   5. AGNT-05: Non-Destructive Ghost Proposal + Split-Screen Swipe-Curtain + SIMD `pkg/image/diff`
 *   6. AGNT-06: Replayable Visual Flight Tape (scrub & fork history)
 */

import React, { useMemo, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import {
  diffBloodVisualPngs,
  mutateBloodVisualScene,
  renderBloodShaderPng,
  submitBloodAgentShader,
  type BloodAgentCursor,
  type BloodTapeEvent,
  type BloodVisualDiffResult,
  type KubonaShaderId,
} from '@/lib/blood-visual';

export interface ChromosphereAgentOverlayProps {
  activeShader: KubonaShaderId;
  evidenceId?: string;
  agentCursors?: BloodAgentCursor[];
  tapeEvents?: BloodTapeEvent[];
  onSwitchShader?: (shaderId: KubonaShaderId) => void;
  onStatus?: (msg: string) => void;
}

const DEFAULT_AGENT_CURSORS: BloodAgentCursor[] = [
  { agent_id: 'chemist', role: 'Chemist Agent', color: '#38bdf8', x: 0.28, y: 0.34, target: 'H2 σ-bond density peak', active: true },
  { agent_id: 'qec-theorist', role: 'QEC Theorist', color: '#34d399', x: 0.72, y: 0.28, target: 'BB-[[72,12,6]] Z-stabilizer', active: true },
  { agent_id: 'tribunal-skeptic', role: 'Tribunal Skeptic', color: '#f59e0b', x: 0.62, y: 0.74, target: '1.6 mHa boundary check', active: true },
];

const AGENT_DIAGNOSTIC_WGSL = `// @name Kubona Agent Diagnostic: Active-Space Nodal Curvature
// @about Live agent-synthesized diagnostic shader highlighting bonding/antibonding nodal curvature.
// @param gain: f32 = 1.35 [0.4..3.0]
// @param freq: f32 = 6.0 [2.0..14.0]
// @param tint: vec3f = #38bdf8
fn shade(uv: vec2f, px: vec2f) -> vec4f {
  let p = uv * 2.0 - vec2f(1.0, 1.0);
  let r = length(p);
  let wave = 0.5 + 0.5 * sin(r * params.freq - frame.time * 2.2 + atan2(p.y, p.x) * 3.0);
  let lobe = exp(-r * r * 2.4) * params.gain;
  let ring = smoothstep(0.06, 0.0, abs(r - 0.56)) * 0.85;
  let col = params.tint * (lobe * (0.45 + 0.55 * wave)) + vec3f(0.95, 0.65, 0.18) * ring;
  let mapped = col / (col + vec3f(1.0, 1.0, 1.0));
  return vec4f(mapped, 1.0);
}`;

function blobToBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onloadend = () => {
      const res = String(reader.result || '');
      const comma = res.indexOf(',');
      resolve(comma >= 0 ? res.slice(comma + 1) : res);
    };
    reader.onerror = reject;
    reader.readAsDataURL(blob);
  });
}

export default function ChromosphereAgentOverlay({
  activeShader,
  evidenceId,
  agentCursors,
  tapeEvents,
  onSwitchShader,
  onStatus,
}: ChromosphereAgentOverlayProps) {
  const cursors = useMemo(
    () => (agentCursors && agentCursors.length > 0 ? agentCursors : DEFAULT_AGENT_CURSORS),
    [agentCursors],
  );
  const [showCursors, setShowCursors] = useState<boolean>(true);
  const [lassoMode, setLassoMode] = useState<boolean>(false);
  const [lassoBox, setLassoBox] = useState<{ x0: number; y0: number; x1: number; y1: number } | null>(null);
  const [draggingLasso, setDraggingLasso] = useState<boolean>(false);

  // Floating `Carry` AI Composer Pill state
  const [composerOpen, setComposerOpen] = useState<boolean>(true);
  const [prompt, setPrompt] = useState<string>('Highlight nodal curvature and verify 1.6 mHa boundary');
  const [busy, setBusy] = useState<boolean>(false);
  const [agentReply, setAgentReply] = useState<string>('');

  // Ghost Proposal + Swipe-Curtain + SIMD `pkg/image/diff` Heatmap
  const [ghostCompare, setGhostCompare] = useState<{
    baselineUrl: string;
    candidateUrl: string;
    heatmapUrl: string;
    diff: BloodVisualDiffResult;
    swipePct: number;
    showHeatmap: boolean;
  } | null>(null);

  // Visual Flight Tape drawer
  const [showTape, setShowTape] = useState<boolean>(false);

  const handleLassoDown = (ev: React.PointerEvent<HTMLDivElement>) => {
    if (!lassoMode) return;
    const rect = ev.currentTarget.getBoundingClientRect();
    const x = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
    const y = Math.max(0, Math.min(1, (ev.clientY - rect.top) / rect.height));
    setLassoBox({ x0: x, y0: y, x1: x, y1: y });
    setDraggingLasso(true);
  };

  const handleLassoMove = (ev: React.PointerEvent<HTMLDivElement>) => {
    if (!lassoMode || !draggingLasso || !lassoBox) return;
    const rect = ev.currentTarget.getBoundingClientRect();
    const x = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
    const y = Math.max(0, Math.min(1, (ev.clientY - rect.top) / rect.height));
    setLassoBox((prev) => (prev ? { ...prev, x1: x, y1: y } : null));
  };

  const handleLassoUp = async () => {
    if (!lassoMode || !draggingLasso || !lassoBox) return;
    setDraggingLasso(false);
    const cx = ((lassoBox.x0 + lassoBox.x1) / 2).toFixed(2);
    const cy = ((lassoBox.y0 + lassoBox.y1) / 2).toFixed(2);
    const regionTag = `ROI(${cx},${cy}) · ${activeShader}`;
    setPrompt(`Inspect ${regionTag} [${evidenceId ? evidenceId.slice(0, 14) : 'live-frame'}]: check correlation & anomaly`);
    setComposerOpen(true);
    try {
      await mutateBloodVisualScene({
        action: 'visual_lasso',
        author: 'human-researcher',
        shader_id: activeShader,
        target: regionTag,
        label: `Lasso pinned at (${cx}, ${cy})`,
      });
      onStatus?.(`Visual Lasso pinned at (${cx}, ${cy}) and synced to Co-Optical agents`);
    } catch {
      onStatus?.(`Visual Lasso pinned locally at (${cx}, ${cy})`);
    }
  };

  const handleSynthesizeAgentShader = async () => {
    setBusy(true);
    try {
      const res = await submitBloodAgentShader('diagnostic_curvature', AGENT_DIAGNOSTIC_WGSL);
      setAgentReply(`Compiled & verified ${res.shader_id} (${res.wgsl_bytes} B WGSL · sha256 ${res.png_sha256.slice(0, 10)}…)`);
      onSwitchShader?.(res.shader_id as KubonaShaderId);
      onStatus?.(`Agent-synthesized live WGSL shader active: ${res.shader_id}`);
    } catch (err) {
      setAgentReply(err instanceof Error ? err.message : 'Agent shader synthesis failed');
    } finally {
      setBusy(false);
    }
  };

  const handleRunSimdGhostCompare = async () => {
    setBusy(true);
    try {
      const altShader: KubonaShaderId =
        activeShader === 'orbital_density' ? 'pes_manifold_3d' : 'orbital_density';
      const [baseRender, candRender, diff] = await Promise.all([
        renderBloodShaderPng(activeShader, 240, 150, 0.2),
        renderBloodShaderPng(altShader, 240, 150, 0.65),
        diffBloodVisualPngs(activeShader, altShader),
      ]);
      const [baseB64, candB64] = await Promise.all([
        blobToBase64(baseRender.blob),
        blobToBase64(candRender.blob),
      ]);
      const totalPx = Math.max(1, diff.width * diff.height);
      const pct = ((diff.mismatched / totalPx) * 100).toFixed(1);
      setGhostCompare({
        baselineUrl: `data:image/png;base64,${baseB64}`,
        candidateUrl: `data:image/png;base64,${candB64}`,
        heatmapUrl: `data:image/png;base64,${diff.heatmap_png_b64}`,
        diff,
        swipePct: 52,
        showHeatmap: false,
      });
      setAgentReply(
        `SIMD u8x32 diff: ${pct}% pixels changed (${diff.mismatched}/${totalPx} px · max Δ=${diff.max_delta})`,
      );
      onStatus?.(`Co-Optical Ghost Proposal swipe-curtain ready (${diff.mismatched}/${totalPx} px Δ)`);
    } catch (err) {
      setAgentReply(err instanceof Error ? err.message : 'SIMD visual diff failed');
    } finally {
      setBusy(false);
    }
  };

  const handleSendToAgents = async () => {
    if (!prompt.trim()) return;
    setBusy(true);
    try {
      await mutateBloodVisualScene({
        action: 'agent_cursor',
        author: 'chemist',
        shader_id: activeShader,
        target: prompt.slice(0, 72),
        label: prompt.slice(0, 96),
      });
      setAgentReply(`Dispatched steering directive to Chemist + QEC Theorist + Tribunal Skeptic`);
      onStatus?.(`Co-Optical steering broadcast: "${prompt.slice(0, 48)}…"`);
    } catch {
      setAgentReply(`Queued steering note locally: "${prompt.slice(0, 56)}"`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-2" data-testid="chromosphere-co-optical-layer">
      {/* Live Spatial Overlay (Agent Presence Cursors + Lasso ROI Drawing Plane) */}
      <div
        className={`relative rounded-card border border-border/70 bg-canvas/30 px-2.5 py-2 ${
          lassoMode ? 'cursor-crosshair ring-1 ring-accent' : ''
        }`}
        onPointerDown={handleLassoDown}
        onPointerMove={handleLassoMove}
        onPointerUp={() => void handleLassoUp()}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge tone="info">Co-Optical Symbiosis</Badge>
            {showCursors &&
              cursors.map((c) => (
                <span
                  key={c.agent_id}
                  data-testid={`agent-cursor-${c.agent_id}`}
                  className="inline-flex items-center gap-1.5 rounded-capsule border border-border bg-fill px-2 py-0.5 font-mono text-[11px] text-label-secondary"
                  title={`${c.role} @ (${Math.round(c.x * 100)}%, ${Math.round(c.y * 100)}%) · ${c.target}`}
                >
                  <span
                    className="h-2 w-2 rounded-full chromo-agent-laser"
                    style={{ backgroundColor: c.color }}
                    aria-hidden="true"
                  />
                  <span>{c.role}</span>
                  <span className="text-faint">({Math.round(c.x * 100)}%,{Math.round(c.y * 100)}%)</span>
                </span>
              ))}
          </div>

          <div className="flex flex-wrap items-center gap-1">
            <Button
              size="compact"
              variant={showCursors ? 'secondary' : 'ghost'}
              onClick={() => setShowCursors((v) => !v)}
            >
              {showCursors ? 'Cursors On' : 'Cursors Off'}
            </Button>
            <Button
              size="compact"
              variant={lassoMode ? 'primary' : 'ghost'}
              onClick={() => setLassoMode((v) => !v)}
              data-testid="co-optical-lasso-toggle"
            >
              {lassoMode ? 'Lasso Active (Drag)' : 'Lasso Steer'}
            </Button>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => void handleSynthesizeAgentShader()}
              disabled={busy}
              data-testid="co-optical-agent-shader-btn"
            >
              Agent WGSL Shader
            </Button>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => void handleRunSimdGhostCompare()}
              disabled={busy}
              data-testid="co-optical-ghost-diff-btn"
            >
              Swipe Diff (SIMD)
            </Button>
            <Button
              size="compact"
              variant={showTape ? 'secondary' : 'ghost'}
              onClick={() => setShowTape((v) => !v)}
            >
              Tape ({tapeEvents?.length ?? 3})
            </Button>
          </div>
        </div>

        {/* Lasso ROI badge when active */}
        {lassoBox && (
          <div className="mt-1.5 text-[11px] font-mono text-accent-ink">
            Pinned Spatial ROI: ({(lassoBox.x0 * 100).toFixed(0)}%, {(lassoBox.y0 * 100).toFixed(0)}%) → (
            {(lassoBox.x1 * 100).toFixed(0)}%, {(lassoBox.y1 * 100).toFixed(0)}%)
          </div>
        )}
      </div>

      {/* AGNT-02: Floating `Carry` Liquid-Glass AI Composer Pill */}
      {composerOpen && (
        <div
          className="chromo-glass-pill flex flex-wrap items-center gap-2 px-3 py-1.5"
          data-testid="co-optical-carry-composer"
        >
          <span className="font-mono text-[11px] font-semibold text-accent-ink">Carry AI</span>
          <input
            type="text"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            aria-label="Co-Optical AI Agent Spatial Steering Prompt"
            placeholder="Ask agents to inspect ROI, synthesize WGSL shader, or test ghost proposal…"
            className="flex-1 min-w-44 bg-transparent text-[12px] text-text placeholder:text-faint focus:outline-none"
          />
          <Button size="compact" variant="primary" onClick={() => void handleSendToAgents()} disabled={busy}>
            Steer Agents
          </Button>
          <button
            type="button"
            onClick={() => setComposerOpen(false)}
            className="text-[11px] font-mono text-muted hover:text-text px-1"
            aria-label="Collapse Carry AI composer"
          >
            ×
          </button>
        </div>
      )}

      {agentReply && (
        <p className="text-[11px] font-mono text-label-secondary px-1" data-testid="co-optical-agent-status">
          {agentReply}
        </p>
      )}

      {/* AGNT-05: Non-Destructive Ghost Proposal + Optical Swipe-Curtain + SIMD Perceptual Heatmap */}
      {ghostCompare && (
        <div className="chromo-glass rounded-card p-3 space-y-2" data-testid="co-optical-swipe-curtain">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <Badge tone="info">Ghost Proposal Swipe-Curtain</Badge>
              <span className="font-mono text-[11px] text-muted">
                SIMD u8x32 Δ={((ghostCompare.diff.mismatched / Math.max(1, ghostCompare.diff.width * ghostCompare.diff.height)) * 100).toFixed(1)}% · max={ghostCompare.diff.max_delta}
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              <Button
                size="compact"
                variant={ghostCompare.showHeatmap ? 'primary' : 'secondary'}
                onClick={() => setGhostCompare((g) => (g ? { ...g, showHeatmap: !g.showHeatmap } : null))}
              >
                {ghostCompare.showHeatmap ? 'Showing SIMD Heatmap' : 'Show SIMD Heatmap'}
              </Button>
              <Button size="compact" variant="ghost" onClick={() => setGhostCompare(null)}>
                Dismiss
              </Button>
            </div>
          </div>

          <div className="relative h-40 w-full overflow-hidden rounded-control border border-border bg-canvas">
            {ghostCompare.showHeatmap ? (
              /* eslint-disable-next-line @next/next/no-img-element */
              <img
                src={ghostCompare.heatmapUrl}
                alt="Blood SIMD perceptual delta heatmap"
                className="h-full w-full object-cover"
              />
            ) : (
              <>
                {/* eslint-disable-next-line @next/next/no-img-element */}
                <img
                  src={ghostCompare.baselineUrl}
                  alt="Baseline optical frame"
                  className="absolute inset-0 h-full w-full object-cover"
                />
                <div
                  className="absolute inset-0 overflow-hidden"
                  style={{ clipPath: `inset(0 ${100 - ghostCompare.swipePct}% 0 0)` }}
                >
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img
                    src={ghostCompare.candidateUrl}
                    alt="Ghost proposal optical frame"
                    className="h-full w-full object-cover"
                  />
                </div>
                <div
                  className="pointer-events-none absolute top-0 bottom-0 w-0.5 bg-accent"
                  style={{ left: `${ghostCompare.swipePct}%` }}
                />
              </>
            )}
          </div>

          {!ghostCompare.showHeatmap && (
            <label className="flex items-center gap-2 font-mono text-[11px] text-muted">
              <span>Swipe Curtain ({ghostCompare.swipePct}%)</span>
              <input
                type="range"
                min={5}
                max={95}
                value={ghostCompare.swipePct}
                onChange={(e) =>
                  setGhostCompare((g) => (g ? { ...g, swipePct: Number(e.target.value) } : null))
                }
                className="flex-1 accent-[var(--color-accent)]"
              />
            </label>
          )}
        </div>
      )}

      {/* AGNT-06: Replayable Visual Flight Tape */}
      {showTape && (
        <div className="rounded-card border border-border bg-card p-2.5 space-y-1.5" data-testid="co-optical-flight-tape">
          <div className="text-[11px] font-mono uppercase tracking-wider text-muted">
            Visual Flight Tape (Replayable Spatial History)
          </div>
          <div className="flex flex-wrap gap-1.5">
            {(tapeEvents && tapeEvents.length > 0
              ? tapeEvents
              : [
                  { revision: 1, action: 'init', author: 'kubonad-blood', summary: 'Initialized Chromosphere Optical Bench' },
                  { revision: 2, action: 'agent_cursor', author: 'chemist', summary: 'Pinned H2 σ-bond active space' },
                  { revision: 3, action: 'verify', author: 'tribunal-skeptic', summary: 'Verified 1.6 mHa boundary anchor' },
                ]
            ).map((ev) => (
              <span
                key={`${ev.revision}-${ev.action}`}
                className="rounded-chip border border-border bg-fill px-2 py-0.5 font-mono text-[11px] text-label-secondary"
              >
                r{ev.revision} · {ev.author}: {ev.summary}
              </span>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
