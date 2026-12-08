import "./style.css";
import { api, displayName, isOnline, type Consent, type Graph, type LiveMessage, type Network } from "./api";
import { modalOpen, modeLabel, showAgreement, showLegal, showNetworkMode } from "./consent";
import { $, ago, h } from "./dom";
import { devicePanel, internetPanel, networkPanel, type PanelActions } from "./panel";
import { World, type Selection } from "./scene/world";
import { colors, hex, typeColor, typeName, typeOrder } from "./theme";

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
    setConnection(`Agent unreachable`, "");
    console.error(err);
    return;
  }
  world.update(graph);
  renderConnection();
  renderMode();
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
  renderMode();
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

function renderMode(): void {
  const el = $("#mode");
  const s = graph?.status;
  el.className = "mode-chip";
  if (!consent?.accepted) {
    el.classList.add("pending");
    el.replaceChildren(h("i"), "Agreement needed");
    el.title = "Nodex is idle until you accept the terms.";
    return;
  }
  const n = currentNetwork();
  if (!s || !n) {
    el.replaceChildren(h("i"), s?.connection ? "Waiting…" : "No network");
    el.title = "";
    return;
  }
  const mode = n.mode;
  el.classList.add(mode || "pending");
  const sw = s.sweep;
  const learning = mode === "active" && sw.active && sw.total > 0;
  el.replaceChildren(h("i"), learning ? `Learning ${Math.round((sw.done / sw.total) * 100)}%` : modeLabel[mode]);
  el.title = {
    "": "Nodex is waiting for you to decide what it may do on this network. Click to choose.",
    active: learning
      ? `Gently probing: ${sw.done}/${sw.total} addresses, at most ${sw.rate} per second. Click to change.`
      : `Active discovery, at most ${sw.rate} probes per second${sw.last_pass && !sw.last_pass.startsWith("0001") ? `; last pass ${ago(sw.last_pass)}` : ""}. Click to change.`,
    passive: "Passive mode: Nodex sends nothing on this network, it only reads what this computer already knows. Click to change.",
    ignored: "Nodex records nothing about this network. Click to change.",
  }[mode];
}

// ---------------------------------------------------------- connection

function setConnection(html: string | Node, state: "" | "live" | "scanning"): void {
  const el = $("#connection");
  el.className = `connection ${state}`;
  el.querySelector(".text")!.replaceChildren(html);
}

function renderConnection(): void {
  if (!graph) return;
  const s = graph.status;
  const c = s.connection;
  const scan = $("#scan") as HTMLButtonElement;
  scan.disabled = s.scanning;
  scan.classList.toggle("busy", s.scanning);
  scan.querySelector("span")!.textContent = s.scanning ? "Scanning" : "Scan";

  if (!c) {
    setConnection(s.last_error ? `Offline · ${s.last_error}` : "Looking for a network…", s.scanning ? "scanning" : "");
    return;
  }
  const text = h("span", {},
    c.ssid ? "Wi-Fi " : "Wired ",
    h("b", {}, c.ssid || c.interface),
    ` · ${c.ip}`,
  );
  setConnection(text, s.scanning || s.sweep.active ? "scanning" : "live");
}

// ------------------------------------------------------------ networks

function renderNetworks(): void {
  const nav = $("#networks");
  nav.replaceChildren();
  if (!graph) return;
  for (const n of graph.networks) {
    const current = n.id === graph.status.current_network_id;
    const online = n.devices.filter((d) => isOnline(d, n)).length;
    const counts = new Map<string, number>();
    for (const d of n.devices) counts.set(d.type, (counts.get(d.type) ?? 0) + 1);
    nav.append(h("button", {
      class: `net-card${current ? " current" : ""}`,
      type: "button",
      onclick: () => select({ kind: "network", networkId: n.id }),
    },
    h("div", { class: "title" }, n.name, current ? h("span", { class: "badge" }, "Here") : null),
    h("div", { class: "meta" }, `${n.subnet} · ${online} online · ${n.devices.length} known`),
    h("div", { class: "bar" }, ...[...counts.entries()].map(([t, c]) =>
      h("span", { style: `width:${(c / n.devices.length) * 100}%;background:${hex(typeColor[t as keyof typeof typeColor])}` }))),
    ));
  }
}

// -------------------------------------------------------------- legend

let legendCollapsed = localStorage.getItem("nodex.legend") === "collapsed";
function renderLegend(): void {
  const el = $("#legend");
  el.classList.toggle("collapsed", legendCollapsed);
  const present = new Set(graph?.networks.flatMap((n) => n.devices.map((d) => d.type)) ?? []);
  const types = (["router", ...typeOrder] as const).filter((t) => present.has(t));
  el.replaceChildren(
    h("h4", {
      title: "Show or hide the legend",
      onclick: () => {
        legendCollapsed = !legendCollapsed;
        localStorage.setItem("nodex.legend", legendCollapsed ? "collapsed" : "open");
        renderLegend();
      },
    }, legendCollapsed ? "Legend ▸" : "Legend ▾"),
    ...types.map((t) => h("div", { class: "item" },
      h("span", { class: "sw", style: `background:${hex(typeColor[t])};color:${hex(typeColor[t])}` }), typeName[t])),
    h("h4", {}, "Connections"),
    h("div", { class: "item" }, h("span", { class: "line wifi" }), "Wi-Fi"),
    h("div", { class: "item" }, h("span", { class: "line wired" }), "Cable"),
    h("div", { class: "item" }, h("span", { class: "line unknown" }), "Unknown"),
    h("div", { class: "item" }, h("span", { class: "sw", style: `background:${hex(colors.online)};color:${hex(colors.online)};border-radius:50%` }), "Online"),
  );
}

// --------------------------------------------------------------- panel

const actions: PanelActions = {
  focus: (s) => select(s),
  select: (s) => select(s),
  renamed: () => void refresh(),
  changeMode,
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
    body = internetPanel(graph);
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
    $("#search").focus();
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
searchInput.addEventListener("blur", () => setTimeout(() => (results.hidden = true), 100));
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
$("#mode").addEventListener("click", () => {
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
    case "scan_started":
      if (graph) {
        graph.status.scanning = true;
        renderConnection();
      }
      return;
    case "device_new":
      toast(m.detail ?? "New device", "new", () => m.network_id && select({ kind: "network", networkId: m.network_id }));
      break;
    case "device_ip_changed":
    case "network_joined":
    case "network_discovered":
      toast(m.detail ?? m.type);
      break;
    case "sweep_started":
      toast("Learning this network slowly in the background");
      break;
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
setTimeout(() => $("#hint").classList.add("gone"), 9000);
