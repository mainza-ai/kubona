/// <reference lib="webworker" />

import {
  buildSugiyamaLayout,
  type DagEdge,
  type DagLayoutResult,
  type DagNode,
} from './proof-dag-layout';

export type ProofDagWorkerRequest = {
  seq: number;
  nodes: DagNode[];
  edges: DagEdge[];
  wireCuts: Record<string, unknown>[];
  hasCycle: boolean;
};

export type ProofDagWorkerResponse =
  | { seq: number; layout: DagLayoutResult }
  | { seq: number; error: string };

self.onmessage = (event: MessageEvent<ProofDagWorkerRequest>) => {
  const { seq, nodes, edges, wireCuts, hasCycle } = event.data;
  try {
    const layout = buildSugiyamaLayout(nodes, edges, wireCuts, hasCycle);
    const payload: ProofDagWorkerResponse = { seq, layout };
    self.postMessage(payload);
  } catch (err) {
    const payload: ProofDagWorkerResponse = {
      seq,
      error: err instanceof Error ? err.message : String(err),
    };
    self.postMessage(payload);
  }
};
