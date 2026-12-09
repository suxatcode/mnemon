// WYSIWYG markdown editing with Milkdown (Crepe preset) and a raw-markdown
// escape hatch. The markdown string is the single source of truth: switching
// modes serializes the current view back into it, and save reads it once.

import { Crepe } from "@milkdown/crepe";
import "@milkdown/crepe/theme/common/style.css";
import "@milkdown/crepe/theme/frame.css";

export class MarkdownEditor {
  private crepe: Crepe | null = null;
  private box: HTMLDivElement;
  private bar: HTMLDivElement;
  private mount: HTMLDivElement;
  private textarea: HTMLTextAreaElement;
  private raw = false;
  private value: string;

  constructor(container: HTMLElement, initial: string) {
    this.value = initial;
    this.box = document.createElement("div");
    this.box.className = "ed-md";
    this.bar = document.createElement("div");
    this.bar.className = "ed-md-bar";
    this.bar.innerHTML = `
      <button type="button" data-mode="wysiwyg" aria-pressed="true">rich</button>
      <button type="button" data-mode="raw" aria-pressed="false">markdown</button>`;
    this.mount = document.createElement("div");
    this.textarea = document.createElement("textarea");
    this.textarea.hidden = true;
    this.textarea.rows = 10;
    this.textarea.style.cssText = "width:100%;border:0;background:none;padding:8px 10px;box-sizing:border-box;font-family:var(--mono);font-size:12px;min-height:140px;resize:vertical";
    this.box.append(this.bar, this.mount, this.textarea);
    container.appendChild(this.box);
    this.bar.addEventListener("click", (ev) => {
      const b = (ev.target as HTMLElement).closest("button");
      if (!b) return;
      void this.setMode(b.dataset.mode === "raw");
    });
  }

  async init(): Promise<void> {
    this.crepe = new Crepe({ root: this.mount, defaultValue: this.value });
    await this.crepe.create();
  }

  private async setMode(raw: boolean): Promise<void> {
    if (raw === this.raw) return;
    if (raw) {
      this.value = this.crepe?.getMarkdown() ?? this.value;
      this.crepe?.destroy();
      this.crepe = null;
      this.textarea.value = this.value;
      this.mount.hidden = true;
      this.textarea.hidden = false;
      this.textarea.focus();
    } else {
      this.value = this.textarea.value;
      this.textarea.hidden = true;
      this.mount.hidden = false;
      await this.init();
    }
    this.raw = raw;
    this.bar.querySelectorAll("button").forEach((b) => b.setAttribute("aria-pressed", String((b.dataset.mode === "raw") === raw)));
  }

  getValue(): string {
    return this.raw ? this.textarea.value : (this.crepe?.getMarkdown() ?? this.value);
  }

  destroy(): void {
    this.crepe?.destroy();
    this.crepe = null;
    this.box.remove();
  }
}
