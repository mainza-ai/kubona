'use client';

import React from 'react';
import { Compass } from 'lucide-react';
import { Button } from '@/components/ui/Button';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';

interface EpistemicManifoldSurfaceWidgetProps {
  currentCurvatureScalar?: number;
  fisherInfoNorm?: number;
  entropyReduction?: number;
  onOpenManifold?: () => void;
}

function finite(v: number | undefined): v is number {
  return typeof v === 'number' && Number.isFinite(v);
}

/**
 * Displays only recorded manifold geometry. There is no default curvature,
 * Fisher norm, entropy, or analytical-anchor badge: absent geometry reads as
 * absent until a backend computation supplies it.
 */
export function EpistemicManifoldSurfaceWidget({
  currentCurvatureScalar,
  fisherInfoNorm,
  entropyReduction,
  onOpenManifold,
}: EpistemicManifoldSurfaceWidgetProps) {
  const hasCurv = finite(currentCurvatureScalar);
  const hasFisher = finite(fisherInfoNorm);
  const hasEntropy = finite(entropyReduction);
  const hasGeometry = hasCurv || hasFisher || hasEntropy;

  return (
    <div data-provenance={hasGeometry ? 'measured' : undefined} className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
      <div className="flex items-center justify-between border-b border-border pb-3">
        <div className="flex items-center space-x-3">
          <div className="p-2 rounded-row bg-warning-wash border border-warning-edge text-warning-ink">
            <Compass className="w-5 h-5" />
          </div>
          <div>
            <div className="flex items-center gap-2">
              <h3 className="text-body-strong font-semibold text-text">Riemannian Epistemic Manifold Surface</h3>
              {hasGeometry && <ProvenanceBadge kind="measured" detail="Geometry supplied by the campaign computation." />}
            </div>
            <p className="text-label text-muted">Fisher-Rao information metric g_μν</p>
          </div>
        </div>
        {hasCurv && (
          <span className="px-2 py-0.5 rounded-capsule bg-warning-wash border border-warning-edge text-caption font-mono text-warning-ink">
            R = {currentCurvatureScalar.toFixed(3)}
          </span>
        )}
      </div>

      {!hasGeometry ? (
        <div className="rounded-row border border-border bg-card p-5 text-center space-y-1.5">
          <p className="text-label font-medium text-text">No epistemic manifold geometry is recorded for this campaign.</p>
          <p className="text-caption text-muted">
            Curvature, Fisher information, and expected entropy reduction appear only when a computation supplies them; no template values are shown.
          </p>
          {onOpenManifold && (
            <Button size="compact" variant="secondary" onClick={onOpenManifold}>
              Open the epistemic manifold
            </Button>
          )}
        </div>
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-3 gap-3 text-label">
          <div className="p-3 rounded-row bg-card border border-border space-y-1">
            <span className="text-muted text-caption">Fisher Information Norm ||g_μν||</span>
            <div data-metric className="font-mono text-subtitle font-bold text-warning-ink">{hasFisher ? fisherInfoNorm.toFixed(3) : '—'}</div>
            <p className="text-caption text-faint">Local parameter sensitivity</p>
          </div>
          <div className="p-3 rounded-row bg-card border border-border space-y-1">
            <span className="text-muted text-caption">Curvature Scalar R</span>
            <div data-metric className="font-mono text-subtitle font-bold text-danger-ink">{hasCurv ? currentCurvatureScalar.toFixed(3) : '—'}</div>
            <p className="text-caption text-faint">Recorded geometry only</p>
          </div>
          <div className="p-3 rounded-row bg-card border border-border space-y-1">
            <span className="text-muted text-caption">Expected Entropy Reduction</span>
            <div data-metric className="font-mono text-subtitle font-bold text-success-ink">{hasEntropy ? `ΔS = -${entropyReduction.toFixed(2)} nats` : '—'}</div>
            <p className="text-caption text-faint">Recorded geometry only</p>
          </div>
        </div>
      )}
    </div>
  );
}
