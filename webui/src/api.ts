// Thin client for the mnemon-server /v1 API: bearer token from localStorage,
// envelope unwrapping, and a hook the UI uses to reopen the token gate on 401.

export interface GraphNode {
  id: string;
  content: string;
  category: string;
  importance: number;
  tags: string[];
  entities: string[];
  source: string;
  owner_principal: string;
  layer: string;
  access_count: number;
  created_at: string;
  updated_at: string;
}

export interface GraphEdge {
  source: string;
  target: string;
  type: string;
  weight: number;
  metadata: Record<string, string> | null;
  created_at: string;
}

export interface GraphResponse {
  nodes: GraphNode[];
  edges: GraphEdge[];
  stats: { node_count: number; edge_count: number; edge_rows: number };
}

export interface RecallResult {
  id: string;
  content: string;
  category: string;
  importance: number;
  score: number;
  owner_principal: string;
}

export interface RememberResult {
  id: string;
  action: "added" | "updated" | "skipped";
  replaced_id?: string;
  created_at?: string;
  owner_principal?: string;
}

interface Envelope<T> {
  result?: T;
  text?: string;
  warnings?: string[];
  error?: string;
}

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

const TOKEN_KEY = "mnemon.token";
const PRINCIPAL_KEY = "mnemon.principal";

export function getToken(): string | null {
  try {
    return localStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

export function setToken(token: string): void {
  try {
    localStorage.setItem(TOKEN_KEY, token.trim());
  } catch {
    /* private mode: the token then lives for this page only */
  }
}

export function clearToken(): void {
  try {
    localStorage.removeItem(TOKEN_KEY);
    localStorage.removeItem(PRINCIPAL_KEY);
  } catch {
    /* ignore */
  }
}

export async function passwordAuth(path: "/oauth/login" | "/oauth/register", email: string, password: string): Promise<string> {
  const resp = await fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email, password }),
  });
  const body = (await resp.json().catch(() => ({}))) as { principal?: string; error?: string };
  if (!resp.ok) throw new ApiError(body.error ?? "sign-in failed", resp.status);
  return body.principal ?? email;
}

export async function exchangeCode(code: string, verifier: string, redirectURI: string): Promise<{ access_token: string; principal: string }> {
  const resp = await fetch("/oauth/token", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      grant_type: "authorization_code",
      code,
      code_verifier: verifier,
      client_id: "mnemon-web",
      redirect_uri: redirectURI,
    }),
  });
  const body = (await resp.json().catch(() => ({}))) as { access_token?: string; principal?: string; error?: string };
  if (!resp.ok || !body.access_token) throw new ApiError(body.error ?? "token exchange failed", resp.status);
  return { access_token: body.access_token, principal: body.principal ?? "" };
}

export function getPrincipal(): string {
  try {
    return localStorage.getItem(PRINCIPAL_KEY) ?? "";
  } catch {
    return "";
  }
}

export function setPrincipal(principal: string): void {
  try {
    localStorage.setItem(PRINCIPAL_KEY, principal);
  } catch {
    /* private mode */
  }
}

export type UnauthorizedHandler = () => void;
let onUnauthorized: UnauthorizedHandler = () => {};
export function setUnauthorizedHandler(fn: UnauthorizedHandler): void {
  onUnauthorized = fn;
}

async function call<T>(path: string, body: unknown): Promise<T> {
  const token = getToken();
  const resp = await fetch(path, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Mnemon-Agent": "web-ui",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
    },
    body: JSON.stringify(body ?? {}),
  });
  let env: Envelope<T> = {};
  try {
    env = (await resp.json()) as Envelope<T>;
  } catch {
    /* non-JSON error body */
  }
  if (resp.status === 401) {
    onUnauthorized();
    throw new ApiError(env.error ?? "unauthorized", 401);
  }
  if (!resp.ok) {
    throw new ApiError(env.error ?? `request failed (${resp.status})`, resp.status);
  }
  if (env.error) {
    throw new ApiError(env.error, resp.status);
  }
  return env.result as T;
}

export const api = {
  graph: (edgeTypes?: string[]) =>
    call<GraphResponse>("/v1/graph", edgeTypes?.length ? { edge_types: edgeTypes } : {}),
  recall: (query: string, limit = 50) =>
    call<{ results: RecallResult[] | null }>("/v1/recall", { query, limit }),
  remember: (req: {
    content: string;
    category: string;
    importance: number;
    tags: string;
    entities: string;
    source: string;
    supersedes_id?: string;
  }) => call<RememberResult>("/v1/remember", req),
  forget: (id: string) => call<{ id: string; status: string }>("/v1/forget", { id }),
  link: (source_id: string, target_id: string, type: string, weight: number) =>
    call<{ status: string; metadata: Record<string, string> }>("/v1/link", {
      source_id,
      target_id,
      type,
      weight,
    }),
  unlink: (source_id: string, target_id: string, type: string) =>
    call<{ status: string }>("/v1/unlink", { source_id, target_id, type }),
  status: () => call<{ principal: string; total_insights: number }>("/v1/status", {}),
};
