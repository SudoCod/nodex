// A terminal-like window that streams what the agent is doing.
import { api, type ActivityLine, type Status } from "./api";
import { $, h } from "./dom";

type Filter = "all" | "packets" | "summary";

const MAX_LINES = 1000;
const lines: ActivityLine[] = [];
let lastId = 0;
let filter: Filter = (localStorage.getItem("nodex.console.filter") as Filter) || "all";
let follow = true;
let loaded = false;
let unseen = 0;
let sessionPackets = 0;
let status: Status | null = null;

const el = () => $("#console");
const body = () => $("#console-body");
const isOpen = () => !el().hidden;

const opLabel: Record<string, string> = {
  agent: "agent",
  mode: "mode",
  refresh: "read",
  dns: "dns",
  sweep: "sweep",
  probe: "probe",
  mdns: "mdns",
  ssdp: "ssdp",
  upnp: "upnp",
  netbios: "nbns",
  route: "route",
};

function visible(l: ActivityLine): boolean {
  if (filter === "packets") return (l.sent ?? 0) > 0;
  if (filter === "summary") return l.level !== "detail";
  return true;
}

function row(l: ActivityLine): HTMLElement {
  const t = new Date(l.at).toLocaleTimeString(undefined, { hour12: false });
  return h("div", { class: `ln ${l.level} op-${l.op}`, "data-id": String(l.id) },
    h("span", { class: "t" }, t),
    h("span", { class: "op" }, opLabel[l.op] ?? l.op),
    h("span", { class: "msg" }, l.text),
    l.sent ? h("span", { class: "pk", title: "Packets or requests sent on the network" }, `+${l.sent}`) : null,
  );
}

function render(): void {
  const b = body();
  const shown = lines.filter(visible);
  b.replaceChildren(...(shown.length
    ? shown.map(row)
    : [h("div", { class: "ln empty" }, filter === "packets"
        ? "No packets sent yet. In passive mode, and before you allow active discovery, Nodex sends nothing."
        : "Waiting for activity…")]));
  if (follow) b.scrollTop = b.scrollHeight;
}

const seen = new Set<number>();

function append(l: ActivityLine): void {
  if (seen.has(l.id)) return;
  seen.add(l.id);
  lastId = Math.max(lastId, l.id);
  lines.push(l);
  sessionPackets += l.sent ?? 0;
  if (lines.length > MAX_LINES) lines.splice(0, lines.length - MAX_LINES);
  if (!isOpen()) {
    if (l.level !== "detail") {
      unseen++;
      $("#activity-btn").classList.add("unseen");
    }
    return;
  }
  const b = body();
  if (b.querySelector(".empty")) b.replaceChildren();
  if (visible(l)) {
    b.append(row(l));
    while (b.childElementCount > MAX_LINES) b.firstElementChild?.remove();
    if (follow) b.scrollTop = b.scrollHeight;
  }
  renderStatus();
}

/** Called for every "activity" message from the live stream. */
export function onActivity(l: ActivityLine): void {
  append(l);
}

/** Called whenever the agent status refreshes. */
export function setConsoleStatus(s: Status): void {
  status = s;
  $("#activity-btn").classList.toggle("busy", s.sweep.active || s.scanning);
  if (isOpen()) renderStatus();
}

function renderStatus(): void {
  const footer = $("#console-status");
  if (!status) return;
  const s = status;
  const sw = s.sweep;
  let state: string;
  if (!s.agreement_accepted) state = "Idle: waiting for you to accept the agreement";
  else if (s.current_mode === "") state = "Idle: waiting for your decision on this network";
  else if (s.current_mode === "ignored") state = "Idle: this network isn't monitored";
  else if (s.current_mode === "passive" || s.passive) state = "Passive: reading local tables only";
  else if (sw.active) state = `Learning ${sw.total ? Math.round((sw.done / sw.total) * 100) : 0}% · ${sw.done}/${sw.total} addresses`;
  else state = sw.next_pass && !sw.next_pass.startsWith("0001")
    ? `Quiet until the next pass at ${new Date(sw.next_pass).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}`
    : "Idle";
  const live = sw.active || s.scanning;
  footer.replaceChildren(...[
    h("span", { class: `state${live ? " live" : ""}` }, h("i"), state),
    h("span", { class: "spacer" }),
    s.current_mode === "active" && !s.passive ? h("span", {}, `≤ ${sw.rate}/s`) : null,
    h("span", { title: "Packets and requests sent since this page was opened" }, `${sessionPackets} sent this session`),
  ].filter((n): n is HTMLSpanElement => n !== null));
}

async function open(): Promise<void> {
  el().hidden = false;
  unseen = 0;
  $("#activity-btn").classList.remove("unseen");
  localStorage.setItem("nodex.console", "open");
  if (!loaded) {
    loaded = true;
    try {
      // Everything the agent still remembers, merged with what the live
      // stream already delivered.
      const recent = await api.activity(0);
      for (const l of recent) {
        if (seen.has(l.id)) continue;
        seen.add(l.id);
        lines.push(l);
        lastId = Math.max(lastId, l.id);
      }
      lines.sort((a, b) => a.id - b.id);
      if (lines.length > MAX_LINES) lines.splice(0, lines.length - MAX_LINES);
    } catch (err) {
      console.error(err);
    }
  }
  render();
  renderStatus();
}

function close(): void {
  el().hidden = true;
  setWindow("normal");
  localStorage.setItem("nodex.console", "closed");
}

type WindowState = "normal" | "minimized" | "maximized";
let windowState: WindowState = "normal";
let restoreStyle = "";

/** macOS-style window states: minimized shows only the title bar. */
function setWindow(state: WindowState): void {
  const win = el();
  if (windowState === "normal" && state !== "normal") restoreStyle = win.getAttribute("style") ?? "";
  if (state === "normal") {
    if (restoreStyle) win.setAttribute("style", restoreStyle);
    else win.removeAttribute("style");
  } else {
    win.removeAttribute("style"); // the CSS for each state positions the window
  }
  windowState = state;
  win.classList.toggle("minimized", state === "minimized");
  win.classList.toggle("maximized", state === "maximized");
  $("#console-max").title = state === "maximized" ? "Restore" : "Maximize";
  $("#console-min").title = state === "minimized" ? "Restore" : "Minimize";
  if (state !== "minimized" && follow) body().scrollTop = body().scrollHeight;
}

export function toggleConsole(): void {
  if (isOpen()) close();
  else void open();
}

function setFilter(f: Filter): void {
  filter = f;
  localStorage.setItem("nodex.console.filter", f);
  document.querySelectorAll<HTMLButtonElement>("#console [data-filter]").forEach((b) =>
    b.classList.toggle("active", b.dataset.filter === f));
  render();
}

/** Drag the window by its title bar. */
function draggable(): void {
  const win = el();
  const bar = $("#console .console-bar");
  let start: { x: number; y: number; left: number; top: number } | null = null;
  bar.addEventListener("pointerdown", (e) => {
    if ((e.target as HTMLElement).closest("button") || windowState !== "normal") return;
    const r = win.getBoundingClientRect();
    start = { x: e.clientX, y: e.clientY, left: r.left, top: r.top };
    bar.setPointerCapture(e.pointerId);
  });
  bar.addEventListener("pointermove", (e) => {
    if (!start) return;
    const left = Math.max(0, Math.min(window.innerWidth - 120, start.left + e.clientX - start.x));
    const top = Math.max(0, Math.min(window.innerHeight - 40, start.top + e.clientY - start.y));
    Object.assign(win.style, { left: `${left}px`, top: `${top}px`, bottom: "auto", transform: "none" });
  });
  bar.addEventListener("pointerup", () => (start = null));
}

export function initConsole(): void {
  $("#activity-btn").addEventListener("click", toggleConsole);
  $("#console-close").addEventListener("click", close);
  $("#console-min").addEventListener("click", () => setWindow(windowState === "minimized" ? "normal" : "minimized"));
  $("#console-max").addEventListener("click", () => setWindow(windowState === "maximized" ? "normal" : "maximized"));
  // Double-clicking the title bar toggles maximize, as on macOS.
  $("#console .console-bar").addEventListener("dblclick", (e) => {
    if ((e.target as HTMLElement).closest("button")) return;
    setWindow(windowState === "maximized" ? "normal" : "maximized");
  });
  $("#console-clear").addEventListener("click", () => {
    lines.length = 0;
    render();
  });
  const pause = $("#console-follow");
  pause.addEventListener("click", () => {
    follow = !follow;
    pause.classList.toggle("active", follow);
    pause.title = follow ? "Following new lines (click to pause)" : "Paused (click to follow new lines)";
    if (follow) body().scrollTop = body().scrollHeight;
  });
  body().addEventListener("wheel", () => {
    const b = body();
    const atBottom = b.scrollHeight - b.scrollTop - b.clientHeight < 8;
    if (follow !== atBottom) {
      follow = atBottom;
      pause.classList.toggle("active", follow);
    }
  });
  document.querySelectorAll<HTMLButtonElement>("#console [data-filter]").forEach((b) =>
    b.addEventListener("click", () => setFilter(b.dataset.filter as Filter)));
  setFilter(filter);
  draggable();
  window.addEventListener("keydown", (e) => {
    const typing = (e.target as HTMLElement).closest("input, textarea");
    if (e.key === "`" && !typing) {
      e.preventDefault();
      toggleConsole();
    }
  });
  if (localStorage.getItem("nodex.console") === "open") void open();
}
