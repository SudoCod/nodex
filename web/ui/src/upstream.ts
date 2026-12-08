// Loads what lies beyond the current network's gateway and groups it for
// the 3D upstream map and its details panel.
import { api, ownerName, type Graph, type RemoteHost, type RoutePath } from "./api";
import type { OwnerGroup, UpstreamData } from "./scene/upstream";

export interface UpstreamState {
  data: UpstreamData;
  path: RoutePath | null;
  hosts: Map<string, RemoteHost[]>; // by group key
}

let lastKey = "";
let lastLoad = 0;
let state: UpstreamState | null = null;

/** Returns fresh upstream data for the current network, reloading at most every 30 s. */
export async function loadUpstream(graph: Graph, force = false): Promise<UpstreamState | null> {
  const s = graph.status;
  const n = graph.networks.find((x) => x.id === s.current_network_id);
  if (!s.agreement_accepted || !n || !n.mode || n.mode === "ignored") {
    state = null;
    return null;
  }
  const key = `${n.id}:${n.public_ip ?? ""}:${s.record_connections}`;
  if (!force && key === lastKey && Date.now() - lastLoad < 30_000 && state) return state;
  lastKey = key;
  lastLoad = Date.now();

  const [path, hosts] = await Promise.all([
    api.path(n.id).catch(() => null),
    s.record_connections ? api.remoteHosts(n.id, 300).catch(() => []) : Promise.resolve([] as RemoteHost[]),
  ]);
  const byGroup = new Map<string, RemoteHost[]>();
  const groups = new Map<string, OwnerGroup>();
  for (const h of hosts) {
    const gk = h.owner ? `as:${h.owner.asn}` : `ip:${h.ip}`;
    const g = groups.get(gk) ?? { key: gk, owner: h.owner, label: h.owner ? ownerName(h.owner) : h.hostname || h.ip, hosts: 0 };
    g.hosts++;
    groups.set(gk, g);
    byGroup.set(gk, [...(byGroup.get(gk) ?? []), h]);
  }
  state = {
    path,
    hosts: byGroup,
    data: {
      networkId: n.id,
      gatewayIP: n.gateway_ip,
      publicIP: n.public_ip || undefined,
      provider: n.public_owner,
      hops: path?.hops ?? [],
      target: path?.target ?? "",
      reached: path?.reached ?? false,
      resolvers: s.upstream?.resolvers ?? [],
      groups: [...groups.values()].sort((a, b) => b.hosts - a.hosts),
    },
  };
  return state;
}

export function upstreamState(): UpstreamState | null {
  return state;
}
