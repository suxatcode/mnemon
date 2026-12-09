import "./style.css";
import { api, clearToken, getToken, principalFromToken, setToken, setUnauthorizedHandler } from "./api";
import {
  deselect,
  drawDetail,
  hideHover,
  initCards,
  linkTarget,
  place,
  select,
  showHover,
} from "./cards";
import { cachedPositions, runLayout, savePositions, seedPositions } from "./layout";
import { dur, initRenderer, legend, renderer, watchTheme } from "./render";
import { initSearch, rerun } from "./search";
import { $, E, N, S, graph, loadGraph, snapshotHash } from "./state";
import { nodeHash, onRoute, parseRoute, type Route } from "./router";
import { toast } from "./toasts";

function dataChanged(): void {
  legend(refresh);
  if (S.q) rerun(refresh);
  renderer.refresh();
  place();
}

function refresh(): void {
  renderer.refresh();
  place();
}

function deepLink(id: string): string {
  return location.origin + location.pathname + nodeHash(id);
}

async function loadGraphData(selectNode?: string): Promise<void> {
  const loading = $("#loading");
  loading.hidden = false;
  try {
    // Keep whatever is already laid out: a reload after an edit should not
    // shuffle the map under the user.
    const previous = new Map<string, { x: number; y: number }>();
    graph.forEachNode((id, a) => previous.set(id, { x: a.x as number, y: a.y as number }));
    const prevSelected = S.sel?.kind === "node" ? previous.get(S.sel.id) : undefined;

    const g = await api.graph();
    S.sel = null;
    S.hover = null;
    S.linkFrom = null;
    const hash = snapshotHash(g);
    const cached = previous.size ? previous : cachedPositions(hash);
    loadGraph(g, cached);

    const missing = g.nodes.filter((n) => !cached.has(n.id));
    if (selectNode && prevSelected && missing.some((n) => n.id === selectNode)) {
      // A superseding insight takes its predecessor's place.
      graph.mergeNodeAttributes(selectNode, prevSelected);
    }
    if (!previous.size && cached.size === 0) {
      seedPositions();
      const budget = Math.min(6000, 1200 + g.stats.node_count * 2 + g.stats.edge_count / 20);
      await runLayout(budget);
    } else if (missing.length > 1) {
      seedMissing(missing.map((n) => n.id), cached);
      await runLayout(800);
    }
    savePositions(hash);

    dataChanged();
    if (selectNode && N.has(selectNode)) select("node", selectNode, true);
    else drawDetail();
  } catch (err) {
    toast(err instanceof Error ? err.message : "Loading the graph failed.");
  } finally {
    loading.hidden = true;
  }
}

function seedMissing(ids: string[], cached: Map<string, { x: number; y: number }>): void {
  let cx = 0;
  let cy = 0;
  let count = 0;
  cached.forEach((p) => {
    cx += p.x;
    cy += p.y;
    count++;
  });
  if (count) {
    cx /= count;
    cy /= count;
  }
  ids.forEach((id, i) => {
    if (!graph.hasNode(id)) return;
    const a = (i / Math.max(1, ids.length)) * 2 * Math.PI;
    graph.mergeNodeAttributes(id, { x: cx + Math.cos(a) * 15, y: cy + Math.sin(a) * 15 });
  });
}

function applyRoute(r: Route): void {
  if (!r) return;
  if (r.kind === "node") {
    if (N.has(r.id)) select("node", r.id, true);
    else toast("That memory is not in the graph (it may have been superseded or forgotten).");
    return;
  }
  for (const [key, e] of E) {
    if (e.type === r.type && ((e.source === r.source && e.target === r.target) || (e.source === r.target && e.target === r.source))) {
      return select("edge", key);
    }
  }
  toast("That edge is not in the graph any more.");
}

/* ---- token gate ---- */

function showGate(message = ""): void {
  $("#gate-err").textContent = message;
  $("#gate").hidden = false;
  $<HTMLTextAreaElement>("#gate-token").focus();
}

function updateWho(): void {
  const token = getToken();
  S.principal = token ? principalFromToken(token) || "signed in" : "";
  $("#who-name").textContent = S.principal || "no token";
  $("#who-av").textContent = (S.principal[0] ?? "?").toUpperCase();
}

async function connect(token: string): Promise<void> {
  setToken(token);
  try {
    await api.status();
  } catch (err) {
    clearToken();
    updateWho();
    showGate(err instanceof Error ? err.message : "Token rejected.");
    return;
  }
  updateWho();
  $("#gate").hidden = true;
  await loadGraphData();
  applyRoute(parseRoute(location.hash));
}

/* ---- bootstrap ---- */

function wireStage(): void {
  renderer.on("enterNode", ({ node }) => {
    if (S.editing) return;
    S.hover = node;
    $("#stage").style.cursor = "pointer";
    showHover(node);
    renderer.refresh();
  });
  renderer.on("leaveNode", () => {
    S.hover = null;
    $("#stage").style.cursor = "";
    hideHover();
    renderer.refresh();
  });
  renderer.on("enterEdge", () => ($("#stage").style.cursor = "pointer"));
  renderer.on("leaveEdge", () => ($("#stage").style.cursor = ""));
  renderer.on("clickNode", ({ node }) => {
    if (linkTarget(node)) return;
    select("node", node);
    history.replaceState(null, "", nodeHash(node));
  });
  renderer.on("clickEdge", ({ edge }) => select("edge", edge));
  renderer.on("clickStage", () => {
    deselect();
    history.replaceState(null, "", location.pathname);
  });
  renderer.on("afterRender", place);

  const cam = renderer.getCamera();
  $("#z-in").addEventListener("click", () => void cam.animatedZoom({ duration: dur }));
  $("#z-out").addEventListener("click", () => void cam.animatedUnzoom({ duration: dur }));
  $("#z-fit").addEventListener("click", () => void cam.animatedReset({ duration: dur }));

  addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    if (S.linkFrom || S.editing) {
      S.linkFrom = null;
      S.pendingTo = null;
      $("#hint").style.display = "none";
      drawDetail();
      renderer.refresh();
    } else if (S.sel) {
      deselect();
    } else if (S.q) {
      $<HTMLInputElement>("#q").value = "";
      rerun(refresh);
    }
  });
}

function boot(): void {
  initRenderer();
  wireStage();
  watchTheme(() => {
    legend(refresh);
    if (S.sel && !S.editing) drawDetail();
    refresh();
  });
  initCards({ dataChanged, reload: loadGraphData, deepLink });
  initSearch(refreshAfterSearch, (id) => {
    select("node", id, true);
    history.replaceState(null, "", nodeHash(id));
  });
  legend(refresh);
  onRoute(applyRoute);

  setUnauthorizedHandler(() => showGate("The server rejected the token (expired or revoked)."));
  $("#gate-card").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const token = $<HTMLTextAreaElement>("#gate-token").value.trim();
    if (token) void connect(token);
  });
  $("#who").addEventListener("click", () => showGate());

  updateWho();
  const token = getToken();
  if (token) void connect(token);
  else showGate();
}

function refreshAfterSearch(): void {
  legend(refresh);
  refresh();
}

boot();
