// Sigma renderer, palette and reducers, ported from the approved prototype:
// category colours normally, a score heat ramp while a search is active,
// neighbourhood dimming on hover/selection, edge colours by type.

import Sigma from "sigma";
import { $, DIRECTED, CATS, ETYPES, E, N, S, graph, cut, title } from "./state";

interface Palette {
  cat: Record<string, string>;
  edge: Record<string, string>;
  dim: string;
  ramp: [string, string];
  ink: string;
  bg: string;
}

const PAL: { light: Palette; dark: Palette } = {
  light: {
    cat: { decision: "#257de0", insight: "#f47230", fact: "#00b894", preference: "#ee7fac", context: "#008a17", general: "#8a9199" },
    edge: { causal: "#ec4647", semantic: "#6f8fb3", entity: "#6a4ce2", temporal: "#9aa1a8" },
    dim: "#d3d6d9", ramp: ["#f0cdb6", "#a8390a"], ink: "#1a1d21", bg: "#f1f2ee",
  },
  dark: {
    cat: { decision: "#338ced", insight: "#e76624", fact: "#00a888", preference: "#e24d8b", context: "#0aac23", general: "#77808b" },
    edge: { causal: "#eb6263", semantic: "#7d9cc0", entity: "#9887ef", temporal: "#667080" },
    dim: "#333a46", ramp: ["#5a3320", "#ffb27d"], ink: "#e8ebee", bg: "#141821",
  },
};

const isDark = () => matchMedia("(prefers-color-scheme: dark)").matches;
export let P: Palette = PAL[isDark() ? "dark" : "light"];

const rgb = (h: string) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
export const lerp = (a: string, b: string, t: number): string => {
  const x = rgb(a), y = rgb(b);
  return "#" + x.map((v, i) => Math.round(v + (y[i] - v) * t).toString(16).padStart(2, "0")).join("");
};
export const scoreColor = (s: number): string => lerp(P.ramp[0], P.ramp[1], Math.max(0, Math.min(1, s)));

export const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
export const dur = reduced ? 0 : 350;

function neigh(id: string): Set<string> {
  const s = new Set([id]);
  if (!graph.hasNode(id)) return s;
  graph.forEachEdge(id, (k, _a, src, tgt) => {
    const e = E.get(k);
    if (e && S.types.has(e.type)) {
      s.add(src);
      s.add(tgt);
    }
  });
  return s;
}

function focusSet(): Set<string> | null {
  const f = S.hover ?? (S.sel?.kind === "node" ? S.sel.id : null);
  if (f) return neigh(f);
  if (S.sel?.kind === "edge") {
    const e = E.get(S.sel.id);
    if (e) return new Set([e.source, e.target]);
  }
  return null;
}

export let renderer: Sigma;

export function initRenderer(): Sigma {
  renderer = new Sigma(graph, $("#stage"), {
    enableEdgeEvents: true,
    zIndex: true,
    renderEdgeLabels: false,
    labelFont: "system-ui, sans-serif",
    labelSize: 12,
    labelWeight: "500",
    labelColor: { color: P.ink },
    labelRenderedSizeThreshold: 11,
    labelDensity: 0.9,
    minCameraRatio: 0.12,
    maxCameraRatio: 4,
    stagePadding: 90,
    defaultDrawNodeHover: () => {},
    nodeReducer: (id, d) => {
      const n = N.get(id);
      const r: Record<string, unknown> = { ...d };
      if (!n) return r;
      const f = focusSet();
      const searching = S.q.length > 0;
      const sc = S.scores.get(id);
      let color = P.cat[n.category] ?? P.cat.general;
      let label = n.category[0].toUpperCase() + " · " + cut(title(n), 38);
      let dim = false;
      if (searching) {
        if (sc !== undefined) {
          color = scoreColor(sc);
          label = sc.toFixed(2) + " · " + cut(title(n), 38);
          r.size = (d.size as number) * (1 + sc * 0.35);
          r.zIndex = 1;
          if (sc >= 0.5) r.forceLabel = true;
        } else dim = true;
      }
      if (S.cat && n.category !== S.cat) dim = true;
      if (f && !f.has(id)) dim = true;
      if (dim) {
        color = P.dim;
        label = "";
        r.zIndex = 0;
      }
      if (id === S.hover || (S.sel?.kind === "node" && S.sel.id === id) || id === S.linkFrom) {
        r.forceLabel = true;
        r.zIndex = 3;
        if (!label) label = cut(title(n), 38);
      }
      r.color = color;
      r.label = label;
      return r;
    },
    edgeReducer: (id, d) => {
      const e = E.get(id);
      const r: Record<string, unknown> = { ...d };
      if (!e || !S.types.has(e.type)) {
        r.hidden = true;
        return r;
      }
      const strong = DIRECTED[e.type];
      let a = strong ? 0.75 : 0.34;
      const fid = S.hover ?? (S.sel?.kind === "node" ? S.sel.id : null);
      if (fid) {
        if (e.source === fid || e.target === fid) {
          a = 0.95;
          r.size = (d.size as number) * 1.6;
          r.zIndex = 2;
        } else a = 0.05;
      } else if (S.q) {
        a = S.scores.has(e.source) && S.scores.has(e.target) ? 0.7 : 0.05;
      } else if (S.cat) {
        const sc = N.get(e.source)?.category === S.cat && N.get(e.target)?.category === S.cat;
        a = sc ? a : 0.05;
      }
      if (S.sel?.kind === "edge") {
        if (S.sel.id === id) {
          a = 1;
          r.size = 3.2;
          r.zIndex = 3;
        } else a = 0.06;
      }
      r.color = lerp(P.bg, P.edge[e.type] ?? P.dim, a);
      if (a < 0.1) r.zIndex = 0;
      return r;
    },
  });
  return renderer;
}

export function legend(onChange: () => void): void {
  const nc: Record<string, number> = {};
  const ec: Record<string, number> = {};
  N.forEach((n) => (nc[n.category] = (nc[n.category] ?? 0) + 1));
  E.forEach((e) => (ec[e.type] = (ec[e.type] ?? 0) + 1));
  $("#lg-nodes").innerHTML = CATS.map(
    (c) =>
      `<li><button type="button" data-cat="${c}" aria-pressed="${!S.cat || S.cat === c}"><span class="sw" style="background:${P.cat[c]}"></span><span><b class="mono">${c[0].toUpperCase()}</b> ${c}</span><span class="ct">${nc[c] ?? 0}</span></button></li>`,
  ).join("");
  $("#lg-edges").innerHTML = ETYPES.map(
    (t) =>
      `<li><button type="button" data-type="${t}" aria-pressed="${S.types.has(t)}"><span class="sw ln" style="background:${P.edge[t]}"></span><span>${t}${DIRECTED[t] ? " →" : ""}</span><span class="ct">${ec[t] ?? 0}</span></button></li>`,
  ).join("");
  const searching = S.q.length > 0;
  $("#lg-nodes").hidden = searching;
  $("#lg-score").hidden = !searching;
  $("#lg-nodes-h").textContent = searching ? "Nodes by search score" : "Nodes by category";
  $("#ramp").style.background = `linear-gradient(90deg,${P.ramp[0]},${P.ramp[1]})`;
  $("#legend").onclick = (ev) => {
    const b = (ev.target as HTMLElement).closest("button");
    if (!b) return;
    if (b.dataset.cat) S.cat = S.cat === b.dataset.cat ? null : b.dataset.cat;
    if (b.dataset.type) {
      const t = b.dataset.type;
      if (S.types.has(t)) S.types.delete(t);
      else S.types.add(t);
    }
    legend(onChange);
    onChange();
  };
}

export function watchTheme(onChange: () => void): void {
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => {
    P = PAL[isDark() ? "dark" : "light"];
    renderer.setSetting("labelColor", { color: P.ink });
    onChange();
  });
}
