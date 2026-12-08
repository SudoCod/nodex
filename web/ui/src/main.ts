import "./style.css";
import { api, displayName, type Consent, type Graph, type LiveMessage, type Network, type RemoteLink } from "./api";

/** Organisations beyond the gateway, as networks for the 3D world. */
let remoteNets: Network[] = [];
let remoteLinks: RemoteLink[] = [];
let transitNet: Network | null = null;
let remoteLoadedAt = 0;
async function loadRemote(force = false): Promise<void> {
  if (!graph?.status.agreement_accepted) {
    remoteNets = [];
    remoteLinks = [];
    transitNet = null;
  } else if (force || Date.now() - remoteLoadedAt > 20_000) {
    remoteLoadedAt = Date.now();
    const m = await api.remoteNetworks();
    const { platforms, transit } = splitTransit(m.networks);
    remoteNets = platforms.map(remoteToNetwork);
    transitNet = transit ? transitToNetwork(transit) : null;
    remoteLinks = m.links;
  } else {
    return;
  }
  world.setRemote(remoteNets, remoteLinks, transitNet);
  renderPanel(false);
}
import { initConsole, onActivity, setConsoleStatus } from "./console";
import { modalOpen, modeLabel, showAgreement, showLegal, showNetworkMode, showUpstreamMode } from "./consent";
import { $, h } from "./dom";
import { devicePanel, internetPanel, networkPanel, remoteHostPanel, remoteNetworkPanel, type PanelActions } from "./panel";
import { World, type Selection } from "./scene/world";
import { colors, hex, typeColor, typeName, typeOrder } from "./theme";
import { remoteToNetwork, splitTransit, transitToNetwork } from "./remote";

let graph: Graph | null = null;
let selection: Selection | null = null;
let consent: Consent | null = null;
const decideLater = new Set<number>();

const world = new World($("#scene"), {
  onSelect: (s) => {
    selection = s;
    renderPanel();
  },
});

// --------------------------------------------------------------- data

let refreshTimer: number | undefined;
function scheduleRefresh(delay = 250): void {
  clearTimeout(refreshTimer);
  refreshTimer = window.setTimeout(() => void refresh(), delay);
}

async function refresh(): Promise<void> {
  try {
    graph = await api.graph();
  } catch (err) {
    setStatus("offline", "Agent unreachable", "", "The Nodex agent isn't responding.");
    console.error(err);
    return;
  }
  world.update(graph);
  void loadRemote().catch(console.error);
  renderStatus();
  setConsoleStatus(graph.status);
  renderNetworks();
  renderLegend();
  renderPanel(false);
  promptIfNeeded();
}

// ------------------------------------------------------------- consent

async function loadConsent(): Promise<void> {
  try {
    consent = await api.consent();
  } catch (err) {
    console.error(err);
    return;
  }
  renderStatus();
  promptIfNeeded();
}

/** Ask for the agreement first, then for a decision about the current network. */
function promptIfNeeded(): void {
  if (!consent || modalOpen()) return;
  if (!consent.accepted) {
    showAgreement(consent, () => {
      toast("Thanks. Nodex can now look at this network once you say what it may do here.");
      void loadConsent().then(() => scheduleRefresh(0));
    });
    return;
  }
  const n = currentNetwork();
  if (n && n.mode === "" && !decideLater.has(n.id)) {
    showNetworkMode(n, {
      isNew: true,
      forcedPassive: consent.forced_passive,
      onDone: () => scheduleRefresh(0),
      onLater: () => {
        decideLater.add(n.id);
        toast("Nodex won't record anything on this network until you decide. Use the mode button at the top.");
      },
    });
  }
}

function currentNetwork(): Network | undefined {
  return graph?.networks.find((n) => n.id === graph!.status.current_network_id);
}

function changeMode(n: Network): void {
  if (!consent?.accepted) return promptIfNeeded();
  showNetworkMode(n, { isNew: false, forcedPassive: consent.forced_passive, onDone: () => scheduleRefresh(0) });
}

function setStatus(state: string, net: string, mode: string, title: string): void {
  const el = $("#status");
  el.className = `status-pill ${state}`;
  el.querySelector(".net")!.textContent = net;
  const m = el.querySelector(".mode")!;
  m.textContent = mode;
  (m as HTMLElement).hidden = !mode;
  el.title = title;
}

/** One pill: which network this computer is on, and what Nodex may do there. */
function renderStatus(): void {
  const s = graph?.status;
  const scan = $("#scan") as HTMLButtonElement;
  scan.disabled = !!s?.scanning;
  scan.classList.toggle("busy", !!s?.scanning);

  const c = s?.connection;
  const net = c ? c.ssid || c.interface : s?.last_error ? "Offline" : "Looking for a network…";
  if (!consent?.accepted) {
    renderUpstreamPill(undefined);
    return setStatus("pending", net, "Agreement needed", "Nodex is idle until you accept the terms. Click to read them.");
  }
  const n = currentNetwork();
  if (!s || !n) renderUpstreamPill(undefined);
  if (!s || !n) return setStatus(c ? "idle" : "offline", net, "", c ? `${c.ip} on ${c.interface}` : "");

  const sw = s.sweep;
  const learning = n.mode === "active" && sw.active && sw.total > 0;
  const mode = learning ? `Learning ${Math.round((sw.done / sw.total) * 100)}%` : modeLabel[n.mode];
  const where = `${c ? `${c.ip} on ${c.interface}` : n.subnet}.`;
  const title = {
    "": `${where} Nodex is waiting for you to decide what it may do here. Click to choose.`,
    active: `${where} Active discovery, at most ${sw.rate} probes per second. Click to change.`,
    passive: `${where} Passive: Nodex sends nothing here, it only reads what this computer already knows. Click to change.`,
    ignored: `${where} Nodex records nothing about this network. Click to change.`,
  }[n.mode];
  setStatus(learning ? "learning" : n.mode || "pending", n.name, mode, title);
  renderUpstreamPill(n);
}

/** Second pill: what Nodex may do beyond this network's gateway. */
function renderUpstreamPill(n: Network | undefined): void {
  const el = $("#upstream") as HTMLButtonElement;
  if (!n || !consent?.accepted || n.mode === "" || n.mode === "ignored") {
    el.hidden = true;
    return;
  }
  el.hidden = false;
  const active = n.upstream_mode === "active";
  el.className = `status-pill ${active ? "active" : "passive"}`;
  el.querySelector(".mode")!.textContent = active ? "Learning routes" : "Passive";
  el.title = active
    ? "Beyond the gateway: Nodex slowly traces routes past your router, one probe per step. Click to change."
    : "Beyond the gateway: Nodex sends nothing past your router. Click to change.";
}

$("#upstream").addEventListener("click", () => {
  const n = currentNetwork();
  if (n && consent) showUpstreamMode(n, { forcedPassive: consent.forced_passive, onDone: () => scheduleRefresh(0) });
});

// ------------------------------------------------------------ networks

/** Other known networks, as small chips. Hidden when there's only one. */
function renderNetworks(): void {
  const nav = $("#networks");
  nav.replaceChildren();
  if (!graph || graph.networks.length < 2) return;
  for (const n of graph.networks) {
    const current = n.id === graph.status.current_network_id;
    nav.append(h("button", {
      class: `net-chip${current ? " current" : ""}`,
      type: "button",
      title: `${n.subnet} · ${n.devices.length} devices`,
      onclick: () => select({ kind: "network", networkId: n.id }),
    }, n.name));
  }
}

// -------------------------------------------------------------- legend

function renderLegend(): void {
  const el = $("#legend");
  const present = new Set(graph?.networks.flatMap((n) => n.devices.map((d) => d.type)) ?? []);
  const types = (["router", ...typeOrder] as const).filter((t) => present.has(t));
  el.replaceChildren(
    h("h4", {}, "Networks"),
    h("div", { class: "item" }, h("span", { class: "area", style: `color:${hex(colors.local)}` }), "Local network"),
    h("div", { class: "item" }, h("span", { class: "area", style: `color:${hex(colors.global)}` }), "Beyond the gateway"),
    h("h4", {}, types.length ? "Devices" : "Connections"),
    ...types.map((t) => h("div", { class: "item" },
      h("span", { class: "sw", style: `background:${hex(typeColor[t])};color:${hex(typeColor[t])}` }), typeName[t])),
    ...(types.length ? [h("h4", {}, "Connections")] : []),
    h("div", { class: "item" }, h("span", { class: "line wifi" }), "Wi-Fi"),
    h("div", { class: "item" }, h("span", { class: "line wired" }), "Cable"),
    h("div", { class: "item" }, h("span", { class: "line unknown" }), "Unknown"),
    h("div", { class: "item" }, h("span", { class: "sw", style: `background:${hex(colors.online)};color:${hex(colors.online)};border-radius:50%` }), "Online"),
  );
}

$("#legend-btn").addEventListener("click", () => {
  const el = $("#legend");
  el.hidden = !el.hidden;
  $("#legend-btn").classList.toggle("active", !el.hidden);
});

// --------------------------------------------------------------- panel

const actions: PanelActions = {
  focus: (s) => select(s),
  select: (s) => select(s),
  renamed: () => void refresh(),
  changeMode,
  changeUpstreamMode: (n) => consent && showUpstreamMode(n, { forcedPassive: consent.forced_passive, onDone: () => scheduleRefresh(0) }),
  forgotten: () => {
    select(null);
    void refresh();
  },
};

function select(s: Selection | null): void {
  selection = s;
  world.select(s);
  renderPanel();
}

let panelKey = "";
function renderPanel(force = true): void {
  const panel = $("#panel");
  if (!selection || !graph) {
    panel.hidden = true;
    panelKey = "";
    return;
  }
  let body: HTMLElement | null = null;
  const sel = selection;
  if (sel.kind === "internet") {
    body = internetPanel(graph, actions);
  } else if (sel.networkId < 0) {
    const all = transitNet ? [...remoteNets, transitNet] : remoteNets;
    const n = all.find((x) => x.id === sel.networkId);
    if (n) body = sel.kind === "network" ? remoteNetworkPanel(n, graph) : remoteHostPanel(n, sel.deviceId, graph, all);
  } else {
    const n = graph.networks.find((x) => x.id === sel.networkId);
    if (n && sel.kind === "network") {
      // Avoid reloading the activity list on every background refresh.
      const key = `n${n.id}:${n.last_seen}:${n.name}:${n.devices.length}:${n.mode}`;
      if (!force && key === panelKey) return;
      panelKey = key;
      body = networkPanel(n, n.id === graph.status.current_network_id, actions);
    } else if (n && sel.kind === "device") {
      const d = n.devices.find((x) => x.id === sel.deviceId);
      if (d) body = devicePanel(d, n, actions);
    }
  }
  if (!body) {
    panel.hidden = true;
    return;
  }
  if (sel.kind !== "network") panelKey = "";
  $("#panel-body").replaceChildren(body);
  panel.hidden = false;
}

$("#panel-close").addEventListener("click", () => select(null));
window.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && document.activeElement !== $("#search")) select(null);
  if (e.key === "/" && document.activeElement !== $("#search")) {
    e.preventDefault();
    openSearch();
  }
});

// -------------------------------------------------------------- search

const searchInput = $("#search") as HTMLInputElement;
const results = $("#search-results");
let active = 0;

function matches(): { label: string; meta: string; color: number; sel: Selection }[] {
  const q = searchInput.value.trim().toLowerCase();
  if (!q || !graph) return [];
  const out: { label: string; meta: string; color: number; sel: Selection }[] = [];
  for (const n of graph.networks) {
    if (n.name.toLowerCase().includes(q) || n.subnet.includes(q)) {
      out.push({ label: n.name, meta: `Network · ${n.subnet}`, color: colors.uplink, sel: { kind: "network", networkId: n.id } });
    }
    for (const d of n.devices) {
      const hay = [displayName(d), d.ip, d.mac, d.vendor, d.hostname, d.type_label, d.model, d.manufacturer].join(" ").toLowerCase();
      if (hay.includes(q)) {
        out.push({
          label: displayName(d),
          meta: `${d.type_label} · ${d.ip} · ${n.name}`,
          color: typeColor[d.type],
          sel: { kind: "device", networkId: n.id, deviceId: d.id },
        });
      }
    }
  }
  // Beyond the gateway: organisations and their hosts.
  for (const n of transitNet ? [...remoteNets, transitNet] : remoteNets) {
    const g = n.remote!;
    if (`${n.name} ${g.owner?.name ?? ""} as${g.owner?.asn ?? ""}`.toLowerCase().includes(q)) {
      out.push({ label: n.name, meta: `Beyond the gateway · ${n.meta ?? ""}`, color: colors.remote, sel: { kind: "network", networkId: n.id } });
    }
    for (const d of n.devices) {
      if (d.is_gateway) continue;
      const x = g.hosts.find((y) => y.ip === d.ip);
      const hay = [d.name, d.ip, d.hostname, x?.product, x?.place?.city, x?.place?.code, ...(x?.uses ?? []), ...(x?.roles ?? [])]
        .join(" ").toLowerCase();
      if (hay.includes(q)) {
        out.push({ label: d.name, meta: `${d.ip} · ${n.name}`, color: d.type === "router" ? colors.hop : colors.remote, sel: { kind: "device", networkId: n.id, deviceId: d.id } });
      }
    }
  }
  return out.slice(0, 12);
}

function renderResults(): void {
  const items = matches();
  results.hidden = !searchInput.value.trim();
  active = Math.min(active, Math.max(0, items.length - 1));
  results.replaceChildren(...(items.length
    ? items.map((m, i) => h("li", {
        class: i === active ? "active" : "",
        onmousedown: (e: Event) => {
          e.preventDefault();
          choose(m.sel);
        },
      },
      h("span", { class: "kind" }, h("i", { style: `background:${hex(m.color)};color:${hex(m.color)}` })),
      h("div", {}, h("div", {}, m.label), h("div", { class: "meta" }, m.meta))))
    : [h("li", { class: "empty" }, "No matches")]));
}

function choose(sel: Selection): void {
  searchInput.value = "";
  results.hidden = true;
  searchInput.blur();
  select(sel);
}

searchInput.addEventListener("input", () => {
  active = 0;
  renderResults();
});
function openSearch(): void {
  $("#search-box").classList.add("open");
  searchInput.focus();
}
$("#search-btn").addEventListener("click", () => {
  if ($("#search-box").classList.contains("open") && !searchInput.value) {
    $("#search-box").classList.remove("open");
  } else openSearch();
});
searchInput.addEventListener("blur", () => setTimeout(() => {
  results.hidden = true;
  if (!searchInput.value) $("#search-box").classList.remove("open");
}, 150));
searchInput.addEventListener("keydown", (e) => {
  const items = matches();
  if (e.key === "ArrowDown") active = Math.min(items.length - 1, active + 1);
  else if (e.key === "ArrowUp") active = Math.max(0, active - 1);
  else if (e.key === "Enter" && items[active]) return choose(items[active].sel);
  else if (e.key === "Escape") {
    searchInput.value = "";
    searchInput.blur();
  } else return;
  e.preventDefault();
  renderResults();
});

// ------------------------------------------------------------- buttons

$("#overview").addEventListener("click", () => select({ kind: "internet" }));
$("#status").addEventListener("click", () => {
  const n = currentNetwork();
  if (!consent?.accepted || !n) return promptIfNeeded();
  changeMode(n);
});
$("#legal-link").addEventListener("click", () => {
  if (consent) showLegal(consent, () => void loadConsent().then(() => refresh()));
});
$("#scan").addEventListener("click", async () => {
  ($("#scan") as HTMLButtonElement).disabled = true;
  try {
    await api.scan();
  } catch {
    toast("Could not start a scan", "error");
  }
});

// --------------------------------------------------------------- toasts

function toast(text: string, kind: "" | "new" | "error" = "", onClick?: () => void): void {
  const el = h("div", { class: `toast ${kind}`, onclick: () => onClick?.() }, h("i"), h("span", {}, text));
  $("#toasts").append(el);
  setTimeout(() => {
    el.classList.add("out");
    setTimeout(() => el.remove(), 500);
  }, 6000);
}

function onLive(m: LiveMessage): void {
  switch (m.type) {
    case "activity":
      if (m.line) onActivity(m.line);
      return; // high-volume: don't refresh the whole graph
    case "scan_started":
      if (graph) {
        graph.status.scanning = true;
        renderStatus();
      }
      return;
    case "device_new":
      toast(m.detail ?? "New device", "new", () => m.network_id && select({ kind: "network", networkId: m.network_id }));
      break;
    case "device_ip_changed":
    case "public_ip_changed":
    case "network_joined":
    case "network_discovered":
      toast(m.detail ?? m.type);
      break;
    case "sweep_started":
    case "sweep_complete":
      break; // shown in the activity console
    case "mode_changed":
      toast(m.detail ?? "Discovery mode changed");
      break;
    case "scan_error":
      toast(`Scan failed: ${m.detail}`, "error");
      break;
  }
  scheduleRefresh();
}

api.stream(onLive, () => scheduleRefresh(0));
void loadConsent().then(() => refresh());
setInterval(() => void refresh(), 30_000);
initConsole();

// While a learning pass runs, keep its progress current (top pill and
// console footer) without reloading the whole graph.
setInterval(async () => {
  if (!graph || !(graph.status.sweep.active || graph.status.scanning)) return;
  try {
    graph.status = await api.status();
    renderStatus();
    setConsoleStatus(graph.status);
  } catch {
    /* the next full refresh will report the problem */
  }
}, 2000);

// Show the controls hint only on the first visit.
if (!localStorage.getItem("nodex.hint")) {
  localStorage.setItem("nodex.hint", "seen");
  $("#hint").hidden = false;
  setTimeout(() => $("#hint").classList.add("gone"), 9000);
}
