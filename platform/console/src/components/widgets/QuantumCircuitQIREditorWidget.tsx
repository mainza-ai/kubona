'use client';

import React, { useState } from 'react';
import { Cpu, Copy, Check } from 'lucide-react';
import { Button } from '@/components/ui/Button';
import { ProvenanceBadge } from '@/components/common/ProvenanceBadge';

interface QuantumCircuitQIREditorWidgetProps {
  qubits?: number;
  circuitDepth?: number;
  tCount?: number;
  tDepth?: number;
  /** OpenQASM recorded with the job (ansatz_qasm / circuit_qasm / qasm). */
  qasm?: string;
  /** QIR, only when a backend actually serves it. */
  qirCode?: string;
  jobId?: string;
  backend?: string;
  jobType?: string;
  /** Set when a recorded circuit exceeded the inline 60 KB display cap. */
  oversizedCircuit?: { jobId: string; byteLength: number } | null;
  onOpenResults?: () => void;
}

function countQirTInstructions(qir: string): number {
  const matches = qir.match(/__quantum__qis__t__body/g);
  return matches ? matches.length : 0;
}

function countQasmTGates(qasm: string): number {
  // Count gate statements, not identifiers: `t q[0];`, `tdg q[2];`,
  // including inline `h q[0]; t q[0];` forms.
  let count = 0;
  for (const statement of qasm.split(';')) {
    const head = statement.replace(/\/\/.*$/gm, '').trim().split(/\s+/)[0];
    if (head === 't' || head === 'tdg') count += 1;
  }
  return count;
}

/**
 * Recorded circuit receipt. The widget renders the circuit text a completed
 * job actually recorded and labels its real dialect: OpenQASM is a compiled
 * ansatz, not a post-QIR artifact. Without a recorded source there is no
 * circuit body to show — no schematic is substituted.
 */
export function QuantumCircuitQIREditorWidget({
  qubits,
  circuitDepth,
  tCount,
  tDepth,
  qasm,
  qirCode,
  jobId,
  backend,
  jobType,
  oversizedCircuit,
  onOpenResults,
}: QuantumCircuitQIREditorWidgetProps) {
  const [copied, setCopied] = useState(false);
  const qir = typeof qirCode === 'string' && qirCode.trim() !== '' ? qirCode : '';
  const qasmSource = typeof qasm === 'string' && qasm.trim() !== '' ? qasm : '';
  const source = qir || qasmSource;
  const language = qir ? 'qir' as const : 'qasm' as const;
  const hasSource = source !== '';
  const displayQubits = typeof qubits === 'number' && Number.isFinite(qubits) ? qubits : null;
  const displayDepth = typeof circuitDepth === 'number' && Number.isFinite(circuitDepth) ? circuitDepth : null;
  const displayTCount = typeof tCount === 'number' && Number.isFinite(tCount)
    ? tCount
    : (hasSource ? (language === 'qir' ? countQirTInstructions(source) : countQasmTGates(source)) : null);
  const displayTDepth = typeof tDepth === 'number' && Number.isFinite(tDepth) ? tDepth : null;
  const title = language === 'qir' ? 'Post-QIR Quantum Circuit' : 'Compiled Quantum Circuit (OpenQASM)';

  const copySource = () => {
    if (!hasSource) return;
    navigator.clipboard.writeText(source).catch(() => {});
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  };

  return (
    <div data-provenance={hasSource ? 'recorded' : undefined} className="rounded-card border border-border bg-surface p-5 text-text space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
        <div className="flex items-center gap-3">
          <div className="p-2 rounded-row bg-info-wash border border-info-edge text-info-ink">
            <Cpu className="w-5 h-5" />
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-body-strong font-semibold text-text">{title}</h3>
              {hasSource && (
                <ProvenanceBadge
                  kind="recorded"
                  detail={language === 'qir'
                    ? 'Circuit recorded by the backend compiler.'
                    : 'Circuit recorded with a completed job; not a post-QIR artifact.'}
                />
              )}
            </div>
            <p className="text-label text-muted">
              {hasSource
                ? `${displayQubits != null ? displayQubits : '—'} Qubits • Depth ${displayDepth != null ? displayDepth : '—'}${jobId ? ` • job ${jobId.slice(0, 8)}` : ''}${jobType ? ` • ${jobType}` : ''}${backend ? ` • ${backend}` : ''}`
                : `Proposal: ${displayQubits != null ? displayQubits : '—'} Qubits • Depth ${displayDepth != null ? displayDepth : '—'}`}
            </p>
          </div>
        </div>
      </div>

      {!hasSource ? (
        <div className="rounded-row border border-border bg-card p-5 text-center space-y-1.5">
          {oversizedCircuit ? (
            <>
              <p className="text-label font-medium text-warning-ink">
                Recorded circuit exceeds inline 60 KB cap ({Math.round(oversizedCircuit.byteLength / 1024)} KB · job {oversizedCircuit.jobId.slice(0, 8)}).
              </p>
              <p className="text-caption text-muted">
                Kubona never truncates a recorded circuit silently. Download the full artifact from Results Studio.
              </p>
            </>
          ) : (
            <>
              <p className="text-label font-medium text-text">No compiled circuit is recorded for this campaign.</p>
              <p className="text-caption text-muted">
                A circuit appears after a completed job records OpenQASM (or a backend returns QIR);
                no schematic circuit is substituted.
              </p>
            </>
          )}
          {onOpenResults && (
            <Button size="compact" variant="secondary" onClick={onOpenResults}>Open Results Studio</Button>
          )}
        </div>
      ) : (
        <>
          <div className="grid grid-cols-4 gap-3 text-label">
            <div className="p-2.5 rounded-row bg-card border border-border">
              <span className="text-muted block text-caption">T-Count</span>
              <span data-metric className="font-mono text-body-large font-semibold text-warning-ink">{displayTCount ?? '—'}</span>
            </div>
            <div className="p-2.5 rounded-row bg-card border border-border">
              <span className="text-muted block text-caption">T-Depth</span>
              <span data-metric className="font-mono text-body-large font-semibold text-success-ink">{displayTDepth ?? '—'}</span>
            </div>
            <div className="p-2.5 rounded-row bg-card border border-border">
              <span className="text-muted block text-caption">Qubits</span>
              <span data-metric className="font-mono text-body-large font-semibold text-info-ink">{displayQubits ?? '—'}</span>
            </div>
            <div className="p-2.5 rounded-row bg-card border border-border">
              <span className="text-muted block text-caption">Depth</span>
              <span data-metric className="font-mono text-body-large font-semibold text-soft-lilac-ink">{displayDepth ?? '—'}</span>
            </div>
          </div>
          <div className="relative rounded-row border border-border bg-field p-4 font-mono text-label text-text overflow-x-auto h-64 scrollbar-thin">
            <button
              onClick={copySource}
              aria-label={copied ? 'Circuit copied to clipboard' : 'Copy circuit to clipboard'}
              className="absolute top-3 right-3 p-1.5 rounded-control-compact bg-fill hover:bg-fill-hover transition text-label-secondary focus-visible:ring-2 focus-visible:ring-accent focus-visible:outline-none"
            >
              {copied ? <Check className="w-4 h-4 text-success-ink" /> : <Copy className="w-4 h-4" />}
            </button>
            <pre className="text-info-ink leading-relaxed">{source}</pre>
          </div>
          <p className="text-caption font-code text-muted">
            {language === 'qir' ? 'QIR' : 'OpenQASM'} recorded with {jobType ?? 'job'} {jobId ? jobId.slice(0, 8) : ''}
            {backend ? ` on ${backend}` : ''}. T-count is derived from the recorded source; T-depth is shown only when recorded.
          </p>
        </>
      )}
    </div>
  );
}
