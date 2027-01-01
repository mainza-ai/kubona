'use client';

import React, { useState } from 'react';
import {
  exportBloodCinemaReel,
  fetchBloodShaderWgsl,
  fetchBloodVisualScene,
  hasWebGpuSupport,
  renderBloodShaderPng,
  type KubonaShaderId,
} from '@/lib/blood-visual';

interface BloodShaderViewportProps {
  defaultShader?: KubonaShaderId;
}

export default function BloodShaderViewport({
  defaultShader = 'orbital_density',
}: BloodShaderViewportProps) {
  const [shaderId, setShaderId] = useState<KubonaShaderId>(defaultShader);
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const [evidenceId, setEvidenceId] = useState<string>('');
  const [wgslLen, setWgslLen] = useState<number>(0);
  const [sceneRev, setSceneRev] = useState<number | null>(null);
  const [status, setStatus] = useState<string>('Idle — click Render to generate a bit-identical Blood shader proof');
  const [busy, setBusy] = useState<boolean>(false);

  const webgpu = hasWebGpuSupport();

  const handleRender = async () => {
    setBusy(true);
    setStatus('Rendering via kubona-visual…');
    try {
      const [wgsl, rendered, scene] = await Promise.all([
        fetchBloodShaderWgsl(shaderId),
        renderBloodShaderPng(shaderId, 320, 200, 0.25),
        fetchBloodVisualScene().catch(() => null),
      ]);
      if (previewUrl) URL.revokeObjectURL(previewUrl);
      setPreviewUrl(URL.createObjectURL(rendered.blob));
      setEvidenceId(rendered.evidenceId);
      setWgslLen(wgsl.length);
      setSceneRev(scene?.scene.revision ?? null);
      setStatus(
        `Rendered ${shaderId} (${webgpu ? 'WebGPU WGSL ready' : 'CPU PNG fallback'}, WGSL ${wgsl.length} B)`,
      );
    } catch (err) {
      setStatus(err instanceof Error ? err.message : 'Blood visual render unavailable');
    } finally {
      setBusy(false);
    }
  };

  const handleCinema = async (format: 'png' | 'ffv1') => {
    setBusy(true);
    setStatus(`Exporting 4D ${format.toUpperCase()} discovery reel…`);
    try {
      const reel = await exportBloodCinemaReel({ shaderId, format, numFrames: 6 });
      const url = URL.createObjectURL(reel.blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = `kubona-${shaderId}.${format === 'ffv1' ? 'kbf1' : 'png'}`;
      a.click();
      URL.revokeObjectURL(url);
      setEvidenceId(reel.evidenceId);
      setStatus(`Exported ${reel.frames}-frame ${reel.format} reel (sha256 ${reel.payloadSha256.slice(0, 12)}…)`);
    } catch (err) {
      setStatus(err instanceof Error ? err.message : '4D cinema export unavailable');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-3 rounded-card border border-border bg-field p-3 text-caption" data-testid="blood-shader-viewport">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <label htmlFor="blood-shader-select" className="font-semibold text-text">
            Blood WGSL Shader
          </label>
          <select
            id="blood-shader-select"
            value={shaderId}
            onChange={(e) => setShaderId(e.target.value as KubonaShaderId)}
            className="rounded-control-compact border border-border bg-surface px-2 py-1 text-text"
          >
            <option value="orbital_density">Orbital Density (SpatialCanvas3D)</option>
            <option value="epistemic_orb">Epistemic Wavefunction Orb</option>
            <option value="qec_ler_terrain">Cividis QEC LER Terrain (NULL-masked)</option>
            <option value="bioalign_contact">BioAlign v2 Contact &amp; Hinge Map</option>
          </select>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            disabled={busy}
            onClick={() => { void handleRender(); }}
            className="rounded-control-compact border border-border bg-tile px-2.5 py-1 text-text disabled:opacity-40"
          >
            Render Proof
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => { void handleCinema('png'); }}
            className="rounded-control-compact border border-border bg-tile px-2.5 py-1 text-text disabled:opacity-40"
          >
            Export 4D Strip (PNG)
          </button>
          <button
            type="button"
            disabled={busy}
            onClick={() => { void handleCinema('ffv1'); }}
            className="rounded-control-compact border border-border bg-tile px-2.5 py-1 text-text disabled:opacity-40"
          >
            Export Lossless FFV1
          </button>
        </div>
      </div>

      <p className="font-mono text-[11px] text-label-secondary" role="status">
        {status}
        {evidenceId ? ` · ${evidenceId.slice(0, 20)}…` : ''}
        {sceneRev !== null ? ` · scene rev ${sceneRev}` : ''}
        {wgslLen > 0 ? ` · ${wgslLen} B WGSL` : ''}
      </p>

      {previewUrl && (
        // eslint-disable-next-line @next/next/no-img-element
        <img
          src={previewUrl}
          alt={`Blood ${shaderId} scientific render`}
          className="max-h-56 w-auto rounded-control border border-border"
        />
      )}
    </div>
  );
}
