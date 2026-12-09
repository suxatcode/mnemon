import { describe, expect, it } from "vitest";
import { nodeHash, parseRoute } from "./router";

describe("parseRoute", () => {
  it("parses node links", () => {
    expect(parseRoute("#/node/abc-123")).toEqual({ kind: "node", id: "abc-123" });
    expect(parseRoute(nodeHash("x"))).toEqual({ kind: "node", id: "x" });
  });
  it("parses edge links", () => {
    expect(parseRoute("#/edge/a/b/causal")).toEqual({ kind: "edge", source: "a", target: "b", type: "causal" });
  });
  it("rejects junk", () => {
    expect(parseRoute("")).toBeNull();
    expect(parseRoute("#/")).toBeNull();
    expect(parseRoute("#/node/")).toBeNull();
    expect(parseRoute("#/edge/a/b")).toBeNull();
    expect(parseRoute("#/what/ever")).toBeNull();
  });
});
