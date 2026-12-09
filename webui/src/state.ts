// Shared app state and small helpers, kept deliberately close to the
// prototype's single-page model: two Maps as the source of truth, one
// graphology MultiGraph mirroring them for sigma.

import { MultiGraph } from "graphology";
import type { GraphEdge, GraphNode, GraphResponse } from "./api";

export const CATS = ["decision", "insight", "fact", "preference", "context", "general"] as const;
export const ETYPES = ["causal", "semantic", "entity", "temporal"] as const;
export const DIRECTED: Record<string, boolean> = { causal: true };

export interface Selection {
  kind: "node" | "edge";
  id: string;
}

export interface AppState {
  q: string;
  scores: Map<string, number>;
  cat: string | null;
  types: Set<string>;
  hover: string | null;
  sel: Selection | null;
  linkFrom: string | null;
  pendingTo: string | null;
  side: boolean;
  editing: boolean;
  principal: string;
}

export const S: AppState = {
  q: "",
  scores: new Map(),
  cat: null,
  // Temporal edges carry order, not meaning: hidden by default, one legend
  // click brings them back (team decision from the store).
  types: new Set(ETYPES.filter((t) => t !== "temporal")),
  hover: null,
  sel: null,
  linkFrom: null,
  pendingTo: null,
  side: false,
  editing: false,
  principal: "",
};

export const N = new Map<string, GraphNode>();
export const E = new Map<string, GraphEdge>();
export const graph = new MultiGraph();

let eseq = 0;
export function edgeKey(): string {
  return `e${eseq++}`;
}

export function nodeSize(importance: number): number {
  return 5 + importance * 2.1;
}

export function addNode(n: GraphNode, x: number, y: number): void {
  N.set(n.id, n);
  graph.addNode(n.id, { x, y, size: nodeSize(n.importance), label: "" });
}

export function addEdge(e: GraphEdge): string {
  const id = edgeKey();
  E.set(id, e);
  graph.addEdgeWithKey(id, e.source, e.target, {
    size: DIRECTED[e.type] ? 1.6 : 1,
    type: DIRECTED[e.type] ? "arrow" : "line",
  });
  return id;
}

export function removeNode(id: string): void {
  for (const [k, e] of [...E]) {
    if (e.source === id || e.target === id) E.delete(k);
  }
  N.delete(id);
  if (graph.hasNode(id)) graph.dropNode(id);
}

export function removeEdge(key: string): void {
  E.delete(key);
  if (graph.hasEdge(key)) graph.dropEdge(key);
}

/** Load a fresh /v1/graph response into the maps; positions come separately. */
export function loadGraph(g: GraphResponse, positions: Map<string, { x: number; y: number }>): void {
  N.clear();
  E.clear();
  graph.clear();
  eseq = 0;
  for (const n of g.nodes) {
    const p = positions.get(n.id) ?? { x: 0, y: 0 };
    addNode(n, p.x, p.y);
  }
  for (const e of g.edges) {
    if (N.has(e.source) && N.has(e.target)) addEdge(e);
  }
}

/** A stable fingerprint of the loaded data, used to key the position cache. */
export function snapshotHash(g: GraphResponse): string {
  let maxUpdated = "";
  for (const n of g.nodes) if (n.updated_at > maxUpdated) maxUpdated = n.updated_at;
  return `${g.stats.node_count}:${g.stats.edge_rows}:${maxUpdated}`;
}

export function title(n: GraphNode): string {
  return n.content.split("\n")[0].replace(/[`*#>]/g, "").trim() || n.id;
}

export function cut(s: string, max: number): string {
  return s.length > max ? s.slice(0, max - 1) + "…" : s;
}

export function fmt(iso: string): string {
  const d = new Date(iso);
  return isNaN(d.getTime())
    ? iso
    : d.toLocaleString(undefined, { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });
}

export function age(iso: string): string {
  const days = Math.round((Date.now() - Date.parse(iso)) / 864e5);
  if (isNaN(days)) return "";
  if (days < 1) return "today";
  if (days < 14) return `${days}d ago`;
  return `${Math.round(days / 7)}w ago`;
}

export const $ = <T extends HTMLElement = HTMLElement>(sel: string): T => {
  const el = document.querySelector<T>(sel);
  if (!el) throw new Error(`missing element ${sel}`);
  return el;
};

export const esc = (s: unknown): string =>
  String(s).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]!);
