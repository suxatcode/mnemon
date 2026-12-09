import { beforeEach, describe, expect, it } from "vitest";
import type { GraphNode, GraphResponse } from "./api";
import { E, N, graph, loadGraph, removeNode, snapshotHash, title } from "./state";

const node = (id: string, over: Partial<GraphNode> = {}): GraphNode => ({
  id,
  content: `node ${id}\n\nbody`,
  category: "fact",
  importance: 3,
  tags: [],
  entities: [],
  source: "user",
  owner_principal: "alice",
  layer: "personal",
  access_count: 0,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  ...over,
});

const resp = (nodes: GraphNode[], edges: GraphResponse["edges"]): GraphResponse => ({
  nodes,
  edges,
  stats: { node_count: nodes.length, edge_count: edges.length, edge_rows: edges.length * 2 },
});

describe("loadGraph", () => {
  beforeEach(() => loadGraph(resp([], []), new Map()));

  it("mirrors nodes and edges into graphology", () => {
    loadGraph(
      resp([node("a"), node("b")], [{ source: "a", target: "b", type: "causal", weight: 1, metadata: {}, created_at: "2026-12-01T10:00:00Z" }]),
      new Map([["a", { x: 1, y: 2 }]]),
    );
    expect(N.size).toBe(2);
    expect(E.size).toBe(1);
    expect(graph.order).toBe(2);
    expect(graph.size).toBe(1);
    expect(graph.getNodeAttribute("a", "x")).toBe(1);
  });

  it("keeps several edge types between the same pair (multigraph)", () => {
    const stamp = "2026-12-01T10:00:00Z";
    loadGraph(
      resp(
        [node("a"), node("b")],
        [
          { source: "a", target: "b", type: "causal", weight: 1, metadata: {}, created_at: stamp },
          { source: "a", target: "b", type: "semantic", weight: 0.5, metadata: {}, created_at: stamp },
        ],
      ),
      new Map(),
    );
    expect(E.size).toBe(2);
    expect(graph.size).toBe(2);
  });

  it("drops edges whose endpoint is missing", () => {
    loadGraph(
      resp([node("a")], [{ source: "a", target: "ghost", type: "semantic", weight: 1, metadata: {}, created_at: "2026-12-01T10:00:00Z" }]),
      new Map(),
    );
    expect(E.size).toBe(0);
    expect(graph.size).toBe(0);
  });

  it("removeNode drops the node and its edges", () => {
    loadGraph(
      resp([node("a"), node("b")], [{ source: "a", target: "b", type: "entity", weight: 1, metadata: {}, created_at: "2026-12-01T10:00:00Z" }]),
      new Map(),
    );
    removeNode("b");
    expect(N.has("b")).toBe(false);
    expect(E.size).toBe(0);
    expect(graph.order).toBe(1);
  });
});

describe("snapshotHash", () => {
  it("changes when content changes", () => {
    const a = snapshotHash(resp([node("a")], []));
    const b = snapshotHash(resp([node("a", { updated_at: "2026-12-02T10:00:00Z" })], []));
    const c = snapshotHash(resp([node("a"), node("b")], []));
    expect(a).not.toBe(b);
    expect(a).not.toBe(c);
  });
});

describe("title", () => {
  it("uses the first line without markdown noise", () => {
    expect(title(node("a", { content: "## `edges` outnumber\nrest" }))).toBe("edges outnumber");
    expect(title(node("a", { content: "" }))).toBe("a");
  });
});
