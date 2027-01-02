'use client';

import React, { useState } from 'react';
import {
  Code2,
  Atom,
  Cpu,
  ShieldCheck,
  Radio,
  KeyRound,
  Sparkles,
  Activity,
  Download,
} from 'lucide-react';
import type { CampaignState } from '@/types';
import type { GalleryView } from '@/lib/shell-params';
import { useGalleryReceipts, signedReceiptCount } from '@/domain/gallery';
import { MeasuredOutputsList } from '@/components/MeasuredOutputs';
import { Button } from '@/components/ui/Button';
import { EmptyState } from '@/components/ui/EmptyState';

const LazyBloodLuaNotebook = React.lazy(() => import('@/components/chromosphere/BloodLuaNotebook'));
import {
  MeasuredClaimWidget,
  MolecularActiveSpaceWidget,
  QuantumCircuitQIREditorWidget,
  Lean4GoalTreeInspectorWidget,
  ShadowTomographyRadarWidget,
  EpistemicManifoldSurfaceWidget,
  CryptographicMandateCardWidget,
  QecReceiptWidget,
  MissionReceiptWidget,
  ConformalIntervalWidget,
  QemAblationWidget,
  type GateStatus,
} from '../widgets';

const VIEWS: Array<{ id: GalleryView; label: string; icon: React.ComponentType<{ className?: string }> }> = [
  { id: 'all', label: 'All', icon: Sparkles },
  { id: 'receipts', label: 'Claims & Receipts', icon: Activity },
  { id: 'molecule', label: 'Active Space', icon: Atom },
  { id: 'circuit', label: 'Circuit', icon: Cpu },
  { id: 'proofs', label: 'Formal Proofs', icon: ShieldCheck },
  { id: 'states', label: 'Quantum States', icon: Radio },
  { id: 'spend', label: 'Spend Gate', icon: KeyRound },
];

export interface GenerativeUIStudioProps {
  campaign?: CampaignState | null;
  tenantId?: string;
  /** Controlled gallery view (URL-addressable); falls back to local state. */
  view?: GalleryView;
  onViewChange?: (view: GalleryView) => void;
  gateStatus?: GateStatus;
  onOpenObservatory?: () => void;
  onOpenResults?: () => void;
  onOpenQec?: () => void;
  onOpenTribunal?: () => void;
  onOpenManifold?: () => void;
  onLaunchExperiment?: () => void;
  onReviewAtGate?: () => void;
}

/**
 * Preview Gallery — the scientific widget catalog.
 *
 * Every card either renders the evidence the ledger holds (measured claim,
 * per-job rows, QEC runs, recorded circuit, comparator receipts) or an honest
 * empty state with the action that would produce the data. Nothing is
 * synthesized, and the spend card never signs here: authorization belongs to
 * the Action Gate.
 */
export function GenerativeUIStudio({
  campaign,
  tenantId,
  view: viewProp,
  onViewChange,
  gateStatus,
  onOpenObservatory,
  onOpenResults,
  onOpenQec,
  onOpenTribunal,
  onOpenManifold,
  onLaunchExperiment,
  onReviewAtGate,
}: GenerativeUIStudioProps) {
  const [localView, setLocalView] = useState<GalleryView>('all');
  const view = viewProp ?? localView;
  const setView = (next: GalleryView) => {
    if (onViewChange) onViewChange(next);
    else setLocalView(next);
  };

  const receipts = useGalleryReceipts(campaign?.session_id ?? null);
  const signed = signedReceiptCount(campaign);
  const qf = campaign?.quantum_factors;
  const epistemics = (campaign?.epistemics ?? {}) as unknown as Record<string, unknown>;

  const showAll = view === 'all';
  const counts = [
    `${receipts.measuredRows.length} measured`,
    `${signed} signed`,
    `${receipts.qecRuns.length} QEC`,
    `${receipts.formal.length} formal`,
  ].join(' · ');

  const exportGalleryJson = () => {
    if (!campaign) return;
    const payload = {
      schema_version: 1,
      exported_at: new Date().toISOString(),
      session_id: campaign.session_id,
      target_system: campaign.target_system,
      measured_rows: receipts.measuredRows,
      qec_runs: receipts.qecRuns,
      formal_verifications: receipts.formal,
      missions: receipts.missions,
      conformal_intervals: receipts.conformalIntervals,
      qem_ablations: receipts.qemAblations,
    };
    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `kubona-gallery-${campaign.session_id.slice(0, 8)}.json`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  return (
    <div className="space-y-4">
      <div className="rounded-sheet bg-page border border-border p-4 md:p-5 space-y-3">
        <div className="flex flex-col xl:flex-row xl:items-start xl:justify-between gap-3">
          <div className="space-y-1 min-w-0">
            <h2 className="text-title-large font-bold text-text tracking-tight flex items-center gap-2">
              <Code2 className="w-6 h-6 text-soft-lilac-ink" />
              <span>Preview Gallery</span>
            </h2>
            <p className="text-label text-muted max-w-2xl">
              Proposal- and ledger-backed scientific widgets. An empty card means the ledger holds
              no such record — nothing is synthesized.
            </p>
            <div className="flex flex-wrap items-center gap-1.5">
              {campaign ? (
                <>
                  <span className="rounded-capsule border border-border bg-fill px-2 py-0.5 font-mono text-caption text-label-secondary">
                    {counts}
                  </span>
                  <Button size="compact" variant="ghost" onClick={exportGalleryJson} title="Export gallery receipt snapshot as JSON">
                    <Download className="w-3.5 h-3.5" />
                    <span>Export JSON</span>
                  </Button>
                  {receipts.loading && <span className="text-caption font-code text-muted">reading receipts…</span>}
                </>
              ) : (
                <span className="text-caption font-code text-muted">No campaign selected.</span>
              )}
            </div>
          </div>

          <div
            role="group"
            aria-label="Gallery view"
            className="flex items-center gap-1 max-w-full shrink-0 overflow-x-auto scrollbar-none xl:flex-wrap xl:overflow-visible"
          >
            {VIEWS.map(({ id, label, icon: Icon }) => (
              <Button
                key={id}
                size="compact"
                variant={view === id ? 'primary' : 'ghost'}
                aria-pressed={view === id}
                data-testid={`gallery-view-${id}`}
                onClick={() => setView(id)}
                className="shrink-0"
              >
                <Icon className="w-3.5 h-3.5" />
                <span>{label}</span>
              </Button>
            ))}
          </div>
        </div>
      </div>

      {receipts.error && (
        <div role="alert" className="rounded-row border border-danger-edge bg-danger-wash px-3 py-2 text-label text-danger-ink">
          Gallery receipt read failed: {receipts.error}
        </div>
      )}

      {!campaign ? (
        <div className="rounded-sheet border border-border bg-page p-6">
          <EmptyState title="No campaign is selected.">
            The gallery reads the selected campaign&apos;s ledger receipts. Choose a campaign, then
            measured claims and recorded widgets appear here; nothing is synthesized for an idle view.
          </EmptyState>
        </div>
      ) : (
        <div className="space-y-4">
          {(showAll || view === 'receipts') && (
            <MeasuredClaimWidget
              campaign={campaign}
              onOpenResults={onOpenResults}
              onLaunchExperiment={onLaunchExperiment}
            />
          )}

          {(showAll || view === 'receipts') && (
            <MeasuredOutputsList
              rows={receipts.measuredRows}
              sessionId={campaign.session_id}
              title="Measured receipts"
              description="Latest completed job per type, joined from the session ledger — what ran, not what was planned."
              onOpenResults={onOpenResults}
            />
          )}

          {(showAll || view === 'receipts') && (
            <QecReceiptWidget runs={receipts.qecRuns} onOpenQec={onOpenQec} />
          )}

          {(showAll || view === 'receipts') && (
            <MissionReceiptWidget missions={receipts.missions} />
          )}

          {(showAll || view === 'receipts') && (
            <div className="grid grid-cols-1 xl:grid-cols-2 gap-4 items-start">
              <ConformalIntervalWidget intervals={receipts.conformalIntervals} />
              <QemAblationWidget ablations={receipts.qemAblations} />
            </div>
          )}

          {(showAll || view === 'molecule') && (
            <MolecularActiveSpaceWidget
              moleculeName={qf?.target_molecule || campaign.target_system || undefined}
              numElectrons={qf?.active_electrons}
              numOrbitals={qf?.active_orbitals}
              onOpenObservatory={onOpenObservatory}
              onLaunchExperiment={onLaunchExperiment}
            />
          )}

          {(showAll || view === 'circuit') && (
            <QuantumCircuitQIREditorWidget
              qubits={receipts.circuit ? (receipts.circuit.qubits ?? undefined) : qf?.qubit_count}
              circuitDepth={receipts.circuit ? (receipts.circuit.depth ?? undefined) : qf?.circuit_depth}
              qasm={receipts.circuit?.language === 'qasm' ? receipts.circuit.source : undefined}
              qirCode={receipts.circuit?.language === 'qir' ? receipts.circuit.source : undefined}
              jobId={receipts.circuit?.jobId}
              jobType={receipts.circuit?.jobType}
              backend={receipts.circuit?.backend ?? undefined}
              oversizedCircuit={receipts.oversizedCircuit}
              onOpenResults={onOpenResults}
            />
          )}

          {(showAll || view === 'proofs') && (
            <Lean4GoalTreeInspectorWidget
              receipts={receipts.formal}
              onOpenTribunal={onOpenTribunal}
            />
          )}

          {view === 'states' && (
            <div className="grid grid-cols-1 xl:grid-cols-2 gap-4 items-start">
              <ShadowTomographyRadarWidget
                numQubits={qf?.qubit_count}
                onOpenExperimentLab={onLaunchExperiment}
              />
              <EpistemicManifoldSurfaceWidget
                currentCurvatureScalar={typeof epistemics.curvature_scalar === 'number' ? epistemics.curvature_scalar as number : undefined}
                fisherInfoNorm={typeof epistemics.fisher_info_norm === 'number' ? epistemics.fisher_info_norm as number : undefined}
                entropyReduction={typeof epistemics.entropy_reduction === 'number' ? epistemics.entropy_reduction as number : undefined}
                onOpenManifold={onOpenManifold}
              />
            </div>
          )}
          {view === 'states' && (
            <div className="flex justify-end">
              <Button
                size="compact"
                variant="ghost"
                onClick={() => {
                  const epi = epistemics;
                  const rows = [
                    ['curvature_scalar', epi.curvature_scalar],
                    ['fisher_info_norm', epi.fisher_info_norm],
                    ['entropy_reduction', epi.entropy_reduction],
                  ];
                  const csv = 'metric,value\n' + rows.map(([k, v]) => `${k},${typeof v === 'number' && Number.isFinite(v) ? v : ''}`).join('\n');
                  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
                  const url = URL.createObjectURL(blob);
                  const link = document.createElement('a');
                  link.href = url;
                  link.download = `kubona-states-${campaign?.session_id?.slice(0, 8) ?? 'session'}.csv`;
                  link.click();
                  setTimeout(() => URL.revokeObjectURL(url), 1000);
                }}
              >
                <Download className="w-3.5 h-3.5" />
                <span>Download states CSV</span>
              </Button>
            </div>
          )}
          {(showAll || view === 'spend') && (
            <CryptographicMandateCardWidget
              actionDescription={campaign.research_goal || (campaign.target_system ? `Execute VQE on ${campaign.target_system}` : undefined)}
              estimatedCostUsd={typeof qf?.estimated_spend_usd === 'number' ? qf.estimated_spend_usd : undefined}
              targetBackend={qf?.recommended_backend || 'local_simulator'}
              tenantId={tenantId}
              sessionId={campaign.session_id}
              programQasm={qf?.qasm ?? undefined}
              gateStatus={gateStatus ?? (signed > 0 ? 'authorized' : 'pending')}
              onReviewAtGate={onReviewAtGate}
            />
          )}
          {(showAll || view === 'proofs' || view === 'molecule') && (
            <React.Suspense fallback={<div className="text-caption text-muted">Loading Blood Lua + TeX cell…</div>}>
              <LazyBloodLuaNotebook
                fciHa={campaign.classical_anchor?.fci_exact_energy ?? 0}
                rhfHa={campaign.classical_anchor?.rhf_mean_field_energy ?? 0}
              />
            </React.Suspense>
          )}
        </div>
      )}
    </div>
  );
}
