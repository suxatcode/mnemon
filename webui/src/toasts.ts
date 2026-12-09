import { $, esc } from "./state";

let timer: ReturnType<typeof setTimeout> | undefined;

export function toast(msg: string, mono?: string): void {
  const t = $("#toast");
  t.innerHTML = esc(msg) + (mono ? `<code class="mono">${esc(mono)}</code>` : "");
  t.style.display = "block";
  clearTimeout(timer);
  timer = setTimeout(() => (t.style.display = "none"), 6500);
}
