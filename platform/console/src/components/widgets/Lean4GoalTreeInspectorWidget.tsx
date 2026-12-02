'use client';

import React, { useState } from 'react';
import { ShieldCheck, GitBranch, Terminal, FileCheck2 } from 'lucide-react';
import { Badge } from '@/components/ui/Badge';
import { Button } from '@/components/ui/Button';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';
import type { FormalVerificationEntry } from '@/lib/api';

export interface Lean4ProofStep {
  step: number;
  tactic: string;
  state: string;
  note: string;
}

interface Lean4GoalTreeInspectorWidgetProps {
  theoremName?: string;
  theoremSignature?: string;
  astHash?: string;
  proofSteps?: Lean4ProofStep[];
  axioms?: string[];
  sorryAx?: number;
  /** Comparator receipts from /formal-verifications (no tactic trace served). */
  receipts?: FormalVerificationEntry[];
  onOpenTribunal?: () => void;
}

function verdictTone(verdict: string | undefined): 'success' | 'warning' | 'danger' | 'neutral' {
  const value = (verdict ?? '').toLowerCase();
  if (/proven|verified|accepted|pass/.test(value)) return 'success';
  if (/fail|reject|error/.test(value)) return 'danger';
  if (value) return 'warning';
  return 'neutral';
}

export function Lean4GoalTreeInspectorWidget({
  theoremName,
  theoremSignature,
  astHash,
  proofSteps: suppliedSteps,
  axioms,
  sorryAx,
  receipts = [],
  onOpenTribunal,
}: Lean4GoalTreeInspectorWidgetProps) {
  const [selectedTacticIndex, setSelectedTacticIndex] = useState(0);
  const [selectedReceiptIndex, setSelectedReceiptIndex] = useState(0);
  const hasTrace = theoremName != null && theoremSignature != null && astHash != null
    && Array.isArray(suppliedSteps) && suppliedSteps.length > 0;

  if (hasTrace) {
    const proofSteps = suppliedSteps ?? [];
    return (
      <div data-provenance="measured" className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex items-center gap-3">
            <div className="p-2 rounded-row bg-success-wash border border-success-edge text-success-ink">
              <ShieldCheck className="w-5 h-5" />
            </div>
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-body-strong font-semibold text-text">Lean 4 Goal Tree Inspector</h3>
                <ProvenanceBadge kind="measured" detail="Comparator proof receipt." />
              </div>
              <p className="text-label text-muted">{theoremName} • Comparator kernel</p>
            </div>
          </div>
          {typeof sorryAx === 'number' && (
            <Badge tone={sorryAx === 0 ? 'success' : 'warning'}>
              {sorryAx === 0 ? '0 sorryAx' : `${sorryAx} sorryAx`}
            </Badge>
          )}
        </div>

        <div className="p-3 rounded-row bg-field border border-border font-mono text-label text-success-ink flex flex-wrap justify-between items-center gap-2">
          <code>{theoremSignature}</code>
          <span className="text-caption text-muted font-mono">{astHash}</span>
        </div>

        {axioms && axioms.length > 0 && (
          <p className="text-caption font-code text-muted">axioms: {axioms.join(', ')}</p>
        )}

        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div className="p-3 rounded-row bg-card border border-border space-y-2">
            <span className="text-label font-semibold text-label-secondary block mb-2 flex items-center gap-1.5">
              <GitBranch className="w-3.5 h-3.5 text-success-ink" />
              <span>Interactive proof steps</span>
            </span>
            {proofSteps.map((step, idx) => {
              const isSelected = selectedTacticIndex === idx;
              return (
                <button
                  key={step.step}
                  type="button"
                  onClick={() => setSelectedTacticIndex(idx)}
                  aria-pressed={isSelected}
                  aria-label={`Select tactic step ${step.step}`}
                  className={`w-full text-left p-2.5 rounded-control-compact border text-label transition focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none ${
                    isSelected
                      ? 'bg-success-wash border-success-edge text-success-ink'
                      : 'border-border bg-tile text-label-secondary hover:bg-fill-hover'
                  }`}
                >
                  <div className="flex justify-between items-center font-mono">
                    <span className="text-faint">Step {step.step}</span>
                    <span className="text-success-ink font-bold">{step.tactic}</span>
                  </div>
                  <p className="text-caption text-muted mt-1">{step.note}</p>
                </button>
              );
            })}
          </div>

          <div className="p-3 rounded-row bg-field border border-border flex flex-col justify-between font-mono text-label">
            <div>
              <div className="flex items-center gap-1.5 text-muted pb-2 border-b border-border mb-2">
                <Terminal className="w-3.5 h-3.5 text-success-ink" />
                <span>Lean 4 tactic state</span>
              </div>
              <pre className="text-success-ink whitespace-pre-wrap leading-relaxed">
                {(proofSteps[Math.min(selectedTacticIndex, proofSteps.length - 1)] ?? proofSteps[0])?.state ?? ''}
              </pre>
            </div>
            <div className="mt-4 pt-2 border-t border-border text-caption text-muted">
              {axioms && axioms.length > 0 ? `axioms: ${axioms.join(', ')}` : 'axioms not recorded'}
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (receipts.length > 0) {
    const safeIdx = Math.min(selectedReceiptIndex, receipts.length - 1);
    const latest = receipts[safeIdx] ?? receipts[0];
    const verified = verdictTone(latest.verdict) === 'success';
    const names = latest.theorem_names ?? [];
    return (
      <div data-provenance={verified ? 'measured' : 'recorded'} className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
          <div className="flex items-center gap-3">
            <div className="p-2 rounded-row bg-success-wash border border-success-edge text-success-ink">
              <FileCheck2 className="w-5 h-5" />
            </div>
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-body-strong font-semibold text-text">Formal verification receipts</h3>
                <ProvenanceBadge
                  kind={verified ? 'measured' : 'recorded'}
                  detail="Comparator receipt recorded in the ledger."
                />
              </div>
              <p className="text-label text-muted">
                {receipts.length} receipt{receipts.length === 1 ? '' : 's'} • {latest.timestamp ?? 'undated'}
                {latest.toolchain ? ` • ${latest.toolchain}` : ''}
              </p>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {typeof latest.sorry_ax === 'number' && (
              <Badge tone={latest.sorry_ax === 0 ? 'success' : 'warning'}>
                {latest.sorry_ax === 0 ? '0 sorryAx' : `${latest.sorry_ax} sorryAx`}
              </Badge>
            )}
            {typeof latest.kernel_isolated === 'boolean' && (
              <Badge tone={latest.kernel_isolated ? 'success' : 'warning'}>
                {latest.kernel_isolated ? 'kernel isolated' : 'unisolated kernel'}
              </Badge>
            )}
            <Badge tone={verdictTone(latest.verdict)}>{latest.verdict ?? 'verdict not recorded'}</Badge>
          </div>
        </div>

        {receipts.length > 1 && (
          <div className="flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Formal verification receipts">
            {receipts.map((rec, idx) => (
              <Button
                key={rec.event_id ?? rec.proof_hash ?? idx}
                size="compact"
                variant={idx === safeIdx ? 'primary' : 'ghost'}
                onClick={() => setSelectedReceiptIndex(idx)}
              >
                {rec.challenge || (rec.theorem_names?.[0]) || `Receipt #${rec.event_id ?? idx + 1}`}
              </Button>
            ))}
          </div>
        )}

        <div className="flex flex-wrap gap-1.5">
          {names.length > 0 ? names.map((name) => (
            <span key={name} className="px-2 py-0.5 rounded-capsule border border-border bg-fill font-mono text-caption text-text">
              {name}
            </span>
          )) : (
            <span className="text-caption font-code text-muted">theorem name not recorded</span>
          )}
        </div>

        <dl className="grid grid-cols-1 md:grid-cols-3 gap-3 text-label">
          <div className="p-2.5 rounded-row bg-card border border-border">
            <dt className="text-muted text-caption">Proof hash</dt>
            <dd data-metric className="font-mono text-caption text-success-ink break-all">
              {latest.proof_hash ?? 'not recorded'}
            </dd>
          </div>
          <div className="p-2.5 rounded-row bg-card border border-border">
            <dt className="text-muted text-caption">Axioms used</dt>
            <dd data-metric className="font-mono text-caption text-text break-words">
              {latest.axioms_used && latest.axioms_used.length > 0 ? latest.axioms_used.join(', ') : 'not recorded'}
            </dd>
          </div>
          <div className="p-2.5 rounded-row bg-card border border-border">
            <dt className="text-muted text-caption">Ledger event</dt>
            <dd data-metric className="font-mono text-caption text-info-ink">
              {latest.event_id != null ? `#${latest.event_id}` : 'not recorded'}
            </dd>
          </div>
        </dl>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-3">
          <span className="text-caption text-muted">
            A tactic trace is not served; the receipt is shown without a goal-state ladder.
          </span>
          {onOpenTribunal && (
            <Button size="compact" variant="secondary" onClick={onOpenTribunal}>Open Tribunal</Button>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="rounded-card border border-border bg-surface p-5 text-text space-y-3">
      <div className="flex items-center gap-3">
        <div className="p-2 rounded-row bg-success-wash border border-success-edge text-success-ink">
          <ShieldCheck className="w-5 h-5" />
        </div>
        <div>
          <h3 className="text-body-strong font-semibold text-text">Lean 4 Goal Tree Inspector</h3>
          <p className="text-label text-muted">No comparator receipt — nothing verified</p>
        </div>
      </div>
      <p className="text-caption font-code text-muted">
        No theorem, tactics, or AST hash bound. Run a comparator verification to produce a receipt;
        until then no goal state, tactics, or curvature claim is shown.
      </p>
      <div className="flex flex-wrap gap-2">
        {onOpenTribunal && (
          <Button size="compact" variant="secondary" onClick={onOpenTribunal}>
            Run a comparator verification
          </Button>
        )}
      </div>
    </div>
  );
}
