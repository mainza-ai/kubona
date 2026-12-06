'use client';

import React from 'react';

export type ProvenanceKind =
  | 'measured'
  | 'computed'
  | 'estimated'
  | 'proposed'
  | 'recorded'
  | 'catalog'
  | 'model'
  | 'unverified'
  | 'contested'
  | 'reproduced';

const META: Record<ProvenanceKind, { label: string; title: string; className: string }> = {
  measured: {
    label: 'MEASURED',
    title: 'Measured from an executed quantum or simulator job recorded in the ledger.',
    className: 'bg-success-wash border-success-edge text-success-ink',
  },
  computed: {
    label: 'COMPUTED',
    title: 'Deterministically computed classical anchor or exact proof (not sampled from a QPU).',
    className: 'bg-soft-sky-wash border-soft-sky-edge text-soft-sky-ink',
  },
  estimated: {
    label: 'ESTIMATED',
    title: 'Statistical estimate with finite-sample uncertainty bounds.',
    className: 'bg-info-wash border-info-edge text-info-ink',
  },
  reproduced: {
    label: 'REPRODUCED',
    title: 'Independently reproduced across distinct seeds or decoders with non-overlapping CIs.',
    className: 'bg-success-wash border-success-edge text-success-ink',
  },
  contested: {
    label: 'CONTESTED',
    title: 'Disputed by an incompatible measurement or open scientific contradiction.',
    className: 'bg-danger-wash border-danger-edge text-danger-ink',
  },
  unverified: {
    label: 'UNVERIFIED',
    title: 'Not yet backed by verified ledger evidence or cryptographic proof.',
    className: 'bg-warning-wash border-warning-edge text-warning-ink',
  },
  proposed: {
    label: 'PROPOSED',
    title: 'Campaign proposal or plan; not a measured result.',
    className: 'bg-info-wash border-info-edge text-info-ink',
  },
  recorded: {
    label: 'RECORDED',
    title: 'Recorded artifact from a completed job (e.g. compiled circuit); not a measured metric.',
    className: 'bg-soft-sky-wash border-soft-sky-edge text-soft-sky-ink',
  },
  catalog: {
    label: 'CATALOG',
    title: 'Reference catalog data, not a session measurement.',
    className: 'bg-fill border-border-strong text-label-secondary',
  },
  model: {
    title: 'Scientific model or visualization derived from recorded inputs.',
    label: 'MODEL',
    className: 'bg-warning-wash border-warning-edge text-warning-ink',
  },
};

export function ProvenanceBadge({
  kind,
  detail,
  className = '',
}: {
  kind: ProvenanceKind;
  detail?: string;
  className?: string;
}) {
  const meta = META[kind];
  return (
    <span
      data-testid={`provenance-${kind}`}
      data-provenance={kind}
      title={detail ? `${meta.title} ${detail}` : meta.title}
      className={`inline-flex items-center rounded-capsule border px-2 py-0.5 font-mono text-[12px] uppercase tracking-wide ${meta.className} ${className}`}
    >
      {meta.label}
    </span>
  );
}
