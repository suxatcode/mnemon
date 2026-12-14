import "./style.css";
import { api, clearToken, exchangeCode, getPrincipal, getToken, passwordAuth, setPrincipal, setToken, setUnauthorizedHandler } from "./api";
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

/* ---- sign-in ---- */

let registering = false;

function showGate(message = ""): void {
  $("#gate-err").textContent = message;
  $("#gate").hidden = false;
  $<HTMLInputElement>("#gate-email").focus();
}

function updateWho(): void {
  S.principal = getPrincipal();
  $("#who-name").textContent = S.principal || "signed out";
  $("#who-av").textContent = (S.principal[0] ?? "?").toUpperCase();
}

async function connect(token: string): Promise<void> {
  setToken(token);
  try {
    const status = await api.status();
    if (status.principal) setPrincipal(status.principal);
  } catch (err) {
    clearToken();
    updateWho();
    showGate(err instanceof Error ? err.message : "Sign-in failed.");
    return;
  }
  updateWho();
  $("#gate").hidden = true;
  await loadGraphData();
  applyRoute(parseRoute(location.hash));
}

function redirectURI(): string {
  return location.origin + "/ui/callback";
}

async function beginLogin(): Promise<void> {
  const verifier = crypto.getRandomValues(new Uint8Array(32));
  const raw = btoa(String.fromCharCode(...verifier)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  sessionStorage.setItem("mnemon.verifier", raw);
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(raw));
  const challenge = btoa(String.fromCharCode(...new Uint8Array(digest))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  const state = crypto.randomUUID();
  sessionStorage.setItem("mnemon.state", state);
  const q = new URLSearchParams({
    response_type: "code",
    client_id: "mnemon-web",
    redirect_uri: redirectURI(),
    code_challenge: challenge,
    code_challenge_method: "S256",
    state,
  });
  location.href = "/oauth/authorize?" + q.toString();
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

  setUnauthorizedHandler(() => {
    clearToken();
    updateWho();
    showGate("The server rejected the session. Sign in again.");
  });
  $("#gate-switch").addEventListener("click", () => {
    registering = !registering;
    $("#gate-copy").textContent = registering
      ? "Create an account with the email your notes are stored under."
      : "Sign in with the email your notes are already stored under.";
    $("#gate-submit").textContent = registering ? "Create account" : "Sign in";
    $("#gate-switch").textContent = registering ? "I already have an account" : "Create account";
    $<HTMLInputElement>("#gate-password").autocomplete = registering ? "new-password" : "current-password";
  });
  $("#gate-card").addEventListener("submit", (ev) => {
    ev.preventDefault();
    const email = $<HTMLInputElement>("#gate-email").value.trim();
    const password = $<HTMLInputElement>("#gate-password").value;
    void (async () => {
      try {
        const principal = await passwordAuth(registering ? "/oauth/register" : "/oauth/login", email, password);
        setPrincipal(principal);
        const next = new URLSearchParams(location.search).get("next");
        if (next) location.href = next;
        else await beginLogin();
      } catch (err) {
        $("#gate-err").textContent = err instanceof Error ? err.message : "Sign-in failed.";
      }
    })();
  });
  $("#who").addEventListener("click", () => {
    clearToken();
    void fetch("/oauth/logout", { method: "POST" });
    updateWho();
    showGate();
  });

  updateWho();
  void resume();
}

async function resume(): Promise<void> {
  const params = new URLSearchParams(location.search);
  const code = params.get("code");
  if (code) {
    const verifier = sessionStorage.getItem("mnemon.verifier") ?? "";
    const state = sessionStorage.getItem("mnemon.state");
    if (state && params.get("state") !== state) {
      showGate("Sign-in did not match this browser. Try again.");
      return;
    }
    try {
      const pair = await exchangeCode(code, verifier, redirectURI());
      history.replaceState(null, "", location.pathname);
      if (pair.principal) setPrincipal(pair.principal);
      await connect(pair.access_token);
    } catch (err) {
      showGate(err instanceof Error ? err.message : "Sign-in failed.");
    }
    return;
  }
  if (location.pathname.endsWith("/login")) {
    showGate();
    return;
  }
  const token = getToken();
  if (token) await connect(token);
  else await beginLogin();
}

function refreshAfterSearch(): void {
  legend(refresh);
  refresh();
}

boot();
