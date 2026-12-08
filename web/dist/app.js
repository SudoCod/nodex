// Nodex dashboard. Plain JavaScript for the first milestone; it will be
// replaced by a framework build that outputs into this same directory.
"use strict";

const $ = (sel) => document.querySelector(sel);
const state = { status: null, networks: [], selected: null };

function esc(value) {
  return String(value ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  })[c]);
}

function ago(iso) {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return new Date(iso).toLocaleDateString();
}

async function api(path, options = {}) {
  const res = await fetch(path, {
    ...options,
    headers: { "X-Nodex": "1", "Content-Type": "application/json", ...(options.headers || {}) },
  });
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  return res.status === 204 || res.status === 202 ? null : res.json();
}

async function refresh() {
  const [status, networks] = await Promise.all([api("/api/status"), api("/api/networks")]);
  state.status = status;
  state.networks = networks;
  if (!state.selected || !networks.some((n) => n.id === state.selected)) {
    state.selected = status.current_network_id || networks[0]?.id || null;
  }
  renderHeader();
  renderNetworks();
  await renderDetail();
}

function renderHeader() {
  const { status } = state;
  const scan = $("#scan");
  scan.disabled = status.scanning;
  scan.textContent = status.scanning ? "Scanning…" : "Scan now";

  const c = status.connection;
  let text;
  if (status.last_error && !c) text = `Not connected: ${status.last_error}`;
  else if (!c) text = "Detecting network…";
  else text = `${c.ssid ? `Wi-Fi “${c.ssid}”` : "Wired"} · ${c.interface} · ${c.ip}` +
    (status.passive ? " · passive mode" : "");
  $("#connection").textContent = text;
}

function renderNetworks() {
  const list = $("#networks");
  if (!state.networks.length) {
    list.innerHTML = `<li class="muted">No networks yet</li>`;
    return;
  }
  list.innerHTML = state.networks.map((n) => `
    <li data-id="${n.id}" class="${n.id === state.selected ? "selected" : ""}">
      <div class="name">${esc(n.name)}${n.id === state.status.current_network_id ? `<span class="badge">current</span>` : ""}</div>
      <div class="meta">${esc(n.subnet)} · ${n.device_count} devices · ${ago(n.last_seen)}</div>
    </li>`).join("");
  list.querySelectorAll("li[data-id]").forEach((li) => {
    li.onclick = () => { state.selected = Number(li.dataset.id); renderNetworks(); renderDetail(); };
  });
}

async function renderDetail() {
  const network = state.networks.find((n) => n.id === state.selected);
  if (!network) {
    $("#network-header").innerHTML = `<p class="empty">Nodex hasn't scanned a network yet.</p>`;
    $("#devices").innerHTML = "";
    $("#events").innerHTML = "";
    $("#device-count").textContent = "";
    return;
  }

  $("#network-header").innerHTML = `
    <h2>Network</h2>
    <div class="title">${esc(network.name)} <button type="button" id="rename">Rename</button></div>
    <div class="facts">
      ${network.ssid ? `<span>SSID <b>${esc(network.ssid)}</b></span>` : ""}
      <span>Subnet <b>${esc(network.subnet)}</b></span>
      <span>Gateway <b>${esc(network.gateway_ip)}</b></span>
      ${network.dns.length ? `<span>DNS <b>${esc(network.dns.join(", "))}</b></span>` : ""}
      <span>First seen <b>${new Date(network.first_seen).toLocaleString()}</b></span>
      <span>Scans <b>${network.scan_count}</b></span>
    </div>`;
  $("#rename").onclick = async () => {
    const name = prompt("Network name", network.name);
    if (!name || !name.trim()) return;
    await api(`/api/networks/${network.id}`, { method: "PATCH", body: JSON.stringify({ name }) });
    refresh();
  };

  const [devices, events] = await Promise.all([
    api(`/api/networks/${network.id}/devices`),
    api(`/api/networks/${network.id}/events?limit=50`),
  ]);
  if (network.id !== state.selected) return; // selection changed while loading

  // A device is online if it was seen in the network's latest scan.
  const lastScan = new Date(network.last_seen).getTime();
  const online = devices.filter((d) => new Date(d.last_seen).getTime() >= lastScan).length;
  $("#device-count").textContent = `${online} online / ${devices.length} known`;

  $("#devices").innerHTML = devices.length ? devices.map((d) => {
    const isOnline = new Date(d.last_seen).getTime() >= lastScan;
    const tags = [
      d.is_self && "this computer",
      d.is_gateway && "gateway",
      d.randomized_mac && "private MAC",
    ].filter(Boolean).map((t) => `<span class="tag">${t}</span>`).join("");
    return `<tr>
      <td><span class="dot ${isOnline ? "online" : ""}" title="${isOnline ? "Online" : "Offline"}"></span></td>
      <td class="mono">${esc(d.ip)}</td>
      <td>${esc(d.hostname) || `<span class="muted">—</span>`}${tags}</td>
      <td>${esc(d.vendor) || `<span class="muted">${d.randomized_mac ? "Randomized" : "Unknown"}</span>`}</td>
      <td class="mono">${esc(d.mac)}</td>
      <td>${ago(d.first_seen)}</td>
      <td>${ago(d.last_seen)}</td>
    </tr>`;
  }).join("") : `<tr><td colspan="7" class="empty">No devices found yet</td></tr>`;

  $("#events").innerHTML = events.length ? events.map((e) => `
    <li><time datetime="${esc(e.at)}">${new Date(e.at).toLocaleString()}</time>${esc(e.detail)}</li>`).join("")
    : `<li class="muted">No activity yet</li>`;
}

$("#scan").onclick = async () => {
  $("#scan").disabled = true;
  await api("/api/scan", { method: "POST" });
};

// Live updates: refresh whenever the agent reports something.
let pending = null;
function scheduleRefresh() {
  clearTimeout(pending);
  pending = setTimeout(() => refresh().catch(console.error), 200);
}
const stream = new EventSource("/api/stream");
stream.onmessage = scheduleRefresh;
stream.onopen = scheduleRefresh;

refresh().catch(console.error);
setInterval(() => refresh().catch(console.error), 30000);
