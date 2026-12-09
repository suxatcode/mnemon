// Search drives node colouring: /v1/recall scores (normalised to the best
// match) become a heat ramp on the graph plus a ranked popup list.

import { api } from "./api";
import { $, N, S, age, esc, title } from "./state";
import { scoreColor } from "./render";
import { toast } from "./toasts";

let seq = 0;
let timer: ReturnType<typeof setTimeout> | undefined;

export function initSearch(onChange: () => void, onPick: (id: string) => void): void {
  const q = $<HTMLInputElement>("#q");
  q.addEventListener("input", () => {
    clearTimeout(timer);
    timer = setTimeout(() => void run(q.value, onChange), 220);
  });
  $("#clear").addEventListener("click", () => {
    q.value = "";
    void run("", onChange);
    q.focus();
  });
  $("#results").addEventListener("click", (ev) => {
    const b = (ev.target as HTMLElement).closest("button");
    if (b?.dataset.id) onPick(b.dataset.id);
  });
}

export function rerun(onChange: () => void): void {
  void run($<HTMLInputElement>("#q").value, onChange);
}

async function run(raw: string, onChange: () => void): Promise<void> {
  const mySeq = ++seq;
  S.q = raw.trim();
  $<HTMLButtonElement>("#clear").hidden = !S.q;
  if (!S.q) {
    S.scores = new Map();
    renderList([]);
    onChange();
    return;
  }
  try {
    const res = await api.recall(S.q, 50);
    if (mySeq !== seq) return; // a newer query is in flight
    const results = (res.results ?? []).filter((r) => N.has(r.id));
    const max = results.reduce((m, r) => Math.max(m, r.score), 0);
    S.scores = new Map(results.map((r) => [r.id, max > 0 ? Math.max(0.08, r.score / max) : 0.5]));
    renderList([...S.scores].sort((a, b) => b[1] - a[1]).slice(0, 8));
    onChange();
  } catch {
    if (mySeq === seq) toast("Search failed.");
  }
}

function renderList(list: Array<[string, number]>): void {
  $("#results").innerHTML = list
    .map(([id, s]) => {
      const n = N.get(id);
      if (!n) return "";
      return `<li><button type="button" data-id="${id}">
        <span><span class="score">${s.toFixed(2)}</span><span class="bar"><i style="width:${Math.round(s * 100)}%;background:${scoreColor(s)}"></i></span></span>
        <span class="rt">${esc(title(n))}</span>
        <span class="rm">${esc(n.category)} · ${age(n.updated_at)}</span></button></li>`;
    })
    .join("");
  $("#nores").style.display = S.q && !list.length ? "block" : "none";
}
