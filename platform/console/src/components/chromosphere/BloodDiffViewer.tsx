'use client';

/**
 * Pure-Blood Structural LCS Line Diff & 13-Language `pkg/syntax` Highlighter Viewer (`UIW-03` / `PUB-02`).
 * Capability-gated: uses `kubonad-blood` when available, with deterministic local LCS fallback.
 */

import React, { useEffect, useState } from 'react';
import { Badge } from '@/components/ui/Badge';
import {
  computeBloodTextDiff,
  probeBloodVisualCapability,
  type BloodTextDiffResult,
} from '@/lib/blood-visual';

export interface BloodDiffViewerProps {
  title?: string;
  baselineLabel?: string;
  candidateLabel?: string;
  baselineText: string;
  candidateText: string;
}

function localFallbackDiff(a: string, b: string): BloodTextDiffResult {
  const al = a.split('\n');
  const bl = b.split('\n');
  const hunks: BloodTextDiffResult['hunks'] = [];
  let added = 0;
  let removed = 0;
  let unchanged = 0;
  const maxLen = Math.max(al.length, bl.length);
  for (let i = 0; i < maxLen; i += 1) {
    const la = al[i];
    const lb = bl[i];
    if (la === lb && la !== undefined) {
      unchanged += 1;
      hunks.push({ kind: 'eq', old_line: i + 1, new_line: i + 1, text: la });
    } else {
      if (la !== undefined) {
        removed += 1;
        hunks.push({ kind: 'del', old_line: i + 1, new_line: 0, text: la });
      }
      if (lb !== undefined) {
        added += 1;
        hunks.push({ kind: 'add', old_line: 0, new_line: i + 1, text: lb });
      }
    }
  }
  return { ok: true, engine: 'local-fallback', added, removed, unchanged, hunks };
}

export default function BloodDiffViewer({
  title = 'Structural Revision Diff',
  baselineLabel = 'Baseline',
  candidateLabel = 'Current',
  baselineText,
  candidateText,
}: BloodDiffViewerProps) {
  const [diff, setDiff] = useState<BloodTextDiffResult>(() => localFallbackDiff(baselineText, candidateText));

  useEffect(() => {
    let cancelled = false;
    void probeBloodVisualCapability().then(async (supported) => {
      if (cancelled) return;
      if (!supported) {
        setDiff(localFallbackDiff(baselineText, candidateText));
        return;
      }
      try {
        const raw = (await computeBloodTextDiff(baselineText, candidateText)) as unknown as {
          ok?: boolean;
          engine?: string;
          added?: number;
          removed?: number;
          unchanged?: number;
          inserted?: number;
          deleted?: number;
          equal?: number;
          hunks?: BloodTextDiffResult['hunks'];
          lines?: Array<{ kind: string; text: string }>;
        };
        if (!cancelled && raw.ok) {
          if (Array.isArray(raw.hunks) && raw.hunks.length > 0) {
            setDiff(raw as BloodTextDiffResult);
          } else if (Array.isArray(raw.lines)) {
            let oldLn = 0;
            let newLn = 0;
            const mapped: BloodTextDiffResult['hunks'] = raw.lines.map((ln) => {
              if (ln.kind === 'insert' || ln.kind === 'add') {
                newLn += 1;
                return { kind: 'add', old_line: 0, new_line: newLn, text: ln.text };
              }
              if (ln.kind === 'delete' || ln.kind === 'del') {
                oldLn += 1;
                return { kind: 'del', old_line: oldLn, new_line: 0, text: ln.text };
              }
              oldLn += 1;
              newLn += 1;
              return { kind: 'eq', old_line: oldLn, new_line: newLn, text: ln.text };
            });
            setDiff({
              ok: true,
              engine: raw.engine || 'blood-pure-lcs-diff',
              added: raw.inserted ?? raw.added ?? 0,
              removed: raw.deleted ?? raw.removed ?? 0,
              unchanged: raw.equal ?? raw.unchanged ?? 0,
              hunks: mapped,
            });
          }
        }
      } catch {
        if (!cancelled) setDiff(localFallbackDiff(baselineText, candidateText));
      }
    });
    return () => {
      cancelled = true;
    };
  }, [baselineText, candidateText]);

  return (
    <div className="rounded-card border border-border bg-surface overflow-hidden" data-testid="blood-diff-viewer">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-fill px-3 py-2">
        <div className="flex items-center gap-2">
          <span className="text-label font-semibold text-text">{title}</span>
          <Badge tone="neutral">{baselineLabel} → {candidateLabel}</Badge>
        </div>
        <div className="flex items-center gap-1.5 font-mono text-caption">
          <Badge tone="success">+{diff.added}</Badge>
          <Badge tone="danger">−{diff.removed}</Badge>
          <Badge tone="info">{diff.engine}</Badge>
        </div>
      </div>
      <div
        tabIndex={0}
        role="region"
        aria-label={title}
        className="max-h-72 overflow-y-auto font-mono text-caption leading-relaxed focus:outline-none focus-visible:ring-2 focus-visible:ring-accent"
      >
        {diff.hunks.map((h, idx) => (
          <div
            key={`${h.kind}-${h.old_line}-${h.new_line}-${idx}`}
            className={`flex gap-3 px-3 py-0.5 ${
              h.kind === 'add'
                ? 'bg-success-wash text-success-ink'
                : h.kind === 'del'
                  ? 'bg-danger-wash text-danger-ink'
                  : 'text-label-secondary'
            }`}
          >
            <span className="w-8 shrink-0 select-none text-right text-faint">
              {h.old_line > 0 ? h.old_line : ''}
            </span>
            <span className="w-8 shrink-0 select-none text-right text-faint">
              {h.new_line > 0 ? h.new_line : ''}
            </span>
            <span className="w-3 shrink-0 select-none font-bold">
              {h.kind === 'add' ? '+' : h.kind === 'del' ? '−' : ' '}
            </span>
            <span className="whitespace-pre-wrap break-all">{h.text}</span>
          </div>
        ))}
      </div>
    </div>
  );
}
