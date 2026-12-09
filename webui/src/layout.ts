// Layout: insights carry no stored positions, so ForceAtlas2 runs client-side
// in a worker over deterministic circular seeds; the settled positions are
// cached per data snapshot so reloads are instant.

import forceAtlas2 from "graphology-layout-forceatlas2";
import FA2LayoutSupervisor from "graphology-layout-forceatlas2/worker";
import { graph } from "./state";

const CACHE_KEY = "mnemon.layout";

interface LayoutCache {
  hash: string;
  positions: Record<string, { x: number; y: number }>;
}

export function cachedPositions(hash: string): Map<string, { x: number; y: number }> {
  const out = new Map<string, { x: number; y: number }>();
  try {
    const raw = localStorage.getItem(CACHE_KEY);
    if (!raw) return out;
    const cache = JSON.parse(raw) as LayoutCache;
    if (cache.hash !== hash) return out;
    for (const [id, p] of Object.entries(cache.positions)) out.set(id, p);
  } catch {
    /* corrupt or unavailable cache: lay out from scratch */
  }
  return out;
}

export function savePositions(hash: string): void {
  const positions: Record<string, { x: number; y: number }> = {};
  graph.forEachNode((id, attrs) => {
    positions[id] = { x: attrs.x as number, y: attrs.y as number };
  });
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify({ hash, positions } satisfies LayoutCache));
  } catch {
    /* quota or private mode: just recompute next time */
  }
}

/** Deterministic seed per node id, so a fresh layout is reproducible. */
export function seedPositions(): void {
  graph.forEachNode((id) => {
    let h = 2166136261;
    for (let i = 0; i < id.length; i++) {
      h ^= id.charCodeAt(i);
      h = Math.imul(h, 16777619);
    }
    const angle = ((h >>> 0) % 36000) / 36000 * 2 * Math.PI;
    const radius = 40 + (((h >>> 8) % 1000) / 1000) * 60;
    graph.mergeNodeAttributes(id, { x: Math.cos(angle) * radius, y: Math.sin(angle) * radius });
  });
}

/** Run FA2 in a worker for a bounded time; resolves when it stops. */
export function runLayout(ms = 2500): Promise<void> {
  if (graph.order === 0) return Promise.resolve();
  const settings = forceAtlas2.inferSettings(graph);
  const supervisor = new FA2LayoutSupervisor(graph, {
    settings: { ...settings, barnesHutOptimize: graph.order > 500 },
  });
  supervisor.start();
  return new Promise((resolve) => {
    setTimeout(() => {
      supervisor.stop();
      supervisor.kill();
      resolve();
    }, ms);
  });
}
