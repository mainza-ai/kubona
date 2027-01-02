'use client';

import React, { useState, useMemo, useEffect, useCallback } from 'react';
import dynamic from 'next/dynamic';
import { Atom, Code, Copy, Check, Orbit } from 'lucide-react';
import { CampaignState } from '@/types';
import { CircuitDiagram } from '@/components/common/CircuitDiagram';
import { admetGeometry, builtinGeometry, builtinKey, bondAngle, parseXyz, project2D, type MoleculeGeometry } from '@/lib/molecule-geometry';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { Button } from '@/components/ui/Button';
import { Field, TextArea } from '@/components/ui/Forms';
import { defaultAtlasLensPrompt } from '@/lib/atlasPrompt';
import { fetchCanvasLayout, saveCanvasLayout, fetchMolecularADMET, fetchJobs, runExperiment, requestObservatoryLens, fetchObservatoryLensStatus, resolveObservatoryLens, fetchLensHistory, type LensHistoryOp } from '@/lib/api';
import { dissociationEnergyHartree, equilibriumBondDistanceAngstrom, morseEnergyHartree } from '@/lib/morse';
import { fmtFixed } from '@/lib/guards';
import { probeBloodVisualCapability } from '@/lib/blood-capability';

// Wave-3 code-split: three.js + EXR must not load on first paint for users
// who never open 3D. The observatory (SpatialCanvas3D, which statically
// pulls three + OrbitControls + the depth-encode chisel path) loads only
// when canvasMode flips to 'observatory'. ssr:false because WebGL has no
// server render; the loading fallback is an honest skeleton, never blank.
// The illustrative/schematic gating below (canvasMode === 'observatory'
// branch) is unchanged — only the import mechanism moved.
const LazyBloodShaderViewport = React.lazy(() => import('@/components/common/BloodShaderViewport'));
const LazyBloodNativePanel = React.lazy(() => import('@/components/chromosphere/BloodNativePanel'));

const SpatialCanvas3D = dynamic(
  () => import('./SpatialCanvas3D').then((m) => m.SpatialCanvas3D),
  {
    ssr: false,
    loading: () => (
      <div
        role="status"
        aria-label="Loading 3D observatory"
        className="flex-1 flex items-center justify-center min-h-[520px] rounded-card border border-border bg-canvas animate-pulse"
      >
        <span className="text-label font-mono text-muted">Loading 3D observatory…</span>
      </div>
    ),
  },
);

interface SpatialCanvasProps {
  campaign?: CampaignState | null;
}

export function SpatialCanvas({ campaign }: SpatialCanvasProps) {
  const [canvasMode, setCanvasMode] = useState<'workbench' | 'observatory'>('workbench');
  const [bloodActive, setBloodActive] = useState(false);
  const [layoutStatus, setLayoutStatus] = useState<string | null>(null);
  useEffect(() => {
    let active = true;
    void probeBloodVisualCapability().then((ok) => {
      if (active) setBloodActive(ok);
    });
    return () => {
      active = false;
    };
  }, []);
  const [canvasCamera, setCanvasCamera] = useState<{
    position: [number, number, number];
    target: [number, number, number];
  } | null>(null);
  // Persisted canvas layout is session-scoped: display mode plus the
  // operator-arranged 3D camera (position + orbit target).
  useEffect(() => {
    const sid = campaign?.session_id;
    if (!sid) return;
    let live = true;
    fetchCanvasLayout(sid).then((layout) => {
      if (!live || !layout) return;
      if (layout.canvas_mode === 'observatory' || layout.canvas_mode === 'workbench') {
        setCanvasMode(layout.canvas_mode);
      }
      const cam = layout.canvas_camera as { position?: unknown; target?: unknown } | undefined;
      const isVec3 = (v: unknown): v is [number, number, number] =>
        Array.isArray(v) && v.length === 3 && v.every((n) => typeof n === 'number' && Number.isFinite(n));
      if (cam && isVec3(cam.position) && isVec3(cam.target)) {
        setCanvasCamera({ position: cam.position, target: cam.target });
      }
      setLayoutStatus('layout restored');
    });
    return () => { live = false; };
  }, [campaign?.session_id]);

  // Discovery target
  const targetSystem = campaign?.target_system || 'No target';
  
  const systemDisplayName = useMemo(() => {
    const raw = campaign?.quantum_factors?.target_molecule || campaign?.target_system || 'No target';
    const upper = raw.toUpperCase();
    if (upper === 'H2' || upper === 'H₂' || upper.includes('HYDROGEN')) return 'Hydrogen Molecule (H₂)';
    if (upper.includes('LIH') || upper.includes('LITHIUM')) return 'Lithium Hydride (LiH)';
    if (upper.includes('BEH2') || upper.includes('BERYLLIUM')) return 'Beryllium Hydride (BeH₂)';
    if (upper.includes('H2O') || upper.includes('WATER')) return 'Water Molecule (H₂O)';
    if (upper.includes('N2') || upper.includes('NITROGEN')) return 'Dinitrogen (N₂)';
    if (upper.includes('CO2')) return 'Carbon Dioxide (CO₂)';
    if (upper.includes('CO')) return 'Carbon Monoxide (CO)';
    return raw;
  }, [campaign?.target_system, campaign?.quantum_factors?.target_molecule]);

  const [atom1, atom2] = useMemo(() => {
    const mol = (campaign?.quantum_factors?.molecular_formula || campaign?.quantum_factors?.target_molecule || '').toUpperCase();
    if (mol.includes('LIH') || mol === 'LIH') return ['Li', 'H'];
    if (mol.includes('BEH') || mol === 'BEH2') return ['Be', 'H'];
    if (mol.includes('H2O')) return ['H', 'O'];
    if (mol.includes('N2')) return ['N₁', 'N₂'];
    if (mol.includes('CO2') || mol === 'CO') return ['C', 'O'];
    if (mol.includes('HF')) return ['H', 'F'];
    if (mol.includes('NH3')) return ['N', 'H'];
    if (mol.includes('CH4')) return ['C', 'H'];

    // Whitelist valid chemical symbols strictly from formula (never arbitrary English words)
    const validElements = ['H', 'He', 'Li', 'Be', 'B', 'C', 'N', 'O', 'F', 'Ne', 'Na', 'Mg', 'Al', 'Si', 'P', 'S', 'Cl', 'Br', 'I'];
    const formula = campaign?.quantum_factors?.molecular_formula || campaign?.quantum_factors?.target_molecule || '';
    const matches = (formula.match(/([A-Z][a-z]?)/g) || []).filter((el) => validElements.includes(el));
    if (matches.length >= 2 && matches[0] !== matches[1]) {
      return [matches[0], matches[1]];
    }
    if (matches.length >= 1) {
      return [`${matches[0]}₁`, `${matches[0]}₂`];
    }
    return ['?', '?'];
  }, [campaign?.quantum_factors?.molecular_formula, campaign?.quantum_factors?.target_molecule]);

  // Equilibrium bond distance (single source of truth: @/lib/morse —
  // shared with the 3D observatory so both surfaces agree).
  const equilibriumR = useMemo(() => {
    if (campaign?.quantum_factors?.bond_distance) return campaign.quantum_factors.bond_distance;
    return equilibriumBondDistanceAngstrom(campaign?.target_system);
  }, [campaign?.quantum_factors?.bond_distance, campaign?.target_system]);

  const campaignBondDist = campaign?.quantum_factors?.bond_distance;
  // H9: equilibriumR falls back to the Morse table when the campaign carries
  // no bond distance — the reset label says so.
  const equilibriumFromTable = campaignBondDist == null;
  const [userBondDistance, setUserBondDistance] = useState<number | null>(null);
  const [prevCampaignKey, setPrevCampaignKey] = useState<string>('');

  const currentCampaignKey = `${campaign?.session_id || ''}-${campaign?.target_system || ''}`;
  if (currentCampaignKey !== prevCampaignKey) {
    setPrevCampaignKey(currentCampaignKey);
    setUserBondDistance(null);
  }

  const bondDistance = userBondDistance ?? (campaignBondDist || equilibriumR);
  const setBondDistance = (val: number) => setUserBondDistance(val);
  // F-15: multi-atom geometry from a recorded optimized structure, exact
  // built-ins, an explicit XYZ block, or RDKit 2D depiction for a SMILES.
  const [smilesGeometry, setSmilesGeometry] = useState<MoleculeGeometry | null>(null);
  const [geometryError, setGeometryError] = useState<string | null>(null);
  const builtinMol = useMemo(
    () => builtinKey(campaign?.target_system, campaign?.quantum_factors?.target_molecule),
    [campaign?.target_system, campaign?.quantum_factors?.target_molecule],
  );
  const [xyzText, setXyzText] = useState('');
  const xyzMol = useMemo(() => parseXyz(xyzText), [xyzText]);
  useEffect(() => {
    const smiles = String(campaign?.smiles ?? '').trim();
    let live = true;
    if (!smiles || builtinMol || xyzMol) {
      queueMicrotask(() => { if (live) setSmilesGeometry(null); });
      return () => { live = false; };
    }
    void fetchMolecularADMET(smiles).then((payload) => {
      if (!live) return;
      const geom = admetGeometry(payload);
      setSmilesGeometry(geom);
      setGeometryError(geom ? null : 'The chemistry bridge returned no geometry for this SMILES.');
    }).catch(() => { if (live) setGeometryError('The chemistry bridge did not return a geometry for this SMILES.'); });
    return () => { live = false; };
  }, [campaign?.smiles, builtinMol, xyzMol]);
  const moleculeGeom = useMemo(
    () => (builtinMol ? builtinGeometry(builtinMol) : null) ?? xyzMol ?? smilesGeometry,
    [builtinMol, xyzMol, smilesGeometry],
  );
  const h2oAngle = useMemo(
    () => (moleculeGeom && moleculeGeom.atoms.length === 3 ? bondAngle(moleculeGeom, 1, 0, 2) : null),
    [moleculeGeom],
  );


  const [disclosureDepth, setDisclosureDepth] = useState<1 | 2 | 3>(1);
  const [circuitViewMode, setCircuitViewMode] = useState<'schematic' | 'qasm' | 'diagram'>('schematic');
  const [copiedQasm, setCopiedQasm] = useState(false);
  const [vqeBusy, setVqeBusy] = useState(false);
  const [vqeNotice, setVqeNotice] = useState<string | null>(null);

  const handleRunVqeAtBondDistance = async () => {
    const sid = campaign?.session_id;
    if (!sid || vqeBusy) return;
    setVqeBusy(true);
    setVqeNotice(null);
    const rawMol = (campaign?.quantum_factors?.target_molecule || campaign?.target_system || '').toUpperCase();
    const molecule = rawMol.includes('LIH') ? 'LiH' : rawMol.includes('BEH2') ? 'BeH2' : rawMol.includes('H2O') ? 'H2O'
      : (rawMol === '' || rawMol === 'H2' || rawMol === 'H₂' || rawMol.includes('HYDROGEN')) ? 'H2' : '';
    if (!molecule) {
      setVqeNotice(`Unsupported molecule ${rawMol || '(none)'}: refusing to dispatch a VQE run rather than substituting H2.`);
      return;
    }
    const rVal = Number(bondDistance.toFixed(4));
    try {
      const res = await runExperiment(
        sid,
        { kind: 'vqe', molecule, bond_distance: rVal, shots: 4096 },
        `canvas-vqe-${Date.now()}`,
      );
      if (!res.ok) {
        setVqeNotice(`VQE dispatch refused: ${res.error || 'unknown error'}`);
      } else {
        setVqeNotice(`Dispatched local VQE (${molecule} at R=${rVal} Å, $0.00) · job ${res.job?.id?.slice(0, 8) ?? 'queued'}`);
      }
    } finally {
      setVqeBusy(false);
    }
  };

  // H8 / PC-5: infer SMILES only for recognized chemical targets; unknown/non-chemical
  // targets (e.g. QEC, MaxCut) return null instead of fabricating H2 ([H][H]) ADMET.
  const smilesInferred = !campaign?.smiles;
  const targetSmiles = useMemo(() => {
    if (campaign?.smiles) return campaign.smiles;
    const sys = (campaign?.quantum_factors?.target_molecule || campaign?.target_system || '').toUpperCase();
    if (!sys || sys === 'NO TARGET') return null;
    if (sys.includes('LIH') || sys.includes('LITHIUM')) return '[Li+].[H-]';
    if (sys.includes('BEH2') || sys.includes('BERYLLIUM')) return '[H][Be][H]';
    if (sys.includes('H2O') || sys.includes('WATER')) return 'O';
    if (sys.includes('CO2')) return 'O=C=O';
    if (sys.includes('CO')) return '[C-]#[O+]';
    if (sys.includes('N2') || sys.includes('NITROGEN')) return 'N#N';
    if (sys === 'H2' || sys === 'H₂' || sys.includes('HYDROGEN') || /\bH2\b/.test(sys)) return '[H][H]';
    return null;
  }, [campaign?.smiles, campaign?.quantum_factors?.target_molecule, campaign?.target_system]);

  const [admetProfile, setAdmetProfile] = useState<Record<string, unknown> | null>(null);
  const [admetLoading, setAdmetLoading] = useState(false);
  const [admetSmiles, setAdmetSmiles] = useState<string | null>(null);

  // Compiler-honest scalars: the React Compiler reads `campaign` as a whole
  // object through optional chaining, so the lens callback depends on these
  // scalars instead of `campaign?.x` expressions (P0c lint fix).
  const lensSessionId = campaign?.session_id;
  const lensTargetSystem = campaign?.target_system || 'No target';

  const [isGeneratingLens, setIsGeneratingLens] = useState(false);
  const [lensError, setLensError] = useState<string | null>(null);
  const [lensImageUrl, setLensImageUrl] = useState<string | null>(null);
  const [lensPromptUsed, setLensPromptUsed] = useState<string | null>(null);
  // Actual reserved amount from the dispatch response — the only cost
  // figure the UI may show. No hardcoded prices in idle chrome (F-14).
  const [lensCostUsd, setLensCostUsd] = useState<number | null>(null);
  const [lensHistory, setLensHistory] = useState<LensHistoryOp[]>([]);
  const [lensOpId, setLensOpId] = useState<string | null>(null);
  // Editable outbound prompt preview; initialized from the same canonical
  // default the backend uses and reset when the target system changes.
  const [lensPrompt, setLensPrompt] = useState<string>(() => defaultAtlasLensPrompt(lensTargetSystem));

  const handleRequestAtlasLens = useCallback(async (snapshotDataUrl: string | null) => {
    const sid = lensSessionId;
    if (!sid) {
      setLensError('No active campaign session to debit spend');
      return;
    }
    setIsGeneratingLens(true);
    setLensError(null);
    setLensCostUsd(null);
    try {
      const prompt = lensPrompt.trim();
      const resp = await requestObservatoryLens({
        sessionId: sid,
        targetSystem: lensTargetSystem,
        ...(prompt ? { prompt } : {}),
        // Q-37: live terrain snapshot when capturable; otherwise undefined
        // and the backend fail-closes (no stock imagery, ever).
        imageUrl: snapshotDataUrl ?? undefined,
      });
      if (!resp.ok) {
        setLensError(resp.error || 'Failed to synthesize lens');
        setIsGeneratingLens(false);
      } else if (resp.operation_id) {
        setLensImageUrl(null);
        setLensPromptUsed(null);
        setLensCostUsd(resp.cost_usd ?? null);
        setLensOpId(resp.operation_id);
      } else {
        setIsGeneratingLens(false);
      }
    } catch (e) {
      setLensError((e as Error).message);
      setIsGeneratingLens(false);
    }
  }, [lensSessionId, lensTargetSystem, lensPrompt]);

  // P1: depth-conditioned chisel from an uploaded encoder depth asset.
  // Shares the lens rail (spend, poll, resolve) with the snapshot path.
  const handleRequestDepthChisel = useCallback(async (
    depthAssetId: string,
    camera: { position: number[]; orientation: number[] },
  ) => {
    const sid = lensSessionId;
    if (!sid) {
      setLensError('No active campaign session to debit spend');
      return;
    }
    setIsGeneratingLens(true);
    setLensError(null);
    setLensCostUsd(null);
    try {
      const prompt = lensPrompt.trim();
      const resp = await requestObservatoryLens({
        sessionId: sid,
        targetSystem: lensTargetSystem,
        ...(prompt ? { prompt } : {}),
        taskType: 'atlasChisel',
        depthAssetId,
        camera,
      });
      if (!resp.ok) {
        setLensError(resp.error || 'Failed to dispatch chisel');
        setIsGeneratingLens(false);
      } else if (resp.operation_id) {
        setLensImageUrl(null);
        setLensPromptUsed(null);
        setLensCostUsd(resp.cost_usd ?? null);
        setLensOpId(resp.operation_id);
      } else {
        setIsGeneratingLens(false);
      }
    } catch (e) {
      setLensError((e as Error).message);
      setIsGeneratingLens(false);
    }
  }, [lensSessionId, lensTargetSystem, lensPrompt]);

  // P6: per-session reservation ledger (our records, not rated invoices).
  // Session-change resets happen during render (campaign-key guard); the
  // effect body only fetches. Key is normalized to '' so undefined sessions
  // don't retrigger every render.
  const [prevLensSession, setPrevLensSession] = useState<string | null>(null);
  const lensSessionKey = `${lensSessionId ?? ''}|${lensTargetSystem}`;
  if (lensSessionKey !== (prevLensSession ?? '')) {
    setPrevLensSession(lensSessionKey);
    setLensHistory([]);
    setLensPromptUsed(null);
    setLensCostUsd(null);
    setLensPrompt(defaultAtlasLensPrompt(lensTargetSystem));
  }
  const refreshLensHistory = useCallback(async (sid: string) => {
    try {
      const h = await fetchLensHistory(sid);
      if (h.ok) setLensHistory(h.operations ?? []);
    } catch {
      /* history is advisory */
    }
  }, []);

  useEffect(() => {
    if (!lensSessionId) return;
    let cancelled = false;
    // setState lives in the promise callback (same as the poll effect),
    // never synchronously in the effect body.
    fetchLensHistory(lensSessionId)
      .then((h) => {
        if (!cancelled && h.ok) setLensHistory(h.operations ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [lensSessionId]);

  useEffect(() => {
    if (!lensOpId || lensImageUrl) return;
    let cancelled = false;
    // Bounded poll: 40 attempts x 3 s (2 min ceiling) with a terminal
    // timeout error — never an open-ended interval. P1 adds backoff +
    // Retry-After honoring for 429s.
    let attempts = 0;
    const maxAttempts = 40;
    const interval = setInterval(async () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      try {
        attempts += 1;
        if (attempts > maxAttempts) {
          if (!cancelled) {
            setLensError('Timed out waiting for the Atlas operation (2 min): keep the operation ID and check the World Labs console, or retry with the same request');
            setLensOpId(null);
            setIsGeneratingLens(false);
          }
          clearInterval(interval);
          return;
        }
        const data = await fetchObservatoryLensStatus(lensOpId);
        if (cancelled) return;
        if (data.error) {
          const errMsg = typeof data.error === 'string'
            ? data.error
            : (data.error as { message?: string })?.message || 'Atlas operation failed';
          setLensError(errMsg);
          setLensOpId(null);
          setIsGeneratingLens(false);
          clearInterval(interval);
          return;
        }
        if (data.done) {
          const resp = data.response as { frames?: Array<{ imageAsset?: { url?: string } }> } | undefined;
          const url = resp?.frames?.[0]?.imageAsset?.url;
          if (url) {
            setLensImageUrl(url);
          } else {
            setLensError('Atlas operation completed but returned no image frame');
          }
          setLensOpId(null);
          setIsGeneratingLens(false);
          clearInterval(interval);
          // P1: persist + surface the model-consumed prompt via resolve.
          const sid = lensSessionId;
          const opId = lensOpId;
          if (sid && opId) {
            resolveObservatoryLens({ sessionId: sid, operationId: opId })
              .then((r) => {
                if (!cancelled && r.ok && r.prompt_used) setLensPromptUsed(r.prompt_used);
                void refreshLensHistory(sid);
              })
              .catch(() => {
                void refreshLensHistory(sid);
              });
          }
        }
      } catch {
        // keep polling
      }
    }, 3000);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [lensOpId, lensImageUrl, lensSessionId, refreshLensHistory]);

  const [customAdmetSmiles, setCustomAdmetSmiles] = useState<string | null>(null);
  const [customSmilesInput, setCustomSmilesInput] = useState<string>('');
  const effectiveAdmetSmiles = customAdmetSmiles ?? targetSmiles;

  // Adjust state during render when the target changes (same pattern as
  // the campaign-key guard above): reset profile + loading synchronously,
  // then the effect below fetches exactly once per target. This keeps
  // setState out of the effect body (react-hooks/set-state-in-effect).
  if (effectiveAdmetSmiles !== admetSmiles) {
    setAdmetSmiles(effectiveAdmetSmiles);
    setAdmetProfile(null);
    setAdmetLoading(!!effectiveAdmetSmiles);
  }

  useEffect(() => {
    let cancelled = false;
    if (!admetSmiles) return;
    fetchMolecularADMET(admetSmiles)
      .then((data) => {
        if (!cancelled && data && !data.error) {
          setAdmetProfile(data);
        }
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setAdmetLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [admetSmiles]);

  // Compute energy on the fly from the shared physical Morse potential
  // (@/lib/morse) anchored to PySCF FCI. Same numbers as the 3D
  // observatory by construction (P0c: retired the ad-hoc |FCI|*0.15,
  // a=1.44 workbench-only parameterization).
  const energyCalculated = useMemo(() => {
    const Re = equilibriumR;
    const anchor = campaign?.classical_anchor;
    const anchorComputed = anchor?.anchor_computed === true;
    const fciRaw = anchor?.fci_exact_energy;
    const fciFinite = typeof fciRaw === 'number' && Number.isFinite(fciRaw);
    // No anchor → no Δ, no invented baseline. Model energy renders as
    // Morse extrapolation only when an anchor exists; otherwise UNVERIFIED.
    const fciGround = anchorComputed && fciFinite ? (fciRaw as number) : null;
    const De = dissociationEnergyHartree(campaign?.target_system);
    const deltaR = bondDistance - Re;
    const energy = fciGround != null ? morseEnergyHartree(deltaR, 0, De, fciGround) : null;
    const rhfRaw = anchor?.rhf_mean_field_energy;
    const rhfFinite = typeof rhfRaw === 'number' && Number.isFinite(rhfRaw);
    const rhfEnergy = anchorComputed && rhfFinite ? (rhfRaw as number) : null;
    const deltaMHa = fciGround != null && energy != null ? Math.abs(energy - fciGround) * 1000.0 : null;
    const nearEquilibrium = Math.abs(deltaR) < 0.01;
    return {
      anchorFci: fciGround,
      anchorComputed,
      modelEnergy: energy,
      rhf: rhfEnergy,
      deltaMHa,
      // Verified chrome only when the anchor was actually computed AND the
      // slider sits at equilibrium (where the model equals the anchor).
      // Anywhere else this is Morse extrapolation, labeled as such.
      anchored: anchorComputed && fciGround != null && nearEquilibrium,
      displaced: !nearEquilibrium,
    };
  }, [bondDistance, equilibriumR, campaign?.classical_anchor, campaign?.target_system]);

  // Atom positions for SVG physical rendering
  const atomOffset = useMemo(() => {
    // Map bond distance in Angstroms to pixel distance
    return Math.round(bondDistance * 110);
  }, [bondDistance]);

  // Dynamic Circuit parser from session QuantumFactors / OpenQASM
  const circuitData = useMemo(() => {
    const qf = campaign?.quantum_factors;
    const numQubits = (typeof qf?.qubit_count === 'number' && Number.isFinite(qf.qubit_count) ? qf.qubit_count : 0);
    const rawQasm = (qf?.qasm || '').trim();
    // No-circuit refusal state: without QASM there is no circuit to parse.
    // No schematic fallback is generated.
    const hasCircuit = rawQasm !== '';
    const qasmText = rawQasm;

    interface GateOp {
      id: string;
      type: string;
      label: string;
      qubit: number;
      col: number;
      targetQubit?: number;
      color: string;
    }
    const gates: GateOp[] = [];
    interface Conn {
      col: number;
      fromQubit: number;
      toQubit: number;
    }
    const connections: Conn[] = [];
    const colPointers = new Array(numQubits).fill(0);

    const lines = qasmText.split('\n').map((l) => l.trim().replace(/;$/, ''));
    for (const line of lines) {
      if (!line || line.startsWith('//') || line.startsWith('OPENQASM') || line.startsWith('include') || line.startsWith('qreg') || line.startsWith('creg')) {
        continue;
      }
      const cxMatch = line.match(/^(cx|cz)\s+q\[(\d+)\],\s*q\[(\d+)\]/i);
      if (cxMatch) {
        const gType = cxMatch[1].toUpperCase();
        const c = parseInt(cxMatch[2], 10);
        const t = parseInt(cxMatch[3], 10);
        if (c < numQubits && t < numQubits) {
          const col = Math.max(colPointers[c], colPointers[t]);
          gates.push({ id: `${gType}-c-${c}-${col}`, type: 'CX_CTRL', label: '•', qubit: c, col, targetQubit: t, color: 'text-accent-ink' });
          gates.push({ id: `${gType}-t-${t}-${col}`, type: gType === 'CZ' ? 'CZ_TGT' : 'CX_TGT', label: gType === 'CZ' ? 'Z' : '⊕', qubit: t, col, targetQubit: c, color: 'text-accent-ink' });
          connections.push({ col, fromQubit: Math.min(c, t), toQubit: Math.max(c, t) });
          colPointers[c] = col + 1;
          colPointers[t] = col + 1;
        }
        continue;
      }
      const ccxMatch = line.match(/^ccx\s+q\[(\d+)\],\s*q\[(\d+)\],\s*q\[(\d+)\]/i);
      if (ccxMatch) {
        const c1 = parseInt(ccxMatch[1], 10);
        const c2 = parseInt(ccxMatch[2], 10);
        const t = parseInt(ccxMatch[3], 10);
        if (c1 < numQubits && c2 < numQubits && t < numQubits) {
          const col = Math.max(colPointers[c1], colPointers[c2], colPointers[t]);
          gates.push({ id: `ccx-c1-${c1}-${col}`, type: 'CX_CTRL', label: '•', qubit: c1, col, targetQubit: t, color: 'text-accent-ink' });
          gates.push({ id: `ccx-c2-${c2}-${col}`, type: 'CX_CTRL', label: '•', qubit: c2, col, targetQubit: t, color: 'text-accent-ink' });
          gates.push({ id: `ccx-t-${t}-${col}`, type: 'CX_TGT', label: '⊕', qubit: t, col, targetQubit: c1, color: 'text-accent-ink' });
          connections.push({ col, fromQubit: Math.min(c1, c2, t), toQubit: Math.max(c1, c2, t) });
          colPointers[c1] = col + 1;
          colPointers[c2] = col + 1;
          colPointers[t] = col + 1;
        }
        continue;
      }
      const oneQMatch = line.match(/^(h|x|y|z|s|sdg|sx|t|tdg)\s+q\[(\d+)\]/i);
      if (oneQMatch) {
        const name = oneQMatch[1].toUpperCase();
        const q = parseInt(oneQMatch[2], 10);
        if (q < numQubits) {
          const col = colPointers[q];
          gates.push({ id: `${name}-${q}-${col}`, type: name, label: name, qubit: q, col, color: 'bg-soft-sky-wash border-soft-sky-edge text-soft-sky-ink' });
          colPointers[q] = col + 1;
        }
        continue;
      }
      const rotMatch = line.match(/^(rz|ry|rx)\(([^)]+)\)\s+q\[(\d+)\]/i);
      if (rotMatch) {
        const name = rotMatch[1].toUpperCase();
        const angle = parseFloat(rotMatch[2]);
        const angleDisplay = isNaN(angle) ? rotMatch[2] : angle.toFixed(2);
        const q = parseInt(rotMatch[3], 10);
        if (q < numQubits) {
          const col = colPointers[q];
          const color = name === 'RY' 
            ? 'bg-info-wash border-info-edge text-info-ink'
            : name === 'RZ'
            ? 'bg-success-wash border-success-edge text-success-ink'
            : 'bg-soft-lilac-wash border-soft-lilac-edge text-soft-lilac-ink';
          gates.push({
            id: `${name}-${q}-${col}`,
            type: name,
            label: `${name}(${angleDisplay})`,
            qubit: q,
            col,
            color,
          });
          colPointers[q] = col + 1;
        }
        continue;
      }
      const mMatch = line.match(/^measure\s+q\[(\d+)\]/i);
      if (mMatch) {
        const q = parseInt(mMatch[1], 10);
        if (q < numQubits) {
          const col = colPointers[q];
          gates.push({ id: `m-${q}-${col}`, type: 'MEASURE', label: '⏱ M', qubit: q, col, color: 'bg-warning-wash border-warning-edge text-warning-ink' });
          colPointers[q] = col + 1;
        }
        continue;
      }
    }

    const totalCols = Math.max(1, ...colPointers);
    const depthRaw = qf?.circuit_depth;
    const twoQRaw = qf?.two_qubit_gates;
    return {
      numQubits,
      totalCols,
      gates,
      connections,
      rawQasm: qasmText,
      hasCircuit,
      ansatzTitle: qf?.ansatz_family || 'Ansatz not recorded',
      depth: typeof depthRaw === 'number' && Number.isFinite(depthRaw) ? depthRaw : 0,
      depthLive: typeof depthRaw === 'number' && Number.isFinite(depthRaw),
      twoQubitGates: typeof twoQRaw === 'number' && Number.isFinite(twoQRaw) ? twoQRaw : 0,
      twoQLive: typeof twoQRaw === 'number' && Number.isFinite(twoQRaw),
    };
  }, [campaign?.quantum_factors]);

  // PC-5: Hydrate Depth-3 Pauli Hamiltonian terms from completed session jobs
  // rather than showing a dead static comment whenever VQE/hardware jobs exist.
  const [pauliTerms, setPauliTerms] = useState<Array<[string, number]>>([]);
  useEffect(() => {
    const sid = campaign?.session_id;
    let live = true;
    if (!sid) {
      queueMicrotask(() => { if (live) setPauliTerms([]); });
      return () => { live = false; };
    }
    void fetchJobs(sid)
      .then((jobs) => {
        if (!live) return;
        for (const j of jobs) {
          if (!j.result_json) continue;
          const res = typeof j.result_json === 'object'
            ? (j.result_json as Record<string, unknown>)
            : (() => { try { return JSON.parse(String(j.result_json)) as Record<string, unknown>; } catch { return null; } })();
          const coeffs = (res?.pauli_coefficients ?? res?.hamiltonian_terms) as Record<string, unknown> | undefined;
          if (coeffs && typeof coeffs === 'object') {
            const entries = Object.entries(coeffs)
              .filter(([, v]) => typeof v === 'number' && Number.isFinite(v) && Math.abs(v) > 1e-12)
              .map(([k, v]) => [k, Number(v)] as [string, number]);
            if (entries.length > 0) {
              setPauliTerms(entries);
              return;
            }
          }
          const meas = res?.measurements as Record<string, Record<string, unknown>> | undefined;
          if (meas && typeof meas === 'object') {
            const entries = Object.entries(meas)
              .filter(([, v]) => v && typeof v.coefficient === 'number' && Number.isFinite(v.coefficient))
              .map(([k, v]) => [k, Number(v.coefficient)] as [string, number]);
            if (entries.length > 0) {
              setPauliTerms(entries);
              return;
            }
          }
        }
        setPauliTerms([]);
      })
      .catch(() => {
        if (live) setPauliTerms([]);
      });
    return () => { live = false; };
  }, [campaign?.session_id]);

  const hamiltonianString = pauliTerms.length > 0
    ? `H = ${pauliTerms.slice(0, 24).map(([p, c], i) => `${i > 0 ? (c >= 0 ? ' + ' : ' - ') : (c < 0 ? '-' : '')}${Math.abs(c).toFixed(4)}·${p}`).join('')}${pauliTerms.length > 24 ? ` (+${pauliTerms.length - 24} terms)` : ''}`
    : '// Hamiltonian coefficients not recorded for this campaign yet — run VQE to populate measured Pauli terms.';

  if (!campaign) {
    return (
      <div className="relative min-h-[560px] sm:min-h-[680px] rounded-sheet overflow-hidden bg-page border border-border-strong shadow-[var(--shadow-float)] flex items-center justify-center p-8 text-center">
        <div className="space-y-2">
          <h2 className="text-body-large font-semibold text-text">Molecular Workbench</h2>
          <p className="text-label text-muted">No campaign proposal is selected. Create or open a campaign to give the workbench a target.</p>
        </div>
      </div>
    );
  }

  return (
    <div className="relative min-h-[560px] sm:min-h-[680px] rounded-sheet overflow-hidden bg-page border border-border-strong shadow-[var(--shadow-float)] flex flex-col justify-between p-4 sm:p-8 select-none">
      {/* Ambient Radial Discovery Lighting */}
      <div 
        className="absolute inset-0 pointer-events-none opacity-40 transition-opacity duration-1000"
        style={{
          background: `radial-gradient(circle 450px at 50% 45%, ${energyCalculated.anchored ? 'rgba(16, 185, 129, 0.15)' : 'rgba(245, 158, 11, 0.15)'}, transparent 75%)`,
        }}
      />

      {/* Top Floating Instrument Bar: Goal & Truth Indicator */}
      <div className="relative z-10 flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center space-x-3.5">
          <div className="w-10 h-10 rounded-card bg-surface border border-border flex items-center justify-center shadow-inner">
            <Atom className="w-5 h-5 text-accent-ink animate-float-gentle" />
          </div>
          <div>
            <div className="flex items-center space-x-2">
              <h2 className="text-body-large font-semibold text-text tracking-tight">
                {systemDisplayName}
              </h2>
              <span className="text-[12px] font-mono font-medium px-2 py-0.5 rounded-capsule bg-info-wash text-info-ink border border-info-edge">
                Ground State PES
              </span>
              <ProvenanceBadge kind="model" detail="Morse potential visualization; measured anchors are labeled separately." />
            </div>
            <p className="hidden sm:block text-label text-label-secondary mt-0.5">
              Direct physical manipulation of nuclear coordinates and electronic structure
            </p>
            {!bloodActive && (
              <p className="hidden sm:block text-[12px] font-code text-faint mt-0.5">
                2-atom schematic only — larger systems still render two bubbles
              </p>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-end gap-2 sm:gap-3">
          {/* Mode Switcher: 2D Workbench vs 3D Observatory */}
          <div role="group" aria-label="Canvas mode" className="flex items-center p-1 rounded-card bg-surface border border-border shadow-inner">
            <button
              onClick={() => setCanvasMode('workbench')}
              aria-pressed={canvasMode === 'workbench'}
              className={`px-3 py-1 rounded-row text-label font-medium transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] ${
                canvasMode === 'workbench'
                  ? 'bg-fill-hover text-text font-semibold shadow-sm'
                  : 'text-muted hover:text-text'
              }`}
            >
              2D Workbench
            </button>
            <button
              onClick={() => setCanvasMode('observatory')}
              aria-pressed={canvasMode === 'observatory'}
              className={`px-3 py-1 rounded-row text-label font-medium transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] flex items-center gap-1.5 ${
                canvasMode === 'observatory'
                  ? 'bg-info-wash text-info-ink border border-info-edge font-semibold shadow-sm'
                  : 'text-muted hover:text-text'
              }`}
            >
              <Orbit className="w-3.5 h-3.5 text-accent-ink" />
              <span>3D Observatory</span>
            </button>
          </div>

          <button
            type="button"
            onClick={() => {
              const sid = campaign?.session_id;
              if (!sid) { setLayoutStatus('no session — layout not saved'); return; }
              void saveCanvasLayout(sid, {
                canvas_mode: canvasMode,
                ...(canvasCamera ? { canvas_camera: canvasCamera } : {}),
              }).then((out) => {
                setLayoutStatus(out.ok ? 'layout saved' : `layout save refused (${out.error ?? 'unknown'})`);
              });
            }}
            className="px-3 py-1.5 rounded-card bg-surface border border-border text-label text-label-secondary hover:bg-fill-hover"
          >
            Save layout
          </button>
          {layoutStatus && <span className="text-[12px] font-code text-muted">{layoutStatus}</span>}

          {/* Calm Truth Status Indicator */}
          <div className="flex max-w-full flex-wrap items-center gap-x-2.5 gap-y-1 px-3 py-1.5 rounded-card bg-float border border-border-strong">
            <div className={`w-2 h-2 rounded-capsule ${energyCalculated.anchored ? 'bg-success shadow-[0_0_12px_rgba(52,211,153,0.8)]' : 'bg-warning shadow-[0_0_12px_rgba(251,191,36,0.8)]'}`} />
            <ProvenanceBadge kind={energyCalculated.anchored ? 'computed' : 'model'} detail={energyCalculated.anchored ? 'Computed classical FCI anchor (PySCF).' : 'Morse extrapolation from a model.'} />
            <span className="text-label font-medium text-text">
              {energyCalculated.anchored
                ? 'Anchored at computed FCI'
                : energyCalculated.displaced
                  ? 'Morse extrapolation — not measured at this R'
                  : 'Unverified anchor (bridge unavailable)'}
            </span>
            <span className="text-label text-muted">•</span>
            <span className="text-label font-mono font-semibold text-text">
              {energyCalculated.deltaMHa != null && Number.isFinite(energyCalculated.deltaMHa) ? `Δ = ${energyCalculated.deltaMHa.toFixed(2)} mHa` : 'Δ = UNVERIFIED (no anchor)'}
            </span>
          </div>
        </div>
      </div>

      {/* 3D Observatory Representation Mode */}
      {canvasMode === 'observatory' && (
        <div className="relative z-10 flex-1 my-4">
          <SpatialCanvas3D
            campaign={campaign}
            initialCamera={canvasCamera}
            onCameraChange={setCanvasCamera}
            onSelectPoint={(pt) => setBondDistance(pt.bondDistance)}
            onRequestAtlasLens={handleRequestAtlasLens}
            onRequestDepthChisel={handleRequestDepthChisel}
            isGeneratingLens={isGeneratingLens}
            lensError={lensError}
            lensImageUrl={lensImageUrl}
            lensPromptUsed={lensPromptUsed}
            lensCostUsd={lensCostUsd}
            lensHistory={lensHistory}
            lensPrompt={lensPrompt}
            onLensPromptChange={setLensPrompt}
          />
        </div>
      )}

      {/* Chromosphere Live Optical Bench + Native Blood pkg/ui/web 12-Plane Wasm32 HUD */}
      {bloodActive && canvasMode !== 'observatory' && (
        <div className="relative z-10 my-2 grid grid-cols-1 xl:grid-cols-12 gap-3" data-testid="chromosphere-orbital-deck">
          <div className="xl:col-span-8">
            <React.Suspense fallback={<div className="text-caption text-muted">Loading Chromosphere Optical Bench…</div>}>
              <LazyBloodShaderViewport
                defaultShader="orbital_density"
                compact
                initialParams={{ bond_distance: bondDistance }}
              />
            </React.Suspense>
          </div>
          <div className="xl:col-span-4">
            <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood pkg/ui/web 12-plane HUD…</div>}>
              <LazyBloodNativePanel height={272} />
            </React.Suspense>
          </div>
        </div>
      )}

      {/* Top 3-Depth Progressive Disclosure Switcher (always visible above fold) */}
      {canvasMode === 'workbench' && (
        <div className="relative z-10 flex flex-wrap items-center justify-between gap-3 pt-2">
          <div role="group" aria-label="Workbench depth" className="flex items-center p-1 rounded-card bg-surface border border-border shadow-inner">
            {([
              [1, '1. Physical System'],
              [2, '2. Quantum Circuit'],
              [3, '3. Exact Integrals'],
            ] as const).map(([depth, label]) => (
              <button
                key={depth}
                type="button"
                aria-pressed={disclosureDepth === depth}
                onClick={() => setDisclosureDepth(depth)}
                className={`px-3.5 py-1.5 rounded-row text-label font-medium transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] ${
                  disclosureDepth === depth
                    ? 'bg-fill-hover text-text shadow-sm font-semibold'
                    : 'text-muted hover:text-text'
                }`}
              >
                {label}
              </button>
            ))}
          </div>
          <div className="flex items-center space-x-4 text-label font-mono">
            <div>
              <span className="text-muted font-medium">Morse model at R: </span>
              <span className="text-text font-bold">{energyCalculated.modelEnergy != null && Number.isFinite(energyCalculated.modelEnergy) ? `${energyCalculated.modelEnergy.toFixed(5)} Ha` : 'UNVERIFIED'}</span>
            </div>
            <div>
              <span className="text-muted font-medium">FCI anchor: </span>
              <span className="text-success-ink font-bold">{energyCalculated.anchorFci != null && Number.isFinite(energyCalculated.anchorFci) ? `${energyCalculated.anchorFci.toFixed(5)} Ha` : 'UNVERIFIED'}</span>
            </div>
          </div>
        </div>
      )}

      {/* Central Living Discovery Stage (Depth 1: The Molecular Target) */}
      {canvasMode === 'workbench' && disclosureDepth === 1 && (
        <div className="relative z-10 flex-1 flex flex-col items-center justify-center my-6">
          {/* Tactile Molecular Visualization */}
          <div className="relative w-full max-w-md h-56 flex items-center justify-center">
            {/* Electron Density Wave Cloud */}
            <div 
              className="absolute w-64 h-32 rounded-capsule opacity-30 blur-2xl transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-300"
              style={{
                background: energyCalculated.anchored
                  ? 'radial-gradient(ellipse at center, rgba(16, 185, 129, 0.4), transparent)'
                  : 'radial-gradient(ellipse at center, rgba(245, 158, 11, 0.4), transparent)',
                width: `${atomOffset + 120}px`,
              }}
            />

            {/* Intersite Covalent Bond Wire with Length Indicator */}
            <div 
              className="absolute h-0.5 bg-gradient-to-r from-accent via-success to-accent opacity-60 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-200"
              style={{ width: `${atomOffset}px` }}
            />

            {moleculeGeom && moleculeGeom.atoms.length > 2 ? (
              <svg
                viewBox="0 0 384 180"
                width={384}
                height={180}
                role="img"
                aria-label={`${systemDisplayName} ${moleculeGeom.atoms.length}-atom geometry`}
                data-testid="multi-atom-geometry"
                className="relative z-10"
              >
                {moleculeGeom.bonds.map(([a, b], i) => {
                  const pa = project2D(moleculeGeom, 384, 180)[a];
                  const pb = project2D(moleculeGeom, 384, 180)[b];
                  if (!pa || !pb) return null;
                  return <line key={`bond-${i}`} x1={pa.px} y1={pa.py} x2={pb.px} y2={pb.py} stroke="currentColor" strokeOpacity="0.55" strokeWidth="3" />;
                })}
                {project2D(moleculeGeom, 384, 180).map((a, i) => (
                  <g key={`atom-${i}`}>
                    <circle cx={a.px} cy={a.py} r={a.element === 'H' ? 12 : 18} className="fill-info-wash" stroke="currentColor" strokeOpacity="0.65" />
                    <text x={a.px} y={a.py + 4} textAnchor="middle" className="fill-current font-mono text-caption font-semibold">{a.element}</text>
                  </g>
                ))}
              </svg>
            ) : moleculeGeom ? (
              <>
                <div
                  className="absolute flex flex-col items-center transform -translate-x-1/2 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-200"
                  style={{ left: `calc(50% - ${atomOffset / 2}px)` }}
                >
                  <div className="w-14 h-14 rounded-capsule bg-gradient-to-br from-cyan-500 to-blue-600 shadow-xl flex items-center justify-center text-on-accent font-bold text-body-large border-2 border-border-strong">
                    {moleculeGeom.atoms[0]?.element ?? atom1}
                  </div>
                  <span className="text-[12px] font-mono text-info-ink mt-2 font-medium">Nuclear Core</span>
                </div>
                <div
                  className="absolute flex flex-col items-center transform translate-x-1/2 transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] duration-200"
                  style={{ left: `calc(50% + ${atomOffset / 2}px)` }}
                >
                  <div className="w-14 h-14 rounded-capsule bg-gradient-to-br from-emerald-500 to-teal-600 shadow-xl flex items-center justify-center text-on-accent font-bold text-body-large border-2 border-border-strong">
                    {moleculeGeom.atoms[1]?.element ?? atom2}
                  </div>
                  <span className="text-[12px] font-mono text-success-ink mt-2 font-medium">Nuclear Core</span>
                </div>
              </>
            ) : (
              <div role="status" className="relative z-10 max-w-xs rounded-row border border-warning-edge bg-warning-wash p-3 text-center text-caption text-warning-ink">
                {geometryError ?? `No geometry for ${systemDisplayName}: unsupported target. Supply an XYZ structure or a SMILES the chemistry bridge can resolve; nothing is substituted.`}
              </div>
            )}
            {/* Bond Length Badge (Floating on bond center) */}
            <div className="absolute -top-4 px-3 py-1 rounded-capsule bg-float border border-border-strong text-[12px] font-mono font-bold text-info-ink shadow-md">
              R = {typeof bondDistance === 'number' && Number.isFinite(bondDistance) ? bondDistance.toFixed(4) : 'UNVERIFIED'} Å
            </div>
          </div>

          {moleculeGeom && moleculeGeom.atoms.length > 2 && (
            <p className="mt-2 text-caption font-mono text-muted" data-testid="molecule-geometry-source">
              {moleculeGeom.atoms.length} atoms · {moleculeGeom.source} · {moleculeGeom.label}
              {h2oAngle != null ? ` · H–O–H ${h2oAngle.toFixed(1)}°` : ''}
            </p>
          )}
          {disclosureDepth >= 2 && (
            <TextArea
              label="XYZ geometry override (count, comment, then element x y z)"
              rows={3}
              value={xyzText}
              onChange={(e) => setXyzText(e.target.value)}
              placeholder={'3\nwater\nO 0 0 0\nH 0.756 0.585 0\nH -0.756 0.585 0'}
              className="mt-2 max-w-md"
            />
          )}

          {/* Direct Manipulation Tactile Bond Slider */}
          <div className="w-full max-w-md mt-6 space-y-3">
            <div className="flex justify-between items-center text-label text-label-secondary font-medium">
              <span>Bond Length Control</span>
              <button 
                onClick={() => setBondDistance(equilibriumR)}
                className="text-label text-accent-ink hover:underline transition-colors font-semibold"
              >
                Reset to Equilibrium ({equilibriumR} Å{equilibriumFromTable ? ' (table)' : ''})
              </button>
            </div>
            <input 
              type="range"
              min={Math.max(0.3, parseFloat((equilibriumR * 0.45).toFixed(3)))}
              max={parseFloat((equilibriumR * 2.2).toFixed(3))}
              step="0.005"
              value={bondDistance}
              onChange={(e) => setBondDistance(parseFloat(e.target.value))}
              className="w-full h-2 bg-fill rounded-control-compact appearance-none cursor-pointer accent-accent focus:outline-none focus:ring-2 focus:ring-accent-edge"
            />
            <div className="flex justify-between text-label font-mono text-label-secondary font-medium">
              <span>Compressed (Repulsive)</span>
              <span className="text-success-ink font-bold">Equilibrium Valley</span>
              <span>Dissociated</span>
            </div>
            {campaign?.session_id && (
              <div className="pt-1 flex flex-wrap items-center justify-between gap-2">
                <button
                  type="button"
                  disabled={vqeBusy}
                  onClick={() => void handleRunVqeAtBondDistance()}
                  className="px-3 py-1.5 rounded-control-compact bg-info-wash hover:opacity-90 border border-info-edge text-[12px] font-mono font-semibold text-info-ink disabled:opacity-50"
                >
                  {vqeBusy ? 'Running VQE…' : `Run Local VQE at R = ${bondDistance.toFixed(3)} Å ($0.00)`}
                </button>
                {vqeNotice && (
                  <span role="status" className="text-caption font-mono text-muted">{vqeNotice}</span>
                )}
              </div>
            )}
          </div>

          {/* Molecular Pharmacology & ADMET Profile (RDKit Bridge Anchored) */}
          <div className="w-full max-w-md mt-5 p-4 rounded-card bg-surface border border-border space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2 text-label">
              <span className="font-semibold text-label-secondary uppercase tracking-wider font-mono text-[12px] flex items-center space-x-2">
                <Atom className="w-4 h-4 text-success-ink" />
                <span>Molecular Pharmacology &amp; ADMET</span>
                <ProvenanceBadge kind="model" detail="RDKit heuristic pharmacology profile (not wet-lab measured)." />
              </span>
              <span className="text-muted font-mono text-[12px]">
                SMILES: <code className="text-info-ink">{effectiveAdmetSmiles ?? 'not chemical / none'}</code>{!customAdmetSmiles && targetSmiles && smilesInferred ? ' (inferred)' : ''}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              <div className="flex-1 min-w-[160px]">
                <Field
                  label="ADMET SMILES input"
                  hideLabel
                  placeholder={effectiveAdmetSmiles || 'Enter SMILES (e.g. CC(=O)OC1=CC=CC=C1C(=O)O)'}
                  value={customSmilesInput}
                  onChange={(e) => setCustomSmilesInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && customSmilesInput.trim()) {
                      setCustomAdmetSmiles(customSmilesInput.trim());
                    }
                  }}
                />
              </div>
              <Button
                size="compact"
                variant="secondary"
                onClick={() => {
                  if (customSmilesInput.trim()) setCustomAdmetSmiles(customSmilesInput.trim());
                }}
              >
                Profile
              </Button>
              {[
                { label: 'Aspirin', smiles: 'CC(=O)OC1=CC=CC=C1C(=O)O' },
                { label: 'PAINS', smiles: 'O=C1C=CC(=O)C=C1' },
                { label: 'Reset', smiles: '' },
              ].map((preset) => (
                <Button
                  key={preset.label}
                  size="compact"
                  variant="ghost"
                  onClick={() => {
                    if (!preset.smiles) {
                      setCustomAdmetSmiles(null);
                      setCustomSmilesInput('');
                    } else {
                      setCustomSmilesInput(preset.smiles);
                      setCustomAdmetSmiles(preset.smiles);
                    }
                  }}
                >
                  {preset.label}
                </Button>
              ))}
            </div>

            {admetLoading && (
              <div className="p-3 text-center text-label text-muted font-mono">
                Profiling molecular pharmacology via RDKit bridge...
              </div>
            )}

            {admetProfile && (
              <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-label font-mono">
                <div className="p-2.5 rounded-row bg-card border border-border">
                  <div className="text-[12px] text-muted uppercase">Mol Weight</div>
                  <div className="text-label font-semibold text-text mt-0.5">
                    {typeof admetProfile.molecular_weight === 'number' ? (admetProfile.molecular_weight as number).toFixed(2) : '—'} Da
                  </div>
                </div>

                <div className="p-2.5 rounded-row bg-card border border-border">
                  <div className="text-[12px] text-muted uppercase">cLogP</div>
                  <div className="text-label font-semibold text-text mt-0.5">
                    {typeof admetProfile.clogp === 'number' ? (admetProfile.clogp as number).toFixed(2) : '—'}
                  </div>
                </div>

                <div className="p-2.5 rounded-row bg-card border border-border">
                  <div className="text-[12px] text-muted uppercase">TPSA</div>
                  <div className="text-label font-semibold text-text mt-0.5">
                    {typeof admetProfile.tpsa === 'number' ? (admetProfile.tpsa as number).toFixed(1) : '—'} Å²
                  </div>
                </div>

                <div className="p-2.5 rounded-row bg-card border border-border">
                  <div className="text-[12px] text-muted uppercase">Synthesis</div>
                    <div className="text-label font-semibold text-success-ink mt-0.5 truncate" title={String(admetProfile.synthesizability ?? '')}>
                      {String(admetProfile.synthesizability ?? '—').split(' ')[0]}
                    </div>
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {/* Depth 2: Dynamic Variational Quantum Circuit Flow */}
      {canvasMode === 'workbench' && disclosureDepth === 2 && (
        <div className="relative z-10 flex-1 flex flex-col items-center justify-center my-6">
          <div className="w-full max-w-3xl bg-surface border border-border rounded-card p-6 space-y-6">
            <div className="flex flex-wrap items-center justify-between border-b border-border pb-3 gap-3">
              <div>
                <div className="flex items-center space-x-2">
                  <h3 className="text-body-strong font-semibold text-text">{circuitData.ansatzTitle}</h3>
                  <span className="text-[12px] font-mono px-2 py-0.5 rounded-inset bg-info-wash text-info-ink border border-info-edge">
                    {circuitData.numQubits} QUBITS
                  </span>
                </div>
                <p className="text-label text-muted mt-0.5">
                  {circuitData.hasCircuit
                    ? `Proposed circuit for ${targetSystem} (Depth: ${circuitData.depthLive ? circuitData.depth : '—'} · ${circuitData.twoQLive ? `${circuitData.twoQubitGates} CNOT` : 'CNOT count not recorded'})`
                    : `No circuit proposal is recorded for ${targetSystem}.`}
                </p>
              </div>

              <div className="flex items-center space-x-2">
                {/* View Mode Toggle */}
                <div className="flex items-center p-0.5 rounded-row bg-field border border-border text-label">
                  <button
                    onClick={() => setCircuitViewMode('schematic')}
                    className={`px-2.5 py-1 rounded-control-compact transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] font-medium ${
                      circuitViewMode === 'schematic' ? 'bg-surface-elev text-text shadow-sm' : 'text-muted hover:text-text'
                    }`}
                  >
                    Schematic
                  </button>
                  <button
                    onClick={() => setCircuitViewMode('diagram')}
                    className={`px-2.5 py-1 rounded-control-compact transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] font-medium ${
                      circuitViewMode === 'diagram' ? 'bg-surface-elev text-text shadow-sm' : 'text-muted hover:text-text'
                    }`}
                  >
                    Diagram
                  </button>
                  <button
                    onClick={() => setCircuitViewMode('qasm')}
                    className={`px-2.5 py-1 rounded-control-compact transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] font-medium flex items-center space-x-1 ${
                      circuitViewMode === 'qasm' ? 'bg-surface-elev text-text shadow-sm' : 'text-muted hover:text-text'
                    }`}
                  >
                    <Code className="w-3 h-3" />
                    <span>OpenQASM</span>
                  </button>
                </div>

                <span className="text-label font-mono text-info-ink bg-info-wash px-2.5 py-1 rounded-control-compact border border-info-edge">
                  Depth = {circuitData.depthLive ? circuitData.depth : '—'} | {circuitData.twoQLive ? `${circuitData.twoQubitGates} CNOT` : 'CNOT —'}
                </span>
              </div>
            </div>

            {circuitViewMode === 'diagram' ? (
              !circuitData.hasCircuit ? (
                <div className="p-4 rounded-row border border-danger-edge bg-danger-wash text-label text-danger-ink">
                  No circuit in this campaign — nothing to render.
                </div>
              ) : (
                <div className="overflow-x-auto py-2"><CircuitDiagram qasm={circuitData.rawQasm} ariaLabel="OpenQASM circuit diagram" /></div>
              )
            ) : circuitViewMode === 'schematic' ? (
              !circuitData.hasCircuit ? (
                <div className="p-4 rounded-row border border-danger-edge bg-danger-wash text-label text-danger-ink">
                  No circuit in this campaign — nothing to render. Propose a circuit to populate this view.
                </div>
              ) : (
              <div className="space-y-4 overflow-x-auto py-2 scrollbar-thin relative">
                {circuitData.connections.length > 0 && (
                  <svg
                    aria-hidden="true"
                    className="pointer-events-none absolute inset-0 w-full h-full z-0"
                    preserveAspectRatio="none"
                  >
                    {circuitData.connections.map((conn, idx) => {
                      const xPct = ((conn.col + 0.5) / Math.max(1, circuitData.totalCols)) * 84 + 14;
                      const y1Pct = ((conn.fromQubit + 0.5) / Math.max(1, circuitData.numQubits)) * 100;
                      const y2Pct = ((conn.toQubit + 0.5) / Math.max(1, circuitData.numQubits)) * 100;
                      return (
                        <line
                          key={`conn-${idx}`}
                          x1={`${xPct}%`}
                          y1={`${y1Pct}%`}
                          x2={`${xPct}%`}
                          y2={`${y2Pct}%`}
                          stroke="var(--color-accent)"
                          strokeWidth="2"
                          strokeOpacity="0.65"
                        />
                      );
                    })}
                  </svg>
                )}
                {Array.from({ length: circuitData.numQubits }).map((_, qIdx) => {
                  return (
                    <div key={`wire-${qIdx}`} className="flex items-center space-x-3 min-w-[560px]">
                      <span className="text-label font-mono text-muted w-16 font-bold shrink-0">
                        q[{qIdx}] |0⟩
                      </span>
                      <div className="flex-1 h-0.5 bg-border-strong flex items-center justify-around relative px-4">
                        {Array.from({ length: circuitData.totalCols }).map((__, cIdx) => {
                          const gate = circuitData.gates.find((g) => g.qubit === qIdx && g.col === cIdx);
                          if (!gate) {
                            return <div key={`empty-${qIdx}-${cIdx}`} className="w-12 h-6" />;
                          }
                          if (gate.type === 'CX_CTRL') {
                            return (
                              <div
                                key={gate.id}
                                className="w-3.5 h-3.5 rounded-capsule bg-accent shadow-md ring-2 ring-border-strong z-10"
                                title={`CNOT Control to q[${gate.targetQubit}]`}
                              />
                            );
                          }
                          if (gate.type === 'CX_TGT') {
                            return (
                              <div
                                key={gate.id}
                                className="w-5 h-5 rounded-capsule border-2 border-accent-edge flex items-center justify-center text-[12px] font-bold text-accent-ink bg-surface z-10"
                                title={`CNOT Target from q[${gate.targetQubit}]`}
                              >
                                +
                              </div>
                            );
                          }
                          return (
                            <div
                              key={gate.id}
                              className={`px-2.5 py-1 rounded-row border text-[12px] font-mono font-bold shadow-lg z-10 ${gate.color}`}
                            >
                              {gate.label}
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  );
                })}

                {(() => {
                  const gv = campaign?.quantum_factors?.gradient_variance;
                  const gvOk = typeof gv === 'number' && Number.isFinite(gv);
                  return (
                    <p className="text-label text-muted text-center font-sans pt-2">
                      {gvOk
                        ? `Gradient variance ${(gv as number).toExponential(2)} — barren-plateau status bound to measured variance.`
                        : 'Barren-plateau status unattested — no gradient variance measured.'}
                    </p>
                  );
                })()}
              </div>
              )
            ) : (
              <div className="space-y-3">
                {circuitData.hasCircuit ? (
                  <>
                    <div className="flex items-center justify-between text-label text-muted">
                      <span className="font-mono">OpenQASM 2.0 proposed circuit</span>
                      <button
                        onClick={() => {
                          navigator.clipboard.writeText(circuitData.rawQasm).catch(() => {});
                          setCopiedQasm(true);
                          setTimeout(() => setCopiedQasm(false), 2000);
                        }}
                        className="flex items-center space-x-1.5 px-2.5 py-1 rounded-control-compact bg-fill hover:bg-fill-hover text-label-secondary text-label transition-[color,background-color,border-color,box-shadow,opacity,transform,filter] border border-border"
                      >
                        {copiedQasm ? <Check className="w-3.5 h-3.5 text-success-ink" /> : <Copy className="w-3.5 h-3.5" />}
                        <span>{copiedQasm ? 'Copied' : 'Copy QASM'}</span>
                      </button>
                    </div>
                    <pre className="p-4 rounded-row bg-field border border-border text-label font-mono text-text overflow-x-auto max-h-64 leading-relaxed scrollbar-thin">
                      {circuitData.rawQasm}
                    </pre>
                  </>
                ) : (
                  <div className="p-4 rounded-row border border-danger-edge bg-danger-wash text-label text-danger-ink">
                    No circuit proposal is recorded for this campaign.
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Depth 3: Exact Molecular Integrals & Hamiltonian */}
      {canvasMode === 'workbench' && disclosureDepth === 3 && (
        <div className="relative z-10 flex-1 flex flex-col items-center justify-center my-6">
          <div className="w-full max-w-2xl bg-surface border border-border rounded-card p-6 space-y-4">
            <h3 className="text-body-strong font-semibold text-text">Full Configuration Interaction (FCI) Benchmark</h3>
            
            <div className="grid grid-cols-2 gap-4">
              <div className="p-4 rounded-row bg-card border border-border space-y-1">
                <span className="text-[12px] text-label-secondary uppercase tracking-wider font-semibold">Exact FCI Anchor</span>
                <div className="text-body-large font-mono font-bold text-success-ink">
                  {energyCalculated.anchorFci != null && Number.isFinite(energyCalculated.anchorFci) ? `${energyCalculated.anchorFci.toFixed(6)} Ha` : 'UNVERIFIED'}
                </div>
                <span className="text-label text-muted font-sans">{energyCalculated.anchorComputed && energyCalculated.anchorFci != null ? 'PySCF-computed anchor' : 'No anchor computed — bridge unavailable'}</span>
              </div>

              <div className="p-4 rounded-row bg-card border border-border space-y-1">
                <span className="text-[12px] text-label-secondary uppercase tracking-wider font-semibold">Classical Hartree-Fock</span>
                <div className="text-body-large font-mono font-bold text-text">
                  {energyCalculated.rhf != null && Number.isFinite(energyCalculated.rhf) ? `${energyCalculated.rhf.toFixed(6)} Ha` : 'UNVERIFIED (no RHF baseline)'}
                </div>
                <span className="text-label text-muted font-sans">Mean-field baseline{energyCalculated.rhf == null ? ' — not measured' : ''}</span>
              </div>
            </div>

            <div className="p-4 rounded-row bg-field border border-border space-y-2">
              <span className="text-label font-semibold text-text">Second-Quantized Hamiltonian Mapping</span>
              <p className="text-[12px] font-code text-faint">Coefficient provenance</p>
              <p className="text-label font-mono text-info-ink leading-relaxed whitespace-normal break-words">
                {hamiltonianString}
              </p>
            </div>
          </div>
        </div>
      )}

      {/* Bottom Energy Readout Footer */}
      {canvasMode === 'workbench' && (
        <div className="relative z-10 flex flex-wrap items-center justify-between gap-4 pt-4 border-t border-border text-caption font-mono text-muted">
          <span>Active view: {disclosureDepth === 1 ? '1. Physical System' : disclosureDepth === 2 ? '2. Quantum Circuit' : '3. Exact Integrals'}</span>
          <span>Bond R = {fmtFixed(bondDistance, 4)} Å</span>
        </div>
      )}
      {disclosureDepth === 1 && Array.isArray(campaign?.pes_points) && campaign.pes_points.length > 0 && (() => {
        const points = [...campaign.pes_points].filter((p) => Number.isFinite(p.bond_distance) && Number.isFinite(p.energy)).sort((a, b) => a.bond_distance - b.bond_distance);
        if (points.length === 0) return null;
        const rs = points.map((p) => p.bond_distance);
        const es = points.map((p) => p.energy + (p.fci_exact_energy - p.energy));
        const rMin = Math.min(...rs), rMax = Math.max(...rs);
        const eMin = Math.min(...es), eMax = Math.max(...es);
        const sx = (r: number) => 10 + ((r - rMin) / Math.max(1e-9, rMax - rMin)) * 180;
        const sy = (e: number) => 55 - ((e - eMin) / Math.max(1e-9, eMax - eMin)) * 45;
        return (
          <div className="relative z-10 mt-3 rounded-card border border-border bg-surface p-2" aria-label="Measured PES overlay">
            <div className="text-caption font-semibold text-text">Measured PES points ({points.length})</div>
            <svg viewBox="0 0 200 60" width="100%" height="80" role="img" aria-label="Measured PES points with uncertainty">
              <polyline fill="none" stroke="currentColor" strokeOpacity={0.5} points={points.map((p) => `${sx(p.bond_distance)},${sy(p.energy)}`).join(' ')} />
              {points.map((p) => {
                const half = Math.max(0, p.uncertainty_mha) / 1000;
                const y = sy(p.energy);
                const y1 = sy(p.energy + half);
                const y2 = sy(p.energy - half);
                return (
                  <g key={`${p.bond_distance}-${p.energy}`}>
                    <line x1={sx(p.bond_distance)} y1={y1} x2={sx(p.bond_distance)} y2={y2} stroke="currentColor" strokeOpacity={0.5} />
                    <circle cx={sx(p.bond_distance)} cy={y} r={2.5} fill="currentColor" opacity={p.chemical_accuracy ? 1 : 0.6} />
                  </g>
                );
              })}
            </svg>
          </div>
        );
      })()}
    </div>
  );
}
