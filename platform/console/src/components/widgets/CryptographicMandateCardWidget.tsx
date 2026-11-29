'use client';

import React, { useState } from 'react';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { KeyRound, CheckCircle2, XCircle, ArrowDownCircle, ShieldAlert } from 'lucide-react';
import { isMeteredBackend } from '@/lib/approvalPacket';
import { authorizeSpend } from '@/lib/authorizeSpend';

export type GateStatus = 'pending' | 'authorized' | 'denied' | 'downgraded';

interface CryptographicMandateCardWidgetProps {
  actionDescription?: string;
  estimatedCostUsd?: number;
  targetBackend?: string;
  // J4: lab tenant the mandate authorizes against. Absent means authorization
  // refuses (no default attribution).
  tenantId?: string;
  // The exact session + program a mandate binds. Without both, authorization
  // stays disabled and the missing binding is named on the card.
  sessionId?: string;
  programQasm?: string;
  /**
   * Signing callers only (manual Quantum Dispatch). When supplied, the card
   * mints and verifies the mandate in place and reports the JSON upward.
   * Omit it for read-only surfaces: the Preview Gallery omits it so the
   * single high-stakes friction point stays the Action Gate.
   */
  onAuthorize?: (mandateJson: string) => void;
  onDowngrade?: () => void;
  onAbort?: () => void;
  /** Read-only callers report the recorded gate decision and route to it. */
  gateStatus?: GateStatus;
  onReviewAtGate?: () => void;
}

/**
 * Spend proposal card with two modes.
 *
 * - **Signing** (`onAuthorize` supplied): the manual Quantum Dispatch path,
 *   which prices an explicit operator request and mints the mandate in place.
 * - **Read-only** (no `onAuthorize`): the Preview Gallery path. It never
 *   signs; it states the proposal, names any missing binding, reports the
 *   Action-Gate decision, and routes the operator to the gate.
 *
 * A simulator (L1, $0.00) dispatch needs no mandate in either mode.
 */
export function CryptographicMandateCardWidget({
  actionDescription,
  estimatedCostUsd,
  targetBackend,
  tenantId,
  sessionId,
  programQasm,
  onAuthorize,
  onDowngrade,
  onAbort,
  gateStatus = 'pending',
  onReviewAtGate,
}: CryptographicMandateCardWidgetProps) {
  const [isSigning, setIsSigning] = useState(false);
  const [signedToken, setSignedToken] = useState<string | null>(null);
  const [verifiedLocal, setVerifiedLocal] = useState<boolean | null>(null);
  const [signError, setSignError] = useState<string | null>(null);

  const hasProposal = actionDescription != null && estimatedCostUsd != null && targetBackend != null;
  const costFinite = typeof estimatedCostUsd === 'number' && Number.isFinite(estimatedCostUsd);
  const priced = costFinite && (estimatedCostUsd as number) > 0;
  const metered = isMeteredBackend(targetBackend);
  const programBound = typeof programQasm === 'string' && programQasm.trim() !== '';
  const tenantBound = typeof tenantId === 'string' && tenantId.trim() !== '';
  const sessionBound = typeof sessionId === 'string' && sessionId.trim() !== '';
  const signingMode = typeof onAuthorize === 'function';
  // A manual dispatch signs whenever a positive price is recorded (defense in
  // depth), while the read-only gallery routes only metered backends to the
  // Action Gate. A priced simulator estimate is contradictory and is named as
  // such rather than silently treated as either.
  const noMandate = !metered && !priced;

  const missing: string[] = [];
  if (!priced) missing.push(costFinite ? 'a positive cost estimate' : 'a cost estimate');
  if (!programBound) missing.push('a bound program (no QASM)');
  if (!tenantBound) missing.push('a bound lab tenant');
  if (!sessionBound) missing.push('a bound session');

  const handleSign = async () => {
    if (!hasProposal || !signingMode) return;
    const cost = estimatedCostUsd as number;
    setIsSigning(true);
    setSignError(null);
    setVerifiedLocal(null);
    try {
      const res = await authorizeSpend({ sessionId, tenantId, estimatedUsd: cost, programQasm });
      if (!res.ok) throw new Error(res.reason);
      const mandateJson = JSON.stringify(res.mandate);
      setVerifiedLocal(true);
      setSignedToken(mandateJson);
      onAuthorize?.(mandateJson);
    } catch (err) {
      setSignError(err instanceof Error ? err.message : String(err));
    } finally {
      setIsSigning(false);
    }
  };

  return (
    <div data-provenance={hasProposal ? 'proposed' : undefined} className="rounded-card border border-danger-edge bg-danger-wash p-5 text-text space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-danger-edge pb-3">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-row bg-soft-rose-wash border border-soft-rose-edge text-danger-ink">
            <KeyRound className="w-5 h-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-body-strong font-semibold text-danger-ink">
                {signingMode ? 'AP2 High-Friction Spend Mandate Card' : 'Spend mandate'}
              </h3>
              {hasProposal && <ProvenanceBadge kind="proposed" detail="Spend estimate and target are proposal fields." />}
            </div>
            <p className="text-label text-muted">
              {signingMode
                ? 'Autonomous action requiring cryptographic human authorization'
                : 'Metered hardware is authorized only at the Action Gate'}
            </p>
          </div>
        </div>
        <Badge tone={metered ? 'warning' : 'neutral'}>
          {metered ? 'Action Gate required' : 'Simulator · no mandate'}
        </Badge>
      </div>

      {!hasProposal ? (
        <p className="p-4 rounded-row bg-card border border-border text-label text-muted">
          No action proposed — nothing to authorize. This card {signingMode ? 'signs only explicit proposals' : 'reports the proposal and never signs'}.
        </p>
      ) : (
        <div className="p-4 rounded-row bg-card border border-danger-edge space-y-3 text-label">
          <div>
            <span className="text-muted block text-caption">Action request</span>
            <p className="font-semibold text-text text-body-strong mt-0.5">{actionDescription}</p>
          </div>
          <div className="grid grid-cols-2 gap-3 pt-2 border-t border-border">
            <div>
              <span className="text-muted block text-caption">Target QPU backend</span>
              <span className="font-mono text-info-ink">{targetBackend}</span>
            </div>
            <div>
              <span className="text-muted block text-caption">Estimated QPU spend</span>
              <span className="font-mono text-warning-ink text-body-strong font-bold">
                {costFinite ? `${(estimatedCostUsd as number).toFixed(2)} USD` : 'UNPRICED — authorization disabled'}
              </span>
            </div>
          </div>
        </div>
      )}

      {!hasProposal ? null : noMandate ? (
        <p className="p-3 rounded-row bg-info-wash border border-info-edge text-label text-info-ink">
          No mandate required: the local simulator is L1 and $0.00. Nothing is signed for a simulator dispatch.
        </p>
      ) : signingMode ? (
        signedToken ? (
          <div className="p-3 rounded-row bg-success-wash border border-success-edge flex items-center gap-2 text-label text-success-ink">
            <CheckCircle2 className="w-4 h-4 shrink-0" />
            <div className="truncate">
              <span className="font-bold">Authorized &amp; server-verified{verifiedLocal === false ? ' (UNVERIFIED)' : ''}: </span>
              <span className="font-mono text-caption text-success-ink">{signedToken}</span>
              <div className="text-caption font-code text-muted">canonical session+program mandate — verified before dispatch</div>
            </div>
          </div>
        ) : (
          <div className="space-y-2">
            {missing.length > 0 && (
              <p role="status" className="p-3 rounded-row bg-warning-wash border border-warning-edge text-label text-warning-ink flex items-start gap-2">
                <ShieldAlert className="w-4 h-4 shrink-0 mt-0.5" />
                <span>Authorization disabled until this proposal records {missing.join(', ')}.</span>
              </p>
            )}
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="compact"
                variant="primary"
                pending={isSigning}
                disabled={!priced || missing.length > 0}
                title={!priced ? 'Disabled: unpriced' : missing.length > 0 ? `Disabled: ${missing.join(', ')}` : undefined}
                onClick={() => void handleSign()}
              >
                <KeyRound className="w-3.5 h-3.5" />
                Authorize via Ed25519 Card
              </Button>
              {onDowngrade && (
                <Button size="compact" variant="secondary" onClick={onDowngrade}>
                  <ArrowDownCircle className="w-3.5 h-3.5 text-info-ink" />
                  Downgrade to simulator
                </Button>
              )}
              {onAbort && (
                <Button size="compact" variant="danger" onClick={onAbort}>
                  <XCircle className="w-3.5 h-3.5" />
                  Abort
                </Button>
              )}
            </div>
          </div>
        )
      ) : !metered ? (
        <p role="status" className="p-3 rounded-row bg-warning-wash border border-warning-edge text-label text-warning-ink">
          A simulator backend is priced at {(estimatedCostUsd as number).toFixed(2)} USD. Simulator dispatch is
          L1 and needs no mandate — verify the recorded estimate before dispatch.
        </p>
      ) : gateStatus === 'authorized' ? (
        <div className="p-3 rounded-row bg-success-wash border border-success-edge flex items-center gap-2 text-label text-success-ink">
          <CheckCircle2 className="w-4 h-4 shrink-0" />
          <span>Authorized at the Action Gate — the mandate was minted and server-verified there.</span>
        </div>
      ) : gateStatus === 'denied' ? (
        <div className="p-3 rounded-row bg-danger-wash border border-danger-edge flex items-center gap-2 text-label text-danger-ink">
          <XCircle className="w-4 h-4 shrink-0" />
          <span>Denied at the Action Gate — halted fail-closed, nothing dispatched.</span>
        </div>
      ) : gateStatus === 'downgraded' ? (
        <div className="p-3 rounded-row bg-info-wash border border-info-edge flex items-center gap-2 text-label text-info-ink">
          <ArrowDownCircle className="w-4 h-4 shrink-0" />
          <span>Downgraded to the local simulator — no mandate needed.</span>
        </div>
      ) : (
        <div className="space-y-2">
          {missing.length > 0 && (
            <p role="status" className="p-3 rounded-row bg-warning-wash border border-warning-edge text-label text-warning-ink flex items-start gap-2">
              <ShieldAlert className="w-4 h-4 shrink-0 mt-0.5" />
              <span>Authorization stays disabled until this proposal records {missing.join(', ')}.</span>
            </p>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="compact"
              variant="primary"
              disabled={missing.length > 0}
              title={missing.length > 0 ? `Disabled: ${missing.join(', ')}` : undefined}
              onClick={onReviewAtGate}
            >
              Review at Action Gate
            </Button>
            <span className="text-caption text-muted">Signing, denial, and downgrade happen only in the gate.</span>
          </div>
        </div>
      )}

      {signError && (
        <div role="alert" className="p-2.5 rounded-row bg-danger-wash border border-danger-edge text-danger-ink text-caption">
          Sign failed — nothing authorized, nothing dispatched ({signError.slice(0, 200)}).
        </div>
      )}
    </div>
  );
}
