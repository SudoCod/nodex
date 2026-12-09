// The details panel shown when something in the world is clicked.
import { api, countryName, displayName, isOnline, isSet, natLabel, ownerLabel, portLabel, serviceLabel, type Owner, type AddressKind, type Device, type Graph, type Network, type Tunnel } from "./api";
import { ago, h, when } from "./dom";
import type { Selection } from "./scene/world";
import { asList, findRemoteHost, hostTitle, isRouter } from "./remote";
import { colors, hex, typeColor, typeName, typeOrder } from "./theme";

export interface PanelActions {
  focus(selection: Selection): void;
  select(selection: Selection): void;
  renamed(): void;
  changeMode(network: Network): void;
  changeUpstreamMode(network: Network): void;
  forgotten(): void;
}

const connectionText: Record<string, string> = {
  wifi: "Wi-Fi",
  wired: "Ethernet cable",
  uplink: "Internet uplink",
  unknown: "Unknown",
};

function kind(label: string, color: number): HTMLElement {
  return h("span", { class: "kind", style: `color:${hex(color)}` }, h("i", { style: `background:${hex(color)}` }), label);
}

function facts(rows: [string, Node | string | null | undefined][]): HTMLElement {
  const dl = h("dl", { class: "facts" });
  for (const [k, v] of rows) {
    if (v === null || v === undefined || v === "") continue;
    dl.append(h("dt", {}, k), h("dd", {}, v));
  }
  return dl;
}

const mono = (s: string) => h("span", { class: "mono" }, s);

function copyButton(text: string, label: string): HTMLElement {
  const btn = h("button", {
    class: "ghost",
    type: "button",
    onclick: () => {
      void navigator.clipboard?.writeText(text);
      btn.textContent = "Copied";
      setTimeout(() => (btn.textContent = label), 1200);
    },
  }, label);
  return btn;
}

export function devicePanel(d: Device, n: Network, actions: PanelActions): HTMLElement {
  const online = isOnline(d, n);
  const color = typeColor[d.type];
  const tags: string[] = [];
  if (d.is_self) tags.push("This computer");
  if (d.is_gateway) tags.push("Gateway");
  if (d.randomized_mac) tags.push("Private MAC");

  const conn = d.connection;
  return h("div", {},
    kind(d.type_label || typeName[d.type], color),
    h("h2", {}, displayName(d)),
    h("div", { class: "sub" }, [d.model || d.vendor, d.hostname && d.hostname !== displayName(d) ? d.hostname : ""].filter(Boolean).join(" · ") || "No vendor or hostname yet"),
    h("div", { class: "pills" },
      h("span", { class: `pill ${online ? "online" : "offline"}` }, h("span", { class: "dot" }), online ? "Online" : `Offline · seen ${ago(d.last_seen)}`),
      h("span", { class: `pill ${conn}` }, `${connectionText[conn]}${d.connection_known || conn === "unknown" ? "" : " (likely)"}`),
      ...tags.map((t) => h("span", { class: "pill" }, t)),
    ),
    facts([
      ["IP address", mono(d.ip)],
      ["MAC address", mono(d.mac)],
      ["Vendor", d.vendor || (d.randomized_mac ? "Hidden (randomized address)" : "Unknown")],
      ["Hostname", d.hostname || "—"],
      ["Announced name", d.name || null],
      ["Model", d.model || null],
      ["Manufacturer", d.manufacturer || null],
      ["Device type", `${typeName[d.type]} (best guess)`],
      ["Connection", `${connectionText[conn]}${d.connection_known ? "" : conn === "unknown" ? "" : " — guessed from type"}`],
      ["Network", n.name],
      ["First seen", when(d.first_seen)],
      ["Last seen", `${when(d.last_seen)} (${ago(d.last_seen)})`],
      ["Times seen", String(d.seen_count)],
    ]),
    d.services.length ? h("h3", {}, "Services it announces") : null,
    d.services.length ? h("div", { class: "pills" }, ...d.services.map((s) => h("span", { class: "pill", title: s }, serviceLabel(s)))) : null,
    d.name || d.model || d.services.length
      ? h("p", { class: "note" }, "Name, model and services are what the device announced about itself on the network (mDNS / UPnP).")
      : null,
    d.randomized_mac ? h("p", { class: "note" },
      "This device uses a private (randomized) MAC address, a privacy feature of modern phones and laptops. It hides the manufacturer and can change between networks.") : null,
    h("div", { class: "actions" },
      copyButton(d.ip, "Copy IP"),
      copyButton(d.mac, "Copy MAC"),
      h("button", { class: "ghost", type: "button", onclick: () => actions.focus({ kind: "network", networkId: n.id }) }, "Show network"),
    ),
  );
}

export function networkPanel(n: Network, current: boolean, actions: PanelActions): HTMLElement {
  const online = n.devices.filter((d) => isOnline(d, n));
  const counts = new Map<string, number>();
  for (const d of n.devices) counts.set(d.type, (counts.get(d.type) ?? 0) + 1);
  const max = Math.max(1, ...counts.values());
  const gateway = n.devices.find((d) => d.is_gateway);
  const wifiCount = n.devices.filter((d) => d.connection === "wifi").length;
  const wiredCount = n.devices.filter((d) => d.connection === "wired").length;

  const rename = h("button", {
    type: "button",
    onclick: async () => {
      const name = prompt("Name this network", n.name)?.trim();
      if (!name) return;
      await api.rename(n.id, name);
      actions.renamed();
    },
  }, "Rename");

  const timeline = h("ul", { class: "timeline" }, h("li", { class: "note" }, "Loading…"));
  api.events(n.id, 25).then((events) => {
    timeline.replaceChildren(...(events.length
      ? events.map((e) => h("li", {}, h("time", {}, `${when(e.at)} · ${ago(e.at)}`), e.detail))
      : [h("li", { class: "note" }, "Nothing has changed yet.")]));
  }).catch(() => timeline.replaceChildren(h("li", { class: "note" }, "Could not load activity.")));

  return h("div", {},
    kind(current ? "Current network" : "Known network", 0x38e1ff),
    h("h2", {}, n.name, rename),
    h("div", { class: "sub" }, n.ssid ? `Wi-Fi “${n.ssid}”` : "Wired network"),
    h("div", { class: "pills" },
      h("span", { class: "pill online" }, h("span", { class: "dot" }), `${online.length} online`),
      h("span", { class: "pill" }, `${n.devices.length} known devices`),
      wifiCount ? h("span", { class: "pill wifi" }, `${wifiCount} Wi-Fi`) : null,
      wiredCount ? h("span", { class: "pill wired" }, `${wiredCount} wired`) : null,
    ),
    facts([
      ["Subnet", mono(n.subnet)],
      ["Gateway", mono(n.gateway_ip)],
      ["Gateway MAC", n.gateway_mac ? mono(n.gateway_mac) : null],
      ["Router vendor", gateway?.vendor],
      ["DNS", n.dns.length ? mono(n.dns.join(", ")) : null],
      ["Public address", n.public_ip ? mono(n.public_ip) : null],
      ["Provider", ownerLabel(n.public_owner) || null],
      ["Internet", n.public_ip ? natLabel[n.nat ?? ""] : null],
      ["First joined", when(n.first_seen)],
      ["Last seen", `${when(n.last_seen)} (${ago(n.last_seen)})`],
      ["Scans", String(n.scan_count)],
      ["Fingerprint", mono(n.fingerprint)],
    ]),
    h("h3", {}, "Devices by type"),
    h("div", { class: "breakdown" },
      ...[...typeOrder, "router" as const].filter((t) => counts.has(t)).map((t) => {
        const c = counts.get(t)!;
        const color = hex(typeColor[t]);
        return h("div", { class: "row" },
          h("span", {}, typeName[t]),
          h("div", { class: "track" }, h("span", { style: `width:${(c / max) * 100}%;background:${color};box-shadow:0 0 8px ${color}` })),
          h("span", { class: "n" }, String(c)),
        );
      }),
    ),
    h("h3", {}, "Discovery mode"),
    modeSection(n, actions),
    upstreamModeSection(n, actions),
    gateway ? h("div", { class: "actions", style: "margin-top:14px" },
      h("button", { class: "ghost", type: "button", onclick: () => actions.select({ kind: "device", networkId: n.id, deviceId: gateway.id }) }, "Inspect router"),
    ) : null,
    h("h3", {}, "Activity"),
    timeline,
  );
}

const modeText: Record<string, [string, string]> = {
  "": ["Waiting for your decision", "Nodex records nothing on this network until you choose what it may do."],
  active: ["Learning actively", "Reads this computer's network tables and slowly probes quiet addresses."],
  passive: ["Passive", "Sends nothing. Only reads what this computer already knows about the network."],
  ignored: ["Not monitored", "Nodex keeps nothing about this network's devices."],
};

function upstreamModeSection(n: Network, actions: PanelActions): HTMLElement | null {
  if (n.mode === "" || n.mode === "ignored") return null;
  const active = n.upstream_mode === "active";
  return h("div", { class: `mode-box ${active ? "active" : "passive"}` },
    h("div", { class: "mode-title" }, active ? "Beyond the gateway: learning routes" : "Beyond the gateway: passive"),
    h("p", {}, active
      ? "Slowly traces routes past your router, one probe per step, to learn what lies between you and the hosts you use."
      : "Sends nothing past your router. Shows only what this computer already knows about the hosts it connects to."),
    n.upstream_mode_set_at && !n.upstream_mode_set_at.startsWith("0001") && !n.upstream_mode_set_at.startsWith("1970")
      ? h("p", { class: "note" }, `Chosen on ${when(n.upstream_mode_set_at)}.`)
      : null,
    h("div", { class: "actions" },
      h("button", { class: "ghost", type: "button", onclick: () => actions.changeUpstreamMode(n) }, "Change beyond-the-gateway mode")),
  );
}

function modeSection(n: Network, actions: PanelActions): HTMLElement {
  const [title, text] = modeText[n.mode];
  return h("div", { class: `mode-box ${n.mode || "pending"}` },
    h("div", { class: "mode-title" }, title),
    h("p", {}, text),
    n.mode && n.mode_set_at && !n.mode_set_at.startsWith("0001")
      ? h("p", { class: "note" },
          n.mode === "active" && n.authorized
            ? `You confirmed on ${when(n.mode_set_at)} that you own this network or have permission to scan it.`
            : `Chosen on ${when(n.mode_set_at)}.`)
      : null,
    h("div", { class: "actions" },
      h("button", { class: "ghost", type: "button", onclick: () => actions.changeMode(n) }, n.mode ? "Change local mode" : "Decide now"),
      h("button", {
        class: "ghost danger",
        type: "button",
        onclick: async () => {
          if (!confirm(`Forget ${n.name}? This deletes everything Nodex recorded about it, including your decision. If you connect to it again, Nodex will ask again.`)) return;
          await api.forget(n.id);
          actions.forgotten();
        },
      }, "Forget network"),
    ),
  );
}

const resolverLabel: Record<AddressKind, string> = {
  this_computer: "on this computer (a local resolver; it forwards elsewhere)",
  local: "on this network",
  private: "private, beyond this network",
  carrier_nat: "your provider's shared address space",
  public: "on the internet",
  unknown: "unknown",
};

const tunnelLabel: Record<Tunnel["kind"], string> = {
  vpn: "VPN",
  tailscale: "Tailscale",
  zerotier: "ZeroTier",
  virtual: "Virtual network (containers / VMs)",
  other: "Other network",
};

function upstreamSection(graph: Graph): Node[] {
  const up = graph.status.upstream;
  if (!up) return [];
  const current = graph.networks.find((n) => n.id === graph.status.current_network_id);
  const out: Node[] = [h("h3", {}, "Upstream (beyond your gateway)")];
  out.push(facts([
    ["Public address", current?.public_ip ? mono(current.public_ip) : null],
    ["Provider", ownerLabel(current?.public_owner) || null],
    ["Connection", current?.public_ip ? natLabel[current.nat ?? ""] : null],
    ["Asked the router", current?.public_ip && isSet(current.public_ip_at) ? ago(current.public_ip_at) : null],
  ]));
  if (!current?.public_ip) {
    out.push(h("p", { class: "note" }, "On networks set to active, Nodex asks the router for its internet address over UPnP, if the router offers it."));
  }
  if (up.resolvers.length) {
    out.push(facts(up.resolvers.map((r): [string, Node] =>
      [r.gateway ? "DNS (router)" : "DNS", h("span", {}, mono(r.ip), ` ${r.owner ? ownerLabel(r.owner) : resolverLabel[r.kind]}`)])));
  }
  if (up.tunnels.length) {
    out.push(h("h3", {}, "Other networks this computer is on"));
    out.push(facts(up.tunnels.map((t): [string, Node] =>
      [tunnelLabel[t.kind], h("span", {}, mono(t.name), " ", mono(t.addresses.join(", ")))])));
  }
  return out;
}

const hopKind: Record<string, string> = {
  this_computer: "",
  local: "your router",
  private: "private network (router or provider)",
  carrier_nat: "provider (shared addresses)",
  public: "",
};

function routeSection(graph: Graph): Node[] {
  const id = graph.status.current_network_id;
  if (!graph.status.agreement_accepted || !id) return [];
  const list = h("ol", { class: "timeline" }, h("li", { class: "note" }, "Loading…"));
  api.path(id).then((p) => {
    if (!p.target) {
      list.replaceChildren(h("li", { class: "note" }, "Not traced yet. On networks set to active, Nodex traces the route every few hours, one probe per hop."));
      return;
    }
    list.replaceChildren(
      ...p.hops.map((hop) => h("li", {},
        h("time", {}, hop.ip ? `hop ${hop.hop} · ${hop.rtt_ms.toFixed(1)} ms` : `hop ${hop.hop}`),
        hop.ip ? h("span", {}, mono(hop.ip), " ", hop.owner ? ownerLabel(hop.owner) : hopLabel(hop.ip, p.target)) : h("span", { class: "note" }, "didn't answer"))),
      h("li", { class: "note" }, `${p.reached ? "Reached" : "Toward"} ${p.target}, traced ${ago(p.at)}.`),
    );
  }).catch(() => list.replaceChildren(h("li", { class: "note" }, "Could not load the route.")));
  return [h("h3", {}, "Route beyond the gateway"), list];
}

/** A rough description of a hop from its address alone. */
function hopLabel(ip: string, target: string): string {
  if (ip === target) return "destination";
  if (ip.startsWith("100.") && Number(ip.split(".")[1]) >= 64 && Number(ip.split(".")[1]) < 128) return hopKind.carrier_nat;
  if (/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(ip)) return hopKind.private;
  return "";
}

/** "Mostly: Cloudflare (12), Google (8), …" for a list of hosts. */
function ownerSummary(owners: (Owner | undefined)[]): HTMLElement {
  const counts = new Map<string, number>();
  for (const o of owners) {
    if (!o) continue;
    const label = ownerLabel(o).replace(/ \(AS.*$/, "");
    counts.set(label, (counts.get(label) ?? 0) + 1);
  }
  const top = [...counts.entries()].sort((a, b) => b[1] - a[1]).slice(0, 5);
  return h("li", { class: "note" }, top.length
    ? `Mostly: ${top.map(([n, c]) => `${n} (${c})`).join(", ")}`
    : "Owners appear once the address-owner database has downloaded.");
}

function remoteHostsSection(graph: Graph, actions: PanelActions): Node[] {
  const s = graph.status;
  if (!s.agreement_accepted) return [];
  const toggle = h("button", {
    class: "ghost",
    type: "button",
    onclick: async () => {
      if (s.record_connections && !confirm("Stop recording and delete every internet host recorded so far?")) return;
      await api.setRecordConnections(!s.record_connections);
      actions.renamed(); // reload
    },
  }, s.record_connections ? "Stop recording" : "Record them");
  const out: Node[] = [h("h3", {}, "Internet hosts this computer talks to")];
  if (!s.record_connections) {
    out.push(
      h("p", { class: "note" }, "Off. When on, Nodex reads this computer's own connection table (like netstat) every refresh and remembers which internet hosts it talked to, on which ports, while on each network. That is close to a record of where you go online, so it stays off unless you turn it on, and turning it off deletes it. It sends nothing; on active networks it also looks up the hosts' names."),
      toggle,
    );
    return out;
  }
  const list = h("ul", { class: "timeline" }, h("li", { class: "note" }, "Loading…"));
  if (s.current_network_id) {
    api.remoteHosts(s.current_network_id, 50).then((hosts) => {
      list.replaceChildren(...(hosts.length
        ? [ownerSummary(hosts.map((r) => r.owner)), ...hosts.map((r) => h("li", {},
          h("time", {}, `${ago(r.last_seen)} · ${r.services.map(portLabel).join(", ")}`),
          r.hostname ? h("span", {}, r.hostname, " ", mono(r.ip)) : mono(r.ip),
          r.owner ? h("span", { class: "note" }, ` ${ownerLabel(r.owner)}`) : null))]
        : [h("li", { class: "note" }, "None yet on this network.")]));
    }).catch(() => list.replaceChildren(h("li", { class: "note" }, "Could not load hosts.")));
  } else {
    list.replaceChildren(h("li", { class: "note" }, "Not on a recorded network."));
  }
  out.push(list, toggle);
  return out;
}

/** "Signed in" + Sign out, shown only when this device needed the access token. */
function signOutSection(): HTMLElement {
  const box = h("div", { class: "actions", style: "margin-bottom:12px" });
  api.session().then((s) => {
    if (!s.required) return;
    box.append(
      h("span", { class: "note", style: "align-self:center" }, "Signed in on this device with the access token."),
      h("button", {
        class: "ghost",
        type: "button",
        onclick: async () => {
          await api.logout();
          location.replace("/");
        },
      }, "Sign out"),
    );
  }).catch(() => {});
  return box;
}

export function internetPanel(graph: Graph, actions: PanelActions): HTMLElement {
  const s = graph.status;
  const c = s.connection;
  const devices = graph.networks.reduce((sum, n) => sum + n.devices.length, 0);
  return h("div", {},
    kind("Internet", 0x38e1ff),
    h("h2", {}, "Everything Nodex knows"),
    h("div", { class: "sub" }, `${graph.networks.length} network${graph.networks.length === 1 ? "" : "s"} · ${devices} devices remembered`),
    h("h3", {}, "This computer"),
    c ? facts([
      ["Interface", mono(c.interface)],
      ["IP address", mono(c.ip)],
      ["MAC address", mono(c.mac)],
      ["Gateway", mono(c.gateway)],
      ["Wi-Fi", c.ssid || "Not on Wi-Fi"],
      ["DNS", c.dns?.length ? mono(c.dns.join(", ")) : null],
    ]) : h("p", { class: "note" }, s.last_error ? `Not connected: ${s.last_error}` : "No active network."),
    ...upstreamSection(graph),
    ...routeSection(graph),
    ...remoteHostsSection(graph, actions),
    h("h3", {}, "Agent"),
    signOutSection(),
    facts([
      ["Agreement", s.agreement_accepted ? "Accepted" : "Not accepted: Nodex is idle"],
      ["This network", s.agreement_accepted && s.current_network_id ? {
        "": "Waiting for your decision", active: "Learning actively", passive: "Passive (sends nothing)", ignored: "Not monitored",
      }[s.current_mode] : null],
      ["Agent", s.passive ? "Started with -passive: never sends probes" : null],
      ["Last refresh", isSet(s.last_scan) ? `${when(s.last_scan)} (${ago(s.last_scan)})` : "Never"],
      ["Probe rate", s.passive ? null : `At most ${s.sweep.rate} per second, only on networks set to active`],
      ["Sweep", s.passive ? null : s.sweep.active
        ? `In progress: ${s.sweep.done}/${s.sweep.total} addresses, ${s.sweep.probes} probes sent`
        : isSet(s.sweep.next_pass) ? `Next pass ${new Date(s.sweep.next_pass).toLocaleTimeString()}` : "Waiting"],
      ["Last sweep", s.passive || !isSet(s.sweep.last_pass) ? null : `${when(s.sweep.last_pass)} (${s.sweep.probes} probes)`],
    ]),
    h("p", { class: "note" }, "On every network Nodex reads this computer's own network tables, which sends nothing. Only on networks you set to active does it also send one small packet at a time to addresses it hasn't heard from, never faster than the probe rate."),
  );
}

/** An organisation beyond the gateway, drawn as a platform. */
export function remoteNetworkPanel(n: Network, graph: Graph): HTMLElement {
  const g = n.remote!;
  const hosts = g.hosts;
  const online = hosts.filter((x) => x.online).length;
  const cities = [...new Set(hosts.map((x) => x.place ? `${x.place.city || x.place.code}${x.place.country ? `, ${countryName(x.place.country)}` : ""}` : "").filter(Boolean))];
  const products = [...new Set(hosts.map((x) => x.product).filter(Boolean))] as string[];
  const uses = new Map<string, number>();
  for (const x of hosts) for (const u of x.uses ?? []) uses.set(u, (uses.get(u) ?? 0) + 1);
  const roles = [...new Set(hosts.flatMap((x) => x.roles ?? []).map((r) => r.replace(/ \(hop \d+\)$/, "")))];
  const localNames = [...new Set(hosts.flatMap((x) => x.networks))]
    .map((id) => graph.networks.find((l) => l.id === id)?.name).filter(Boolean) as string[];
  return h("div", {},
    kind("Network beyond the gateway", colors.global),
    h("h2", {}, n.name),
    h("div", { class: "sub" }, g.owner ? `${asList(g)}${g.owner.country ? ` · registered in ${countryName(g.owner.country)}` : ""}` : "Addresses not in the owner database"),
    h("div", { class: "pills" },
      h("span", { class: "pill online" }, h("span", { class: "dot" }), `${online} in use`),
      h("span", { class: "pill" }, `${hosts.length} known host${hosts.length === 1 ? "" : "s"}`)),
    facts([
      ["Networks", (g.networks?.length ?? 0) > 0
        ? h("div", {}, ...g.networks!.map((o) => h("div", {}, mono(`AS${o.asn}`), ` ${o.name}`)))
        : null],
      ["Role for you", roles.length ? roles.join(", ") : null],
      ["Services", products.length ? products.join(", ") : null],
      ["Locations", cities.length ? cities.join("; ") : null],
      ["Used for", uses.size ? [...uses.entries()].sort((a, b) => b[1] - a[1]).map(([u, c]) => `${u} (${c})`).join(", ") : null],
      ["Seen from", localNames.length ? localNames.join(", ") : null],
    ]),
    h("h3", {}, "Hosts"),
    h("ul", { class: "timeline" }, ...hosts.slice(0, 80).map((x) => h("li", {},
      h("time", {}, `${x.online ? "in use" : ago(x.last_seen)}${x.services?.length ? ` · ${x.services.map(portLabel).join(", ")}` : ""}`),
      h("span", {}, hostTitle(x), " ", mono(x.ip)),
      x.hostname ? h("span", { class: "note" }, ` ${x.hostname}`) : null))),
    h("p", { class: "note" }, "Identified from this computer's own information: the address-owner database, host names and the ports used. Nothing is sent to these hosts to identify them."),
  );
}

/** One host beyond the gateway. */
export function remoteHostPanel(n: Network, deviceId: number, graph: Graph, all: Network[] = []): HTMLElement | null {
  if (deviceId === 0) return remoteNetworkPanel(n, graph);
  const x = findRemoteHost(n, deviceId);
  if (!x) return null;
  const localNames = x.networks.map((id) => graph.networks.find((l) => l.id === id)?.name).filter(Boolean) as string[];
  return h("div", {},
    kind(isRouter(x) ? "Router on your route" : "Internet host", isRouter(x) ? colors.hop : colors.remote),
    h("h2", {}, hostTitle(x)),
    h("div", { class: "sub" }, `${n.name}${x.network ? ` · AS${x.network.asn}` : ""}`),
    facts([
      ["Address", mono(x.ip)],
      ["Host name", x.hostname ? mono(x.hostname) : null],
      ["Role", x.roles?.length ? x.roles.join(", ") : null],
      ["Service", x.product ?? null],
      ["Used for", x.uses?.length ? x.uses.join(", ") : null],
      ["Location", x.place ? `${x.place.city || x.place.code}${x.place.country ? `, ${countryName(x.place.country)}` : ""} (from code “${x.place.code}”)` : null],
      ["Company", n.name],
      ["Network", x.network ? h("span", {}, mono(`AS${x.network.asn}`), ` ${x.network.name}`) : null],
      ["Registered in", x.network?.country ? countryName(x.network.country) : null],
      ["Ports", x.services?.length ? x.services.map(portLabel).join(", ") : null],
      ["Round trip", x.rtt_ms ? `${x.rtt_ms.toFixed(1)} ms (hop ${x.hop})` : null],
      ["Seen from", localNames.length ? localNames.join(", ") : null],
      ["Route", x.route?.length ? `${x.route.length} router${x.route.length === 1 ? "" : "s"} between you and this host (highlighted)` : null],
      ["First seen", isSet(x.first_seen) ? `${when(x.first_seen)} (${ago(x.first_seen)})` : null],
      ["Last seen", isSet(x.last_seen) ? `${when(x.last_seen)} (${ago(x.last_seen)})` : null],
      ["Times seen", x.seen_count ? String(x.seen_count) : null],
    ]),
    ...(x.route?.length ? [
      h("h3", {}, "How packets get there"),
      h("ol", { class: "timeline" },
        h("li", {}, h("time", {}, "start"), "Your router"),
        ...x.route.map((ip, i) => {
          const owner = all.find((o) => o.remote?.hosts.some((r) => r.ip === ip));
          const r = owner?.remote?.hosts.find((y) => y.ip === ip);
          return h("li", {},
            h("time", {}, `step ${i + 1}${r?.rtt_ms ? ` · ${r.rtt_ms.toFixed(1)} ms` : ""}`),
            h("span", {}, mono(ip), ` ${owner?.name ?? ""}${r?.place ? ` · ${r.place.city || r.place.code}` : ""}`),
            r?.hostname ? h("span", { class: "note" }, ` ${r.hostname}`) : null);
        }),
        h("li", {}, h("time", {}, "end"), mono(x.ip), ` ${hostTitle(x)}`)),
      h("p", { class: "note" }, "Learned in the background, like tracert: one small probe per step, slowly."),
    ] : []),
  );
}
