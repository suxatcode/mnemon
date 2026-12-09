// Hash routes so a memory can be linked directly: #/node/<id> and
// #/edge/<source>/<target>/<type>. Parsing is pure for testability.

export type Route =
  | { kind: "node"; id: string }
  | { kind: "edge"; source: string; target: string; type: string }
  | null;

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#\/?/, "").split("/").filter(Boolean);
  if (parts[0] === "node" && parts[1]) return { kind: "node", id: parts[1] };
  if (parts[0] === "edge" && parts[1] && parts[2] && parts[3])
    return { kind: "edge", source: parts[1], target: parts[2], type: parts[3] };
  return null;
}

export function nodeHash(id: string): string {
  return `#/node/${id}`;
}

export function onRoute(handler: (r: Route) => void): void {
  addEventListener("hashchange", () => handler(parseRoute(location.hash)));
}
