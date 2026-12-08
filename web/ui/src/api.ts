// Types and requests for the Nodex agent API.

export type DeviceType =
  | "router" | "access_point" | "laptop" | "desktop" | "phone" | "tablet" | "tv"
  | "printer" | "speaker" | "camera" | "console" | "nas" | "iot" | "unknown";

export type Connection = "wifi" | "wired" | "uplink" | "unknown";

export interface Device {
  id: number;
  network_id: number;
  mac: string;
  ip: string;
  hostname: string;
  vendor: string;
  randomized_mac: boolean;
  is_self: boolean;
  is_gateway: boolean;
  first_seen: string;
  last_seen: string;
  seen_count: number;
  type: DeviceType;
  type_label: string;
  connection: Connection;
  connection_known: boolean;
  /** Seen recently enough (within a sweep cycle) to count as present. */
  online: boolean;
}

export interface Network {
  id: number;
  fingerprint: string;
  name: string;
  ssid: string;
  subnet: string;
  gateway_ip: string;
  gateway_mac: string;
  dns: string[];
  first_seen: string;
  last_seen: string;
  scan_count: number;
  device_count: number;
  /** "" = waiting for the user's decision. */
  mode: NetworkMode;
  mode_set_at: string;
  /** The user confirmed they own the network or have permission to scan it. */
  authorized: boolean;
  devices: Device[];
}

export type NetworkMode = "" | "active" | "passive" | "ignored";

export interface Consent {
  version: string;
  accepted: boolean;
  accepted_version?: string;
  accepted_at?: string;
  forced_passive: boolean;
}

export interface Connectivity {
  interface: string;
  mac: string;
  ip: string;
  gateway: string;
  dns: string[] | null;
  ssid: string;
}

export interface SweepStatus {
  active: boolean;
  done: number;
  total: number;
  probes: number;
  rate: number;
  last_pass: string;
  next_pass: string;
}

export interface Status {
  /** The agent was started with -passive. */
  passive: boolean;
  agreement_accepted: boolean;
  current_mode: NetworkMode;
  sweep: SweepStatus;
  scanning: boolean;
  current_network_id: number;
  connection: Connectivity | null;
  last_scan: string;
  last_error?: string;
}

export interface Graph {
  status: Status;
  networks: Network[];
}

export interface NodexEvent {
  id: number;
  network_id: number;
  device_id?: number;
  kind: string;
  detail: string;
  at: string;
}

export interface LiveMessage {
  type: string;
  network_id?: number;
  detail?: string;
  at: string;
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { "X-Nodex": "1", "Content-Type": "application/json", ...(init.headers ?? {}) },
  });
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  if (res.status === 202 || res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export const api = {
  graph: () => request<Graph>("/api/graph"),
  events: (networkId: number, limit = 30) =>
    request<NodexEvent[]>(`/api/networks/${networkId}/events?limit=${limit}`),
  scan: () => request<void>("/api/scan", { method: "POST" }),
  consent: () => request<Consent>("/api/consent"),
  accept: (version: string) =>
    request<Consent>("/api/consent", {
      method: "POST",
      body: JSON.stringify({ version, terms: true, authorized_use: true, privacy: true }),
    }),
  withdraw: () => request<Consent>("/api/consent", { method: "DELETE" }),
  setMode: (networkId: number, mode: Exclude<NetworkMode, "">, authorized: boolean) =>
    request<Network>(`/api/networks/${networkId}/mode`, { method: "PUT", body: JSON.stringify({ mode, authorized }) }),
  forget: (networkId: number) => request<void>(`/api/networks/${networkId}`, { method: "DELETE" }),
  rename: (networkId: number, name: string) =>
    request<Network>(`/api/networks/${networkId}`, { method: "PATCH", body: JSON.stringify({ name }) }),
  stream: (onMessage: (m: LiveMessage) => void, onOpen: () => void) => {
    const es = new EventSource("/api/stream");
    es.onmessage = (e) => onMessage(JSON.parse(e.data) as LiveMessage);
    es.onopen = onOpen;
    return es;
  },
};

/** Whether a device counts as present; decided by the agent. */
export function isOnline(d: Device, _n?: Network): boolean {
  return d.online;
}

export function isSet(iso: string | undefined): boolean {
  return !!iso && !iso.startsWith("0001");
}

export function displayName(d: Device): string {
  if (d.is_self && d.hostname) return d.hostname;
  if (d.hostname) return d.hostname.replace(/\.(lan|local|home|localdomain)$/i, "");
  if (d.is_gateway) return "Gateway";
  if (d.vendor) return d.vendor.replace(/,?\s+(inc\.?|corporation|corp\.?|co\.?,? ?ltd\.?|ltd\.?|llc|gmbh)$/i, "");
  return d.type_label;
}
