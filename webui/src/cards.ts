// Floating DOM cards over the WebGL stage: hover preview, node/edge detail,
// edit and link flows. Node cards show no edge list (the graph already does),
// render markdown, always show created/updated datetimes, and carry a
// copy-deep-link icon. All writes go through the /v1 API as the signed-in
// principal and never touch the store directly.

import { api, ApiError } from "./api";
import type { GraphNode } from "./api";
import { md } from "./md";
import { $, CATS, E, ETYPES, N, S, addEdge, cut, esc, fmt, graph, removeEdge, removeNode, title } from "./state";
import { P, dur, renderer } from "./render";
import { toast } from "./toasts";

export interface Ctx {
  /** Re-render legend + search + sigma after data changed. */
  dataChanged: () => void;
  /** Refetch /v1/graph keeping camera and positions (after a supersede). */
  reload: (selectNode?: string) => Promise<void>;
  deepLink: (id: string) => string;
}

interface Editor {
  init(): Promise<void>;
  getValue(): string;
  destroy(): void;
}

let ctx: Ctx;
let editor: Editor | null = null;

const hover = () => $("#hover");
const detail = () => $("#detail");
const ring = () => $("#ring");

const LINK_SVG = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10 14a5 5 0 0 0 7.1.4l3-3a5 5 0 0 0-7-7.1l-1.7 1.7"/><path d="M14 10a5 5 0 0 0-7.1-.4l-3 3a5 5 0 0 0 7 7.1l1.7-1.7"/></svg>`;

const catChip = (c: string) =>
  `<span class="cat"><span class="sw" style="background:${P.cat[c] ?? P.cat.general}"></span>${esc(c)}</span>`;
const imp = (i: number) =>
  `<span class="imp" title="importance ${i} of 5">${"●".repeat(i)}${"○".repeat(5 - i)}</span>`;

function nodeMeta(n: GraphNode): string {
  return `<dl class="meta">
    <dt>Created</dt><dd>${fmt(n.created_at)}</dd>
    <dt>Updated</dt><dd>${fmt(n.updated_at)}</dd>
    <dt>Owner</dt><dd>${esc(n.owner_principal)} · ${esc(n.layer)}</dd>
    <dt>Source</dt><dd>${esc(n.source)} · recalled ${n.access_count}×</dd>
    <dt>Id</dt><dd class="mono">${esc(n.id)}</dd>
    <dt>Entities</dt><dd class="tags">${n.entities.map((t) => `<span class="tag">${esc(t)}</span>`).join("")}</dd>
    <dt>Tags</dt><dd class="tags">${n.tags.map((t) => `<span class="tag">${esc(t)}</span>`).join("")}</dd>
  </dl>`;
}

export function showHover(id: string): void {
  const n = N.get(id);
  if (!n) return;
  hover().innerHTML = `<div class="hd">${catChip(n.category)}${imp(n.importance)}</div><div class="md">${md(n.content)}</div><dl class="meta"><dt>Created</dt><dd>${fmt(n.created_at)}</dd><dt>Updated</dt><dd>${fmt(n.updated_at)}</dd></dl>`;
  hover().style.display = "block";
  place();
}

export function hideHover(): void {
  hover().style.display = "none";
}

export function drawDetail(): void {
  destroyEditor();
  S.editing = false;
  const el = detail();
  el.classList.remove("editing");
  if (!S.sel) {
    el.style.display = "none";
    ring().style.display = "none";
    return;
  }
  let h = "";
  if (S.sel.kind === "node") {
    const n = N.get(S.sel.id);
    if (!n) return deselect();
    h = `<div class="hd">${catChip(n.category)}${imp(n.importance)}<span class="hd-tools">
        <button class="icon-btn" type="button" data-act="copy-link" title="Copy link to this memory" aria-label="Copy link to this memory">${LINK_SVG}</button>
        <button class="icon-btn x" type="button" data-act="close" aria-label="Close">×</button></span></div>
      <div class="md">${md(n.content)}</div>${nodeMeta(n)}
      <div class="acts"><button class="btn pri" type="button" data-act="edit">Edit</button><button class="btn" type="button" data-act="link">Link to…</button><button class="btn warn" type="button" data-act="forget">Forget</button></div>`;
  } else {
    const e = E.get(S.sel.id);
    const a = e && N.get(e.source);
    const b = e && N.get(e.target);
    if (!e || !a || !b) return deselect();
    const meta = Object.entries(e.metadata ?? {});
    h = `<div class="hd"><span class="cat"><span class="sw ln" style="background:${P.edge[e.type]}"></span>${esc(e.type)} edge</span><span class="hd-tools"><button class="icon-btn x" type="button" data-act="close" aria-label="Close">×</button></span></div>
      <div class="conn" style="border-top:0">
        <button type="button" data-node="${a.id}"><span class="sw" style="background:${P.cat[a.category]}"></span><span class="muted">from</span><span class="rt">${esc(title(a))}</span></button>
        <button type="button" data-node="${b.id}"><span class="sw" style="background:${P.cat[b.category]}"></span><span class="muted">to</span><span class="rt">${esc(title(b))}</span></button>
      </div>
      <dl class="meta"><dt>Weight</dt><dd>${e.weight}</dd>${meta.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join("")}<dt>Created</dt><dd>${fmt(e.created_at)}</dd></dl>
      <form class="ed" id="edge-form"><div class="two">
        <label>Type<select id="edge-type">${ETYPES.map((t) => `<option${t === e.type ? " selected" : ""}>${t}</option>`).join("")}</select></label>
        <label>Weight<input id="edge-weight" type="number" min="0" max="1" step="0.05" value="${e.weight}"></label>
      </div></form>
      <div class="acts"><button class="btn pri" type="button" data-act="edge-save">Save as ${esc(S.principal)}</button><button class="btn warn" type="button" data-act="unlink">Remove link</button></div>`;
  }
  el.innerHTML = h;
  el.style.display = "block";
  el.classList.toggle("side", S.side);
  el.scrollTop = 0;
  place();
}

function drawEdit(): void {
  const n = S.sel && N.get(S.sel.id);
  if (!n) return;
  S.editing = true;
  const el = detail();
  el.classList.add("editing");
  el.innerHTML = `<div class="hd"><b>Edit memory</b><span class="hd-tools"><button class="icon-btn x" type="button" data-act="cancel" aria-label="Cancel edit">×</button></span></div>
    <form class="ed" id="node-form">
      <label>Content (Markdown)</label>
      <div id="ed-content"></div>
      <div class="two">
        <label>Category<select id="ed-cat">${CATS.map((c) => `<option${c === n.category ? " selected" : ""}>${c}</option>`).join("")}</select></label>
        <label>Importance<select id="ed-imp">${[1, 2, 3, 4, 5].map((i) => `<option${i === n.importance ? " selected" : ""}>${i}</option>`).join("")}</select></label>
      </div>
      <label>Tags, comma separated<input id="ed-tags" value="${esc(n.tags.join(", "))}"></label>
      <label>Entities, comma separated<input id="ed-ents" value="${esc(n.entities.join(", "))}"></label>
    </form>
    <p class="note">Saving stores a new memory that supersedes this one; the old one stays in the lineage.</p>
    <div class="acts"><button class="btn pri" type="button" data-act="save">Save as ${esc(S.principal)}</button><button class="btn" type="button" data-act="cancel">Cancel</button></div>`;
  place();
  // Milkdown is the heaviest dependency; it loads on first edit only.
  void (async () => {
    const { MarkdownEditor } = await import("./editor");
    editor = new MarkdownEditor($("#ed-content"), n.content);
    await editor.init();
  })();
}

function drawLink(toId: string): void {
  const a = S.linkFrom && N.get(S.linkFrom);
  const b = N.get(toId);
  if (!a || !b) return;
  S.sel = { kind: "node", id: a.id };
  S.pendingTo = toId;
  S.editing = true;
  const el = detail();
  el.innerHTML = `<div class="hd"><b>New link</b><span class="hd-tools"><button class="icon-btn x" type="button" data-act="cancel" aria-label="Cancel">×</button></span></div>
    <div class="conn" style="border-top:0">
      <button type="button" disabled><span class="sw" style="background:${P.cat[a.category]}"></span><span class="muted">from</span><span class="rt">${esc(title(a))}</span></button>
      <button type="button" disabled><span class="sw" style="background:${P.cat[b.category]}"></span><span class="muted">to</span><span class="rt">${esc(title(b))}</span></button>
    </div>
    <form class="ed" id="link-form"><div class="two">
      <label>Type<select id="ln-type">${ETYPES.map((t) => `<option${t === "semantic" ? " selected" : ""}>${t}</option>`).join("")}</select></label>
      <label>Weight<input id="ln-weight" type="number" min="0" max="1" step="0.05" value="0.8"></label>
    </div></form>
    <div class="acts"><button class="btn pri" type="button" data-act="link-save">Create as ${esc(S.principal)}</button><button class="btn" type="button" data-act="cancel">Cancel</button></div>`;
  el.style.display = "block";
  place();
}

export function select(kind: "node" | "edge", id: string, focus = false): void {
  S.sel = { kind, id };
  S.hover = null;
  hideHover();
  drawDetail();
  renderer.refresh();
  document.querySelectorAll("#results button").forEach((b) => {
    b.setAttribute("aria-current", String(kind === "node" && (b as HTMLElement).dataset.id === id));
  });
  if (focus && kind === "node" && graph.hasNode(id)) {
    const d = renderer.getNodeDisplayData(id);
    if (d) {
      const cam = renderer.getCamera();
      void cam.animate({ x: d.x, y: d.y, ratio: Math.min(cam.ratio, 0.7) }, { duration: dur });
    }
  }
}

export function deselect(): void {
  S.sel = null;
  S.linkFrom = null;
  S.pendingTo = null;
  $("#hint").style.display = "none";
  drawDetail();
  renderer.refresh();
}

export function startLinkFrom(id: string): void {
  S.linkFrom = id;
  $("#hint").style.display = "inline-flex";
  renderer.refresh();
}

export function linkTarget(node: string): boolean {
  if (S.linkFrom && node !== S.linkFrom) {
    drawLink(node);
    return true;
  }
  return false;
}

function destroyEditor(): void {
  editor?.destroy();
  editor = null;
}

const val = (sel: string) => ($(sel) as HTMLInputElement | HTMLSelectElement).value;
const list = (v: string) => v.split(",").map((s) => s.trim()).filter(Boolean).join(",");

function failToast(err: unknown): void {
  console.error(err);
  const msg = err instanceof ApiError ? err.message : "request failed";
  toast(msg.replace(/^forbidden: ?/, "Not allowed: "));
}

async function onAction(act: string): Promise<void> {
  const sel = S.sel;
  switch (act) {
    case "close":
      return deselect();
    case "cancel":
      S.linkFrom = null;
      S.pendingTo = null;
      $("#hint").style.display = "none";
      return drawDetail();
    case "copy-link": {
      if (!sel) return;
      try {
        await navigator.clipboard.writeText(ctx.deepLink(sel.id));
        toast("Link copied.");
      } catch {
        toast("Could not copy; the link is: " + ctx.deepLink(sel.id));
      }
      return;
    }
    case "edit":
      return drawEdit();
    case "save": {
      if (!sel) return;
      const n = N.get(sel.id);
      if (!n || !editor) return;
      const content = editor.getValue().trim();
      if (!content) return toast("Content is empty.");
      try {
        const res = await api.remember({
          content,
          category: val("#ed-cat"),
          importance: Number(val("#ed-imp")),
          tags: list(val("#ed-tags")),
          entities: list(val("#ed-ents")),
          source: "user",
          supersedes_id: n.id,
        });
        // A supersede mints a new id and may create automatic edges, so the
        // graph is refetched rather than patched locally.
        await ctx.reload(res.id);
        toast(`Saved as ${S.principal}; supersedes ${cut(n.id, 12)}.`);
      } catch (err) {
        failToast(err);
      }
      return;
    }
    case "forget": {
      if (!sel) return;
      const n = N.get(sel.id);
      if (!n) return;
      try {
        await api.forget(n.id);
        // Clear the selection before dropping the node: reducers run during
        // the drop and must not resolve the neighbourhood of a gone node.
        deselect();
        removeNode(n.id);
        ctx.dataChanged();
        toast(`Forgotten by ${S.principal} (soft delete).`);
      } catch (err) {
        failToast(err);
      }
      return;
    }
    case "link": {
      if (sel) startLinkFrom(sel.id);
      return;
    }
    case "link-save": {
      const from = S.linkFrom;
      const to = S.pendingTo;
      if (!from || !to) return;
      const type = val("#ln-type");
      const weight = Number(val("#ln-weight"));
      try {
        const res = await api.link(from, to, type, weight);
        const key = addEdge({
          source: from,
          target: to,
          type,
          weight,
          metadata: res.metadata,
          created_at: new Date().toISOString(),
        });
        S.types.add(type);
        S.linkFrom = null;
        S.pendingTo = null;
        $("#hint").style.display = "none";
        ctx.dataChanged();
        select("edge", key);
        toast(`Link created by ${S.principal}.`);
      } catch (err) {
        failToast(err);
      }
      return;
    }
    case "edge-save": {
      if (!sel) return;
      const e = E.get(sel.id);
      if (!e) return;
      const type = val("#edge-type");
      const weight = Number(val("#edge-weight"));
      if (type === e.type && weight === e.weight) return toast("Nothing changed.");
      try {
        // There is no edge update: replace means unlink + link.
        await api.unlink(e.source, e.target, e.type);
        const res = await api.link(e.source, e.target, type, weight);
        S.sel = null;
        removeEdge(sel.id);
        const key = addEdge({
          source: e.source,
          target: e.target,
          type,
          weight,
          metadata: res.metadata,
          created_at: new Date().toISOString(),
        });
        S.types.add(type);
        ctx.dataChanged();
        select("edge", key);
        toast(`Edge replaced by ${S.principal} (${e.type} → ${type}).`);
      } catch (err) {
        failToast(err);
        await ctx.reload();
      }
      return;
    }
    case "unlink": {
      if (!sel) return;
      const e = E.get(sel.id);
      if (!e) return;
      try {
        await api.unlink(e.source, e.target, e.type);
        deselect();
        removeEdge(sel.id);
        ctx.dataChanged();
        toast(`Link removed by ${S.principal}.`);
      } catch (err) {
        failToast(err);
      }
      return;
    }
  }
}

/* ---- placement: anchor the cards to the selected/hovered element ---- */

interface Anchor {
  x: number;
  y: number;
  r: number;
}

function anchorOf(selId: string, kind: "node" | "edge"): Anchor | null {
  if (kind === "node") {
    if (!graph.hasNode(selId)) return null;
    const d = renderer.getNodeDisplayData(selId);
    if (!d) return null;
    const p = renderer.framedGraphToViewport({ x: d.x, y: d.y });
    return { x: p.x, y: p.y, r: d.size + 6 };
  }
  const e = E.get(selId);
  if (!e || !graph.hasNode(e.source) || !graph.hasNode(e.target)) return null;
  const a = renderer.getNodeDisplayData(e.source);
  const b = renderer.getNodeDisplayData(e.target);
  if (!a || !b) return null;
  const pa = renderer.framedGraphToViewport({ x: a.x, y: a.y });
  const pb = renderer.framedGraphToViewport({ x: b.x, y: b.y });
  return { x: (pa.x + pb.x) / 2, y: (pa.y + pb.y) / 2, r: 10 };
}

function put(el: HTMLElement, at: Anchor): void {
  const W = innerWidth;
  const H = innerHeight;
  const w = el.offsetWidth;
  const h = el.offsetHeight;
  const gap = at.r + 14;
  let x = at.x + gap;
  if (x + w > W - 12) x = at.x - gap - w;
  if (x < 12) x = Math.min(Math.max(12, at.x - w / 2), W - w - 12);
  let y = at.y - h / 2;
  y = Math.min(Math.max(12, y), H - h - 12);
  el.style.left = `${Math.round(x)}px`;
  el.style.top = `${Math.round(y)}px`;
  el.style.right = "auto";
  el.style.bottom = "auto";
}

export function place(): void {
  const hv = hover();
  if (S.hover && hv.style.display === "block") {
    const at = anchorOf(S.hover, "node");
    if (at) put(hv, at);
  }
  const dt = detail();
  if (S.sel && dt.style.display === "block") {
    const at = anchorOf(S.sel.id, S.sel.kind);
    if (at) {
      if (!S.side) put(dt, at);
      ring().style.display = "block";
      ring().style.left = `${Math.round(at.x)}px`;
      ring().style.top = `${Math.round(at.y)}px`;
      ring().style.width = `${Math.round(at.r * 2)}px`;
      ring().style.height = `${Math.round(at.r * 2)}px`;
    } else {
      ring().style.display = "none";
    }
  } else {
    ring().style.display = "none";
  }
}

export function setSideMode(side: boolean): void {
  S.side = side;
  $("#m-node").setAttribute("aria-pressed", String(!side));
  $("#m-side").setAttribute("aria-pressed", String(side));
  detail().classList.toggle("side", side);
  place();
}

export function initCards(c: Ctx): void {
  ctx = c;
  detail().addEventListener("click", (ev) => {
    const b = (ev.target as HTMLElement).closest("button");
    if (!b) return;
    if (b.dataset.node) return select("node", b.dataset.node, true);
    if (b.dataset.act) void onAction(b.dataset.act);
  });
  $("#m-node").addEventListener("click", () => setSideMode(false));
  $("#m-side").addEventListener("click", () => setSideMode(true));
}
