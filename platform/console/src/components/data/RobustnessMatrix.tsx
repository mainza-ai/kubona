'use client';

import React, { useId } from 'react';
import { ProvenanceBadge, type ProvenanceKind } from '@/components/common/ProvenanceBadge';
import { formatCI, formatLER } from '@/lib/format-science';

export interface RobustnessCell {
  runId: string;
  decoder: string;
  noiseModel: string;
  seedsCount: number;
  shots: number;
  ler: number;
  ciLow: number;
  ciHigh: number;
  provenance: ProvenanceKind;
}

export interface RobustnessMatrixProps {
  title?: string;
  cells: RobustnessCell[];
  onSelectRun?: (runId: string) => void;
}

/**
 * Multiverse robustness panel across decoder × noise_model × seeds (P5.1).
 * Follows semantic responsive-table markup (region, keyboard-scrollable wrapper,
 * sticky row/column headers, tabular-nums).
 */
export function RobustnessMatrix({
  title = 'Multiverse Robustness Matrix (Decoder × Noise Model × Seeds)',
  cells,
  onSelectRun,
}: RobustnessMatrixProps) {
  const captionId = useId();
  const decoders = Array.from(new Set(cells.map((c) => c.decoder))).sort();
  const noiseModels = Array.from(new Set(cells.map((c) => c.noiseModel))).sort();

  const bestRunId =
    cells
      .filter((c) => c.provenance === 'measured' || c.provenance === 'reproduced')
      .sort((a, b) => a.ciHigh - b.ciHigh || a.ler - b.ler)[0]?.runId ?? null;

  const hasContestedOrUnverified = cells.some(
    (c) => c.provenance === 'contested' || c.provenance === 'unverified',
  );
  const totalGridCells = decoders.length * noiseModels.length;
  const populatedKeys = new Set(cells.map((c) => `${c.decoder}::${c.noiseModel}`));
  const allCellsPopulated = totalGridCells > 0 && populatedKeys.size >= totalGridCells;
  const allMultiSeed = cells.length > 0 && cells.every((c) => c.seedsCount >= 2 || c.provenance === 'reproduced');
  const summaryProvenance: ProvenanceKind = hasContestedOrUnverified
    ? 'contested'
    : allCellsPopulated && allMultiSeed
      ? 'reproduced'
      : 'measured';

  if (cells.length === 0) {
    return (
      <div
        data-testid="robustness-matrix-empty"
        className="rounded-row border border-border bg-card p-3 text-caption text-muted"
      >
        No multi-decoder or multi-noise measurements recorded yet for robustness comparison.
      </div>
    );
  }

  return (
    <section data-testid="robustness-matrix" className="rounded-row border border-border bg-surface p-3 space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 id={captionId} className="text-label font-semibold text-text">
          {title}
        </h3>
        <div className="flex items-center gap-2">
          <span className="font-mono text-caption tabular-nums text-muted">
            {decoders.length} decoders × {noiseModels.length} noise models
          </span>
          <ProvenanceBadge kind={summaryProvenance} />
        </div>
      </div>

      <div
        tabIndex={0}
        role="region"
        aria-labelledby={captionId}
        className="overflow-x-auto max-w-full rounded-row border border-border"
      >
        <table className="w-full border-collapse text-left">
          <caption className="sr-only">{title}</caption>
          <thead className="sticky top-0 z-10 bg-card border-b border-border">
            <tr>
              <th scope="col" className="px-3 py-2 text-caption font-semibold text-muted">
                Decoder
              </th>
              {noiseModels.map((nm) => (
                <th key={nm} scope="col" className="px-3 py-2 font-mono text-caption font-semibold text-muted">
                  {nm}
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {decoders.map((dec) => (
              <tr key={dec}>
                <th
                  scope="row"
                  className="sticky left-0 bg-surface px-3 py-2 font-mono text-caption font-semibold text-text whitespace-nowrap"
                >
                  {dec}
                </th>
                {noiseModels.map((nm) => {
                  const cell = cells.find((c) => c.decoder === dec && c.noiseModel === nm);
                  if (!cell) {
                    return (
                      <td key={nm} className="px-3 py-2 font-mono text-caption text-muted">
                        — not run
                      </td>
                    );
                  }
                  const isBest = cell.runId === bestRunId;
                  return (
                    <td
                      key={nm}
                      data-best={isBest ? 'true' : undefined}
                      className={`px-3 py-2 align-top font-mono text-caption tabular-nums ${
                        isBest ? 'bg-success-wash/40' : ''
                      }`}
                    >
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center gap-1.5">
                          <span className="font-semibold text-text">{formatLER(cell.ler)}</span>
                          <ProvenanceBadge kind={cell.provenance} />
                        </div>
                        <span className="text-muted">{formatCI(cell.ciLow, cell.ciHigh)}</span>
                        <div className="flex items-center justify-between gap-2 text-muted">
                          <span>
                            {cell.seedsCount} seeds · {cell.shots} shots
                          </span>
                          {onSelectRun && (
                            <button
                              type="button"
                              onClick={() => onSelectRun(cell.runId)}
                              className="underline text-info-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-info-ink"
                            >
                              inspect
                            </button>
                          )}
                        </div>
                      </div>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
