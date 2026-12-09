// Types and requests for the Nodex agent API.

export type DeviceType =
  | "router" | "access_point" | "laptop" | "desktop" | "phone" | "tablet" | "tv"
  | "printer" | "speaker" | "camera" | "console" | "nas" | "iot" | "server" | "unknown";

export type Connection = "wifi" | "wired" | "uplink" | "unknown";

export interface Device {
  id: number;
  network_id: number;
  mac: string;
  ip: string;
  hostname: string;
  vendor: string;
  /** What the device announced about itself (mDNS / UPnP). */
  name: string;
  model: string;
  manufacturer: string;
  services: string[];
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
  /** What Nodex may do beyond this network's gateway (route tracing); "passive" by default. */
  upstream_mode: UpstreamMode;
  upstream_mode_set_at: string;
  /** The router's public (upstream) address, as it reported over UPnP. */
  public_ip?: string;
  nat?: NatKind;
  public_ip_at: string;
  /** Set for organisations beyond the gateway, drawn like networks (client-side only). */
  remote?: RemoteNetwork;
  /** Text under the platform name, for remote networks. */
  meta?: string;
  /** Who owns the router's public address: usually the internet provider. */
  public_owner?: Owner;
  devices: Device[];
}

/** "" = the router has a public address. */
export type NatKind = "" | "carrier_nat" | "double_nat";

export const natLabel: Record<NatKind, string> = {
  "": "Public address on the router",
  carrier_nat: "Carrier-grade NAT: your provider shares one public address between customers",
  double_nat: "Double NAT: the router sits behind another router",
};

export type AddressKind = "this_computer" | "local" | "private" | "carrier_nat" | "public" | "unknown";

export interface Resolver {
  ip: string;
  kind: AddressKind;
  gateway?: boolean;
  owner?: Owner;
}

export interface Tunnel {
  name: string;
  kind: "vpn" | "tailscale" | "zerotier" | "virtual" | "other";
  addresses: string[];
}

export interface Upstream {
  resolvers: Resolver[];
  tunnels: Tunnel[];
}

export type NetworkMode = "" | "active" | "passive" | "ignored";
export type UpstreamMode = "active" | "passive";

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
  upstream_mode: UpstreamMode;
  sweep: SweepStatus;
  scanning: boolean;
  current_network_id: number;
  connection: Connectivity | null;
  last_scan: string;
  last_error?: string;
  /** null until the agreement is accepted. */
  upstream: Upstream | null;
  /** The user chose to record the internet hosts this computer talks to. */
  record_connections: boolean;
}

/** Who owns a public address (from the offline address-owner database). */
export interface Owner {
  asn: number;
  name: string;
  country?: string;
}

/** "CLOUDFLARENET - Cloudflare, Inc." → "Cloudflare, Inc.". */
export function ownerName(o: Owner): string {
  const dash = o.name.indexOf(" - ");
  return dash > 0 ? o.name.slice(dash + 3) : o.name;
}

/** "CLOUDFLARENET - Cloudflare, Inc." → "Cloudflare, Inc. (AS13335, US)". */
export function ownerLabel(o: Owner | undefined | null): string {
  if (!o) return "";
  return `${ownerName(o)} (AS${o.asn}${o.country ? `, ${o.country}` : ""})`;
}

export interface Place {
  code: string;
  city: string;
  country?: string;
}

/** An address beyond the gateway with everything identified about it. */
export interface RemoteHostInfo {
  ip: string;
  hostname?: string;
  services?: string[];
  roles?: string[];
  hop?: number;
  rtt_ms?: number;
  /** Routers (in order) on the learned route to this host. */
  route?: string[];
  networks: number[];
  /** The company network (AS) this address belongs to. */
  network?: Owner;
  product?: string;
  uses?: string[];
  place?: Place;
  first_seen: string;
  last_seen: string;
  seen_count: number;
  online: boolean;
}

/** A step between two routers on learned routes; "gateway:<id>" is a local router. */
export interface RemoteLink {
  from: string;
  to: string;
  count: number;
}

export interface RemoteMap {
  networks: RemoteNetwork[];
  links: RemoteLink[];
}

/** An organisation's network and the hosts of it Nodex knows. */
export interface RemoteNetwork {
  key: string;
  /** The company, e.g. "Google LLC"; one platform per company. */
  company?: string;
  /** The company's network with the most known hosts. */
  owner?: Owner;
  /** All of the company's networks (AS numbers) seen. */
  networks?: Owner[];
  hosts: RemoteHostInfo[];
}

const regionNames = new Intl.DisplayNames(["en"], { type: "region" });
/** "GB" → "United Kingdom". */
export function countryName(code?: string): string {
  if (!code) return "";
  try {
    return regionNames.of(code) ?? code;
  } catch {
    return code;
  }
}

export interface PathHop {
  hop: number;
  /** "" when this hop didn't answer. */
  ip: string;
  rtt_ms: number;
  owner?: Owner;
}

export interface RoutePath {
  target: string;
  reached: boolean;
  at: string;
  hops: PathHop[];
}

export interface RemoteHost {
  id: number;
  network_id: number;
  ip: string;
  hostname: string;
  /** Remote ports this computer connected to ("443"), or "in:22" for connections to this computer. */
  services: string[];
  first_seen: string;
  last_seen: string;
  seen_count: number;
  owner?: Owner;
}

const portNames: Record<string, string> = {
  "21": "FTP", "22": "SSH", "25": "SMTP", "53": "DNS", "80": "HTTP", "110": "POP3", "143": "IMAP",
  "443": "HTTPS", "465": "SMTP (TLS)", "587": "SMTP", "853": "DNS over TLS", "993": "IMAP (TLS)",
  "995": "POP3 (TLS)", "1194": "OpenVPN", "3389": "Remote Desktop", "5222": "XMPP", "5228": "Google push",
  "5223": "Apple push", "8080": "HTTP", "8443": "HTTPS",
};

/** "443" → "HTTPS"; "in:22" → "SSH to this computer". */
export function portLabel(s: string): string {
  if (s.startsWith("in:")) {
    const p = s.slice(3);
    return `${portNames[p] ?? `port ${p}`} to this computer`;
  }
  return portNames[s] ?? `port ${s}`;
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

export interface ActivityLine {
  id: number;
  at: string;
  op: string;
  level: "info" | "detail" | "ok" | "warn";
  text: string;
  /** Packets or requests this step sent on the network. */
  sent?: number;
}

export interface LiveMessage {
  type: string;
  network_id?: number;
  detail?: string;
  line?: ActivityLine;
  at: string;
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { "X-Nodex": "1", "Content-Type": "application/json", ...(init.headers ?? {}) },
  });
  if (res.status === 401 && path !== "/api/login") {
    // Signed out (session ended or the token was reset): back to sign-in.
    location.replace("/");
    throw new Error("sign in required");
  }
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  if (res.status === 202 || res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export const api = {
  graph: () => request<Graph>("/api/graph"),
  status: () => request<Status>("/api/status"),
  events: (networkId: number, limit = 30) =>
    request<NodexEvent[]>(`/api/networks/${networkId}/events?limit=${limit}`),
  scan: () => request<void>("/api/scan", { method: "POST" }),
  consent: () => request<Consent>("/api/consent"),
  session: () => request<{ required: boolean; signed_in: boolean }>("/api/session"),
  logout: () => request<void>("/api/logout", { method: "POST" }),
  activity: (after = 0) => request<ActivityLine[]>(`/api/activity?after=${after}`),
  accept: (version: string) =>
    request<Consent>("/api/consent", {
      method: "POST",
      body: JSON.stringify({ version, terms: true, authorized_use: true, privacy: true }),
    }),
  withdraw: () => request<Consent>("/api/consent", { method: "DELETE" }),
  setMode: (networkId: number, mode: Exclude<NetworkMode, "">, authorized: boolean) =>
    request<Network>(`/api/networks/${networkId}/mode`, { method: "PUT", body: JSON.stringify({ mode, authorized }) }),
  remoteNetworks: () => request<RemoteMap>("/api/remote-networks"),
  path: (networkId: number) => request<RoutePath>(`/api/networks/${networkId}/path`),
  remoteHosts: (networkId: number, limit = 100) =>
    request<RemoteHost[]>(`/api/networks/${networkId}/remote-hosts?limit=${limit}`),
  setRecordConnections: (enabled: boolean) =>
    request<{ enabled: boolean }>("/api/settings/record-connections", { method: "PUT", body: JSON.stringify({ enabled }) }),
  setUpstreamMode: (networkId: number, mode: UpstreamMode, acknowledged: boolean) =>
    request<Network>(`/api/networks/${networkId}/upstream-mode`, { method: "PUT", body: JSON.stringify({ mode, acknowledged }) }),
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

const serviceLabels: Record<string, string> = {
  "_airplay._tcp": "AirPlay",
  "_raop._tcp": "AirPlay audio",
  "_googlecast._tcp": "Google Cast",
  "_ipp._tcp": "Printing (IPP)",
  "_ipps._tcp": "Printing (IPP over TLS)",
  "_printer._tcp": "Printing (LPD)",
  "_pdl-datastream._tcp": "Printing (raw)",
  "_scanner._tcp": "Scanning",
  "_uscan._tcp": "Scanning",
  "_hap._tcp": "HomeKit",
  "_matter._tcp": "Matter",
  "_matterc._udp": "Matter (setup)",
  "_spotify-connect._tcp": "Spotify Connect",
  "_sonos._tcp": "Sonos",
  "_smb._tcp": "File sharing (SMB)",
  "_afpovertcp._tcp": "File sharing (AFP)",
  "_adisk._tcp": "Time Machine",
  "_ssh._tcp": "SSH",
  "_sftp-ssh._tcp": "SFTP",
  "_rfb._tcp": "Screen sharing",
  "_http._tcp": "Web page",
  "_https._tcp": "Web page (HTTPS)",
  "_companion-link._tcp": "Apple Continuity",
  "_device-info._tcp": "Device info",
  "_workstation._tcp": "Workstation",
  "_rtsp._tcp": "Video stream",
  "_androidtvremote2._tcp": "Android TV remote",
  "_amzn-wplay._tcp": "Fire TV",
  "upnp:MediaRenderer": "Media player (UPnP)",
  "upnp:MediaServer": "Media server (UPnP)",
  "upnp:InternetGatewayDevice": "Internet gateway (UPnP)",
  "upnp:WLANAccessPointDevice": "Wi-Fi access point (UPnP)",
  "upnp:Printer": "Printer (UPnP)",
};

/** A readable name for an announced service. */
export function serviceLabel(s: string): string {
  if (serviceLabels[s]) return serviceLabels[s];
  if (s.startsWith("upnp:")) return `${s.slice(5)} (UPnP)`;
  return s.replace(/^_/, "").replace(/\._(tcp|udp)$/, "");
}

export function isSet(iso: string | undefined): boolean {
  return !!iso && !iso.startsWith("0001");
}

export function displayName(d: Device): string {
  if (d.is_self && d.hostname) return d.hostname;
  if (d.name) return d.name;
  if (d.hostname) return d.hostname.replace(/\.(lan|local|home|localdomain)$/i, "");
  if (d.is_gateway) return "Gateway";
  if (d.vendor) return d.vendor.replace(/,?\s+(inc\.?|corporation|corp\.?|co\.?,? ?ltd\.?|ltd\.?|llc|gmbh)$/i, "");
  return d.type_label;
}
