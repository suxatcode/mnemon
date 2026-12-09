import { marked } from "marked";
import DOMPurify from "dompurify";

// Raw HTML in memory content is dropped before parsing and the output is
// sanitized: everything in the store was written by someone else.
marked.use({ renderer: { html: () => "" } });

export function md(src: string): string {
  const html = marked.parse(src, { async: false });
  return DOMPurify.sanitize(html, { USE_PROFILES: { html: true } });
}
