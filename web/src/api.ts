export type State =
  | "not-installed"
  | "setup-pending"
  | "progressing"
  | "healthy"
  | "failed"
  | "paused"
  | "uninstalling"
  | "deleting-data";

export interface Release {
  version: number;
  status: string;
  chartVersion: string;
  appVersion: string;
  deployed: string;
}

export interface App {
  id: string;
  name: string;
  description: string;
  category: string;
  icon?: string;
  links?: { name: string; url: string }[];
  state: State;
  message?: string;
  retained: boolean;
  inCatalog: boolean;
  history?: Release[];
}

export interface Values {
  overrides: string;
  overridesVersion: string;
  secrets: string;
  secretsVersion: string;
}

export interface StoredValues extends Values {
  defaults: string;
}

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api/${path}`, {
    method,
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new ApiError(res.status, data?.error ?? `Request failed (${res.status})`);
  return data as T;
}

const at = (id: string, rest = "") => `apps/${encodeURIComponent(id)}${rest}`;

export const api = {
  login: (password: string) => call("POST", "login", { password }),
  logout: () => call("POST", "logout"),
  apps: () => call<App[]>("GET", "apps"),
  catalog: () => call<{ revision: string; problem: string }>("GET", "catalog"),
  install: (id: string, values?: Values) => call("POST", at(id), { values }),
  uninstall: (id: string) => call("DELETE", at(id)),
  deleteData: (id: string) => call("DELETE", at(id, "/data")),
  reconcile: (id: string) => call("POST", at(id, "/reconcile")),
  values: (id: string) => call<StoredValues>("GET", at(id, "/values")),
  saveValues: (id: string, v: Values) => call<StoredValues>("PUT", at(id, "/values"), v),
};
