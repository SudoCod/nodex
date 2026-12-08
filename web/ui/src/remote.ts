// Turns organisations beyond the gateway (from /api/remote-networks) into
// network objects, so they're drawn exactly like local networks: a platform
// with an edge router linked to the internet, and their servers around it.
import { countryName, ownerName, type Device, type DeviceType, type Network, type RemoteHostInfo, type RemoteNetwork } from "./api";

/** A stable, negative id for an organisation (local networks are positive). */
export function remoteNetworkId(key: string): number {
  return -(hash(key) % 1_000_000_000) - 1;
}

/** A stable, negative id for a host. The edge router uses 0. */
function hostId(ip: string): number {
  return -(hash(ip) % 1_000_000_000) - 1;
}

function hash(s: string): number {
  let h = 2166136261;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  return h >>> 0;
}

/** The network's own handle, e.g. "GOOGLE-CLOUD-PLATFORM" from "GOOGLE-CLOUD-PLATFORM - Google LLC". */
function handle(name: string): string {
  const dash = name.indexOf(" - ");
  return dash > 0 ? name.slice(0, dash) : "";
}

export function orgName(g: RemoteNetwork): string {
  return g.company || (g.owner ? ownerName(g.owner) : "Unidentified networks");
}

/** "AS15169, AS396982" (or "AS15169 and 3 more"). */
export function asList(g: RemoteNetwork): string {
  const nets = g.networks ?? (g.owner ? [g.owner] : []);
  if (nets.length <= 3) return nets.map((n) => `AS${n.asn}`).join(", ");
  return `${nets.slice(0, 2).map((n) => `AS${n.asn}`).join(", ")} and ${nets.length - 2} more`;
}

/** One-line description of a host: its role, or what it is and where. */
export function hostTitle(h: RemoteHostInfo): string {
  const what = h.roles?.[0] ?? h.product ?? h.uses?.[0] ?? "Server";
  return h.place ? `${what} · ${h.place.city || h.place.code}` : what;
}

export function isRouter(h: RemoteHostInfo): boolean {
  return !!h.hop || !!h.roles?.some((r) => r === "Your public address" || r.startsWith("Router"));
}

function hostType(h: RemoteHostInfo): DeviceType {
  if (isRouter(h)) return "router";
  return "server";
}

export function remoteToNetwork(g: RemoteNetwork): Network {
  const id = remoteNetworkId(g.key);
  const now = new Date().toISOString();
  const base = (d: Partial<Device>): Device => ({
    id: 0, network_id: id, mac: "", ip: "", hostname: "", vendor: "", name: "", model: "", manufacturer: "",
    services: [], randomized_mac: false, is_self: false, is_gateway: false, first_seen: now, last_seen: now,
    seen_count: 0, type: "server", type_label: "Internet server", connection: "wired", connection_known: false,
    online: true, ...d,
  });
  const edge = base({
    id: 0, is_gateway: true, type: "router", type_label: "Network edge", name: `${orgName(g)} edge`,
    ip: asList(g), online: g.hosts.some((h) => h.online),
  });
  const devices = [edge, ...g.hosts.map((h) => base({
    id: hostId(h.ip), ip: h.ip, hostname: h.hostname ?? "", name: hostTitle(h), type: hostType(h),
    type_label: hostType(h) === "router" ? "Router" : "Internet server",
    first_seen: h.first_seen || now, last_seen: h.last_seen || now, seen_count: h.seen_count, online: h.online,
    services: h.services ?? [],
  }))];
  const country = countryName(g.owner?.country);
  const online = g.hosts.filter((h) => h.online).length;
  return {
    id, fingerprint: g.key, name: orgName(g), ssid: "", subnet: "", gateway_ip: "", gateway_mac: "", dns: [],
    first_seen: now, last_seen: now, scan_count: 0, device_count: devices.length, mode: "active", mode_set_at: now,
    authorized: false, public_ip_at: "", upstream_mode: "passive", upstream_mode_set_at: "", devices, remote: g,
    meta: [(g.networks?.length ?? 0) > 1 ? asList(g) : g.owner ? `AS${g.owner.asn} ${handle(g.owner.name)}`.trim() : "", country, `${online}/${g.hosts.length} in use`].filter(Boolean).join(" · "),
  };
}

/** Finds a host by the device id used for it in the 3D world. */
export function findRemoteHost(n: Network, deviceId: number): RemoteHostInfo | undefined {
  return n.remote?.hosts.find((h) => hostId(h.ip) === deviceId);
}

/** Id of the transit layer's pseudo-network (outside remoteNetworkId's range). */
export const TRANSIT_ID = -1_500_000_000;

/**
 * Takes the routers no organisation could be identified for out of the
 * "unidentified" group, for the transit layer. Unidentified servers stay.
 */
export function splitTransit(groups: RemoteNetwork[]): { platforms: RemoteNetwork[]; transit: RemoteNetwork | null } {
  const platforms: RemoteNetwork[] = [];
  let transit: RemoteNetwork | null = null;
  for (const g of groups) {
    if (g.owner) {
      platforms.push(g);
      continue;
    }
    const routers = g.hosts.filter(isRouter);
    const others = g.hosts.filter((h) => !isRouter(h));
    if (routers.length) transit = { key: "transit", company: "Unidentified routers", hosts: routers };
    if (others.length) platforms.push({ ...g, hosts: others });
  }
  return { platforms, transit };
}

/** The transit layer as a network object (not drawn as a platform). */
export function transitToNetwork(g: RemoteNetwork): Network {
  const n = remoteToNetwork(g);
  const id = TRANSIT_ID;
  return { ...n, id, devices: n.devices.map((d) => ({ ...d, network_id: id, name: d.is_gateway ? d.name : d.name.replace(/^Router (between you and the internet|on the route \(hop \d+\))/, "Unidentified router") })), meta: "Routers on your routes whose owner isn't known" };
}
