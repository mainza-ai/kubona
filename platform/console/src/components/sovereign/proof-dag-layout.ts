import { asRecord } from '@/lib/guards';

export interface DagNode {
  id: string;
  label: string;
  kind: string;
  angle?: number;
  fragment?: number;
}

export interface DagEdge {
  id: string;
  source: string;
  target: string;
}

export interface DagCluster {
  id: string;
  label: string;
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface DagLayoutResult {
  nodes: DagNode[];
  edges: DagEdge[];
  pos: Record<string, { x: number; y: number }>;
  edgePaths: Record<string, string>;
  clusters: DagCluster[];
  width: number;
  height: number;
  hasCycle: boolean;
  engine: 'sync-fallback' | 'blood-sugiyama';
}

export const DAG_NODE_W = 190;
export const DAG_NODE_H = 36;

function asStr(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

export function parseDagInputs(
  rawNodes: readonly unknown[],
  rawEdges: readonly unknown[],
): { nodes: DagNode[]; edges: DagEdge[] } {
  const nodes: DagNode[] = rawNodes.map((n, i) => {
    const r = asRecord(n);
    const data = asRecord(r.data);
    const id = asStr(r.id) || `node-${i}`;
    const label = asStr(data.label) || asStr(r.label) || asStr(r.op) || asStr(r.name) || id;
    const kind = asStr(data.type) || asStr(r.type) || asStr(r.kind) || asStr(r.gate) || 'node';
    const angle = typeof data.angle === 'number' ? data.angle : typeof r.angle === 'number' ? r.angle : undefined;
    const rawFrag = data.fragment ?? r.fragment;
    const fragment = typeof rawFrag === 'number' && Number.isFinite(rawFrag)
      ? Math.max(0, Math.floor(rawFrag))
      : undefined;
    return { id, label, kind, angle, fragment };
  });
  const ids = new Set(nodes.map((n) => n.id));
  const edges: DagEdge[] = rawEdges
    .map((e, i) => {
      const r = asRecord(e);
      const source = asStr(r.source) || asStr(r.from);
      const target = asStr(r.target) || asStr(r.to);
      return { id: asStr(r.id) || `e-${i}`, source, target };
    })
    .filter((e) => e.source && e.target && ids.has(e.source) && ids.has(e.target));
  return { nodes, edges };
}

export function partitionNodesByWireCuts(
  nodes: readonly DagNode[],
  wireCuts: readonly Record<string, unknown>[],
): Map<string, number> {
  const out = new Map<string, number>();
  if (nodes.length === 0 || wireCuts.length === 0) return out;
  const fragmentCount = Math.min(nodes.length, wireCuts.length + 1);
  if (fragmentCount < 2) return out;
  const chunkSize = Math.ceil(nodes.length / fragmentCount);
  nodes.forEach((node, idx) => {
    const frag = typeof node.fragment === 'number'
      ? Math.min(fragmentCount - 1, node.fragment)
      : Math.min(fragmentCount - 1, Math.floor(idx / chunkSize));
    out.set(node.id, frag);
  });
  return out;
}

export function orthogonalSectionPath(points: readonly { x: number; y: number }[]): string {
  if (points.length === 0) return '';
  let d = `M ${Math.round(points[0]!.x * 10) / 10} ${Math.round(points[0]!.y * 10) / 10}`;
  for (let i = 1; i < points.length; i += 1) {
    d += ` L ${Math.round(points[i]!.x * 10) / 10} ${Math.round(points[i]!.y * 10) / 10}`;
  }
  return d;
}

export function buildFallbackDagLayout(
  rawNodes: readonly unknown[],
  rawEdges: readonly unknown[],
  wireCuts: readonly Record<string, unknown>[] = [],
): DagLayoutResult {
  const { nodes, edges } = parseDagInputs(rawNodes, rawEdges);
  const inDeg = new Map<string, number>(nodes.map((n) => [n.id, 0]));
  const out = new Map<string, string[]>();
  for (const e of edges) {
    inDeg.set(e.target, (inDeg.get(e.target) ?? 0) + 1);
    const list = out.get(e.source) ?? [];
    list.push(e.target);
    out.set(e.source, list);
  }
  const layer = new Map<string, number>();
  const queue = nodes.filter((n) => (inDeg.get(n.id) ?? 0) === 0).map((n) => n.id);
  const hasCycleSeed = queue.length === 0 && nodes.length > 0 && edges.length > 0;
  if (queue.length === 0 && nodes.length > 0) queue.push(nodes[0]!.id);
  for (const id of queue) layer.set(id, 0);
  const order = [...queue];
  for (let h = 0; h < order.length; h += 1) {
    const id = order[h]!;
    for (const next of out.get(id) ?? []) {
      const cand = (layer.get(id) ?? 0) + 1;
      if (cand > (layer.get(next) ?? -1)) layer.set(next, cand);
      if (!order.includes(next)) order.push(next);
    }
  }
  for (const n of nodes) {
    if (!layer.has(n.id)) layer.set(n.id, 0);
  }
  const hasCycle = hasCycleSeed || order.length < nodes.length;
  const columns = new Map<number, DagNode[]>();
  let maxLayer = 0;
  for (const n of nodes) {
    const l = layer.get(n.id) ?? 0;
    maxLayer = Math.max(maxLayer, l);
    if (!columns.has(l)) columns.set(l, []);
    columns.get(l)!.push(n);
  }
  const COL_X = 240;
  const ROW_Y = 66;
  const PAD_X = 28;
  const PAD_Y = 36;
  const pos: Record<string, { x: number; y: number }> = {};
  for (const [l, list] of columns.entries()) {
    list.forEach((n, row) => {
      pos[n.id] = { x: PAD_X + l * COL_X, y: PAD_Y + row * ROW_Y };
    });
  }

  const edgePaths: Record<string, string> = {};
  for (const e of edges) {
    const a = pos[e.source];
    const b = pos[e.target];
    if (!a || !b) continue;
    const x1 = a.x + DAG_NODE_W;
    const y1 = a.y + DAG_NODE_H / 2;
    const x2 = b.x;
    const y2 = b.y + DAG_NODE_H / 2;
    const mid = x1 + (x2 - x1) / 2;
    edgePaths[e.id] = Math.abs(y1 - y2) < 1
      ? `M ${x1} ${y1} L ${x2} ${y2}`
      : `M ${x1} ${y1} L ${mid} ${y1} L ${mid} ${y2} L ${x2} ${y2}`;
  }

  const fragMap = partitionNodesByWireCuts(nodes, wireCuts);
  const clusters = buildClustersFromPositions(nodes, pos, fragMap);
  const maxRows = columns.size > 0 ? Math.max(...[...columns.values()].map((c) => c.length)) : 1;
  return {
    nodes,
    edges,
    pos,
    edgePaths,
    clusters,
    width: PAD_X + maxLayer * COL_X + DAG_NODE_W + 40,
    height: Math.max(140, PAD_Y + maxRows * ROW_Y + 24),
    hasCycle,
    engine: 'sync-fallback',
  };
}

function buildClustersFromPositions(
  nodes: readonly DagNode[],
  pos: Record<string, { x: number; y: number }>,
  fragMap: Map<string, number>,
): DagCluster[] {
  if (fragMap.size === 0) return [];
  const bounds = new Map<number, { minX: number; minY: number; maxX: number; maxY: number }>();
  for (const n of nodes) {
    const frag = fragMap.get(n.id);
    const p = pos[n.id];
    if (frag === undefined || !p) continue;
    const cur = bounds.get(frag);
    if (!cur) {
      bounds.set(frag, { minX: p.x, minY: p.y, maxX: p.x + DAG_NODE_W, maxY: p.y + DAG_NODE_H });
    } else {
      cur.minX = Math.min(cur.minX, p.x);
      cur.minY = Math.min(cur.minY, p.y);
      cur.maxX = Math.max(cur.maxX, p.x + DAG_NODE_W);
      cur.maxY = Math.max(cur.maxY, p.y + DAG_NODE_H);
    }
  }
  return Array.from(bounds.entries())
    .sort((a, b) => a[0] - b[0])
    .map(([frag, b]) => ({
      id: `fragment-${frag}`,
      label: `Partition ${frag + 1}`,
      x: b.minX - 14,
      y: b.minY - 24,
      width: b.maxX - b.minX + 28,
      height: b.maxY - b.minY + 38,
    }));
}

/**
 * Pure zero-dependency Sugiyama layered orthogonal layout with barycenter
 * crossing minimization and compound wire-cut partition clustering.
 * Replaces legacy `elkjs` (~1.4 MB) alongside Blood `pkg/graph` verification (`DEEP-VIS-07`).
 */
export function buildSugiyamaLayout(
  nodes: readonly DagNode[],
  edges: readonly DagEdge[],
  wireCuts: readonly Record<string, unknown>[] = [],
  hasCycleHint?: boolean,
): DagLayoutResult {
  const base = buildFallbackDagLayout(nodes, edges, wireCuts);
  // Barycenter crossing-reduction pass per layer for crisp orthogonal routing
  const layerMap = new Map<number, DagNode[]>();
  for (const n of base.nodes) {
    const p = base.pos[n.id];
    const col = p ? Math.round((p.x - 28) / 240) : 0;
    const arr = layerMap.get(col) ?? [];
    arr.push(n);
    layerMap.set(col, arr);
  }
  const parents = new Map<string, string[]>();
  for (const e of base.edges) {
    const list = parents.get(e.target) ?? [];
    list.push(e.source);
    parents.set(e.target, list);
  }
  const pos: Record<string, { x: number; y: number }> = { ...base.pos };
  const sortedCols = Array.from(layerMap.keys()).sort((a, b) => a - b);
  for (const col of sortedCols) {
    const list = layerMap.get(col) ?? [];
    if (col > 0 && list.length > 1) {
      list.sort((a, b) => {
        const pa = parents.get(a.id) ?? [];
        const pb = parents.get(b.id) ?? [];
        const avgA = pa.length ? pa.reduce((s, id) => s + (pos[id]?.y ?? 0), 0) / pa.length : 0;
        const avgB = pb.length ? pb.reduce((s, id) => s + (pos[id]?.y ?? 0), 0) / pb.length : 0;
        return avgA - avgB;
      });
    }
    list.forEach((n, row) => {
      pos[n.id] = { x: 28 + col * 244, y: 36 + row * 68 };
    });
  }

  const edgePaths: Record<string, string> = {};
  for (const e of base.edges) {
    const a = pos[e.source];
    const b = pos[e.target];
    if (!a || !b) continue;
    const x1 = a.x + DAG_NODE_W;
    const y1 = a.y + DAG_NODE_H / 2;
    const x2 = b.x;
    const y2 = b.y + DAG_NODE_H / 2;
    const mid = x1 + (x2 - x1) / 2;
    edgePaths[e.id] = Math.abs(y1 - y2) < 1
      ? orthogonalSectionPath([{ x: x1, y: y1 }, { x: x2, y: y2 }])
      : orthogonalSectionPath([
          { x: x1, y: y1 },
          { x: mid, y: y1 },
          { x: mid, y: y2 },
          { x: x2, y: y2 },
        ]);
  }
  const fragMap = partitionNodesByWireCuts(base.nodes, wireCuts);
  const clusters = buildClustersFromPositions(base.nodes, pos, fragMap);
  return {
    ...base,
    pos,
    edgePaths,
    clusters,
    hasCycle: hasCycleHint ?? base.hasCycle,
    engine: 'blood-sugiyama',
  };
}
