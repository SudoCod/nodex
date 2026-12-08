// Agreement, per-network permission and legal dialogs.
import { api, type Consent, type Network, type NetworkMode, type UpstreamMode } from "./api";
import { h, when } from "./dom";
import { LEGAL_NOTICE, modeInfo, POLICY_VERSION, sections, upstreamModeInfo, type LegalSection } from "./legal";

type Mode = Exclude<NetworkMode, "">;

interface Modal {
  root: HTMLElement;
  close(): void;
}

let openModals = 0;
export const modalOpen = () => openModals > 0;

function modal(content: HTMLElement, opts: { blocking?: boolean; wide?: boolean; onClose?: () => void } = {}): Modal {
  const box = h("div", { class: `modal${opts.wide ? " wide" : ""}`, role: "dialog", "aria-modal": "true" }, content);
  const root = h("div", { class: "modal-backdrop" }, box);
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    openModals--;
    root.classList.add("out");
    window.removeEventListener("keydown", onKey);
    setTimeout(() => root.remove(), 200);
    opts.onClose?.();
  };
  const onKey = (e: KeyboardEvent) => {
    if (e.key === "Escape" && !opts.blocking) close();
  };
  if (!opts.blocking) {
    root.addEventListener("mousedown", (e) => e.target === root && close());
    box.prepend(h("button", { class: "close", type: "button", "aria-label": "Close", onclick: close }, "×"));
  }
  window.addEventListener("keydown", onKey);
  document.body.append(root);
  openModals++;
  return { root, close };
}

function legalNotice(): HTMLElement {
  return h("div", { class: "notice" },
    h("strong", {}, "Legal notice. "),
    LEGAL_NOTICE,
  );
}

function section(s: LegalSection, open = false): HTMLElement {
  return h("details", { class: "doc", open },
    h("summary", {}, h("b", {}, s.title), h("span", {}, s.summary)),
    ...s.body.map((p) => h("p", {}, p)),
  );
}

function check(label: string, onChange: () => void): { el: HTMLElement; input: HTMLInputElement } {
  const input = h("input", { type: "checkbox", onchange: onChange });
  return { el: h("label", { class: "check" }, input, h("span", {}, label)), input };
}

// ------------------------------------------------------------ agreement

/** The agreement shown on first start, and whenever the terms change. */
export function showAgreement(consent: Consent, onAccepted: () => void): void {
  if (consent.version !== POLICY_VERSION) {
    // The agent and dashboard disagree about the terms; refuse to continue.
    modal(h("div", {},
      h("h2", {}, "Version mismatch"),
      h("p", {}, "This dashboard and the Nodex agent are from different versions. Rebuild the agent so both show the same terms."),
    ), { blocking: true });
    return;
  }
  const changed = !!consent.accepted_version && consent.accepted_version !== consent.version;
  const checks = [
    check("I have read and accept the Terms of Use and the Acceptable Use Policy.", () => update()),
    check("I will only use active discovery on networks I own or have explicit permission to scan, and I'm responsible for following the laws that apply to me.", () => update()),
    check("I understand that Nodex stores information about devices on this computer, and I'll handle it as described in the Privacy Notice.", () => update()),
  ];
  const error = h("p", { class: "error", hidden: true });
  const accept = h("button", { class: "primary", type: "button", disabled: true }, "Accept and continue") as HTMLButtonElement;
  const update = () => (accept.disabled = !checks.every((c) => c.input.checked));

  const m = modal(h("div", {},
    h("div", { class: "eyebrow" }, changed ? "Updated terms" : "Welcome to Nodex"),
    h("h2", {}, changed ? "The terms have changed" : "Before Nodex looks at any network"),
    h("p", { class: "lead" },
      changed
        ? "Nodex has paused discovery until you read and accept the updated terms."
        : "Nodex learns about the networks you connect to and the devices on them. Please read how it works and what you agree to. Until you accept, Nodex records nothing and sends nothing."),
    legalNotice(),
    h("div", { class: "docs" }, ...sections.map((s) => section(s))),
    h("div", { class: "checks" }, ...checks.map((c) => c.el)),
    error,
    h("div", { class: "modal-actions" },
      h("span", { class: "note" }, `Agreement version ${POLICY_VERSION}`),
      h("button", {
        class: "ghost",
        type: "button",
        onclick: () => {
          error.hidden = false;
          error.textContent = "Without your agreement Nodex stays idle: it records nothing and sends nothing. You can close this page or stop the agent.";
        },
      }, "Decline"),
      accept,
    ),
  ), { blocking: true, wide: true });

  accept.addEventListener("click", async () => {
    accept.disabled = true;
    try {
      await api.accept(POLICY_VERSION);
      m.close();
      onAccepted();
    } catch (err) {
      error.hidden = false;
      error.textContent = `Could not save your agreement: ${(err as Error).message}`;
      accept.disabled = false;
    }
  });
}

// ------------------------------------------------------- network decision

/**
 * Asks what Nodex may do on a network. Used when joining a network for the
 * first time (isNew) and when changing a network's mode later.
 */
export function showNetworkMode(
  network: Network,
  opts: { isNew: boolean; forcedPassive: boolean; onDone: () => void; onLater?: () => void },
): void {
  let choice: Mode | null = network.mode || null;
  const error = h("p", { class: "error", hidden: true });
  const authorize = check("I own this network, or its owner or administrator has given me explicit permission to scan it.", () => update());
  authorize.input.checked = network.mode === "active" && network.authorized;
  const authorizeBox = h("div", { class: "authorize" }, authorize.el);
  const confirm = h("button", { class: "primary", type: "button" }, opts.isNew ? "Confirm" : "Save") as HTMLButtonElement;

  const cards = (["active", "passive", "ignored"] as const).map((mode) => {
    const info = modeInfo[mode];
    const disabled = mode === "active" && opts.forcedPassive;
    const input = h("input", { type: "radio", name: "mode", value: mode, disabled }) as HTMLInputElement;
    input.checked = choice === mode;
    input.addEventListener("change", () => {
      choice = mode;
      update();
    });
    return h("label", { class: `mode-card ${mode}${disabled ? " disabled" : ""}` },
      input,
      h("div", {},
        h("div", { class: "mode-title" }, info.title, h("span", { class: "tag" }, info.tag)),
        h("p", {}, info.description),
        h("p", { class: "note" }, disabled ? "Unavailable: the agent was started with -passive." : info.finds),
      ),
    );
  });

  const update = () => {
    authorizeBox.hidden = choice !== "active";
    confirm.disabled = !choice || (choice === "active" && !authorize.input.checked);
    cards.forEach((c) => c.classList.toggle("selected", (c.querySelector("input") as HTMLInputElement).checked));
  };

  const facts = [
    network.ssid ? ["Wi-Fi", network.ssid] : null,
    ["Address range", network.subnet],
    ["Gateway", network.gateway_ip],
  ].filter(Boolean) as string[][];

  const m = modal(h("div", {},
    h("div", { class: "eyebrow" }, opts.isNew ? "New network" : "Local network"),
    h("h2", {}, opts.isNew ? `You joined ${network.name}` : `What may Nodex do on ${network.name}?`),
    h("dl", { class: "facts compact" }, ...facts.flatMap(([k, v]) => [h("dt", {}, k), h("dd", { class: "mono" }, v)])),
    opts.isNew
      ? h("p", { class: "lead" }, "Nodex hasn't recorded anything on this network yet. Choose what it may do here. You can change this at any time.")
      : null,
    h("div", { class: "modes" }, ...cards),
    authorizeBox,
    h("p", { class: "note" }, "This is about your local network only. What Nodex may do beyond the gateway (tracing routes on the internet) is a separate choice, passive until you change it."),
    h("details", { class: "explain" },
      h("summary", {}, "What's the difference, and which should I choose?"),
      h("p", {}, "Choose ", h("b", {}, "Learn actively"), " only on a network you own, such as your home network, or where the owner has allowed it."),
      h("p", {}, "Choose ", h("b", {}, "Passive only"), " on networks you don't control, such as work, school, hotels, cafés or public Wi-Fi, if you'd still like to see what this computer already knows. Passive mode sends nothing at all."),
      h("p", {}, "Choose ", h("b", {}, "Don't monitor"), " if you'd rather Nodex keep nothing about this network."),
      h("p", { class: "note" }, "If you're not sure whether you're authorised, choose Passive or Don't monitor."),
    ),
    legalNotice(),
    error,
    h("div", { class: "modal-actions" },
      h("span", { class: "spacer" }),
      opts.isNew
        ? h("button", { class: "ghost", type: "button", onclick: () => { m.close(); opts.onLater?.(); } }, "Decide later")
        : h("button", { class: "ghost", type: "button", onclick: () => m.close() }, "Cancel"),
      confirm,
    ),
  ), { blocking: opts.isNew, wide: true });

  confirm.addEventListener("click", async () => {
    if (!choice) return;
    confirm.disabled = true;
    try {
      await api.setMode(network.id, choice, choice === "active" && authorize.input.checked);
      m.close();
      opts.onDone();
    } catch (err) {
      error.hidden = false;
      error.textContent = (err as Error).message;
      confirm.disabled = false;
    }
  });
  update();
}

/** What Nodex may do beyond a network's gateway: a choice separate from the local mode. */
export function showUpstreamMode(network: Network, opts: { forcedPassive: boolean; onDone: () => void }): void {
  let choice: UpstreamMode = network.upstream_mode;
  const error = h("p", { class: "error", hidden: true });
  const ack = check("I understand that these probes leave my network and reach routers run by my internet provider and other organisations, and I'm allowed to send them from this network.", () => update());
  ack.input.checked = network.upstream_mode === "active";
  const ackBox = h("div", { class: "authorize" }, ack.el);
  const confirm = h("button", { class: "primary", type: "button" }, "Save") as HTMLButtonElement;
  const unmonitored = network.mode === "" || network.mode === "ignored";

  const cards = (["passive", "active"] as const).map((mode) => {
    const info = upstreamModeInfo[mode];
    const disabled = mode === "active" && (opts.forcedPassive || unmonitored);
    const input = h("input", { type: "radio", name: "upstream", value: mode, disabled }) as HTMLInputElement;
    input.checked = choice === mode;
    input.addEventListener("change", () => {
      choice = mode;
      update();
    });
    return h("label", { class: `mode-card ${mode}${disabled ? " disabled" : ""}` },
      input,
      h("div", {},
        h("div", { class: "mode-title" }, info.title, h("span", { class: "tag" }, info.tag)),
        h("p", {}, info.description),
        disabled
          ? h("p", { class: "note" }, opts.forcedPassive ? "Unavailable: the agent was started with -passive." : "Choose active or passive for the local network first.")
          : null,
      ),
    );
  });
  const update = () => {
    ackBox.hidden = choice !== "active";
    confirm.disabled = choice === "active" && !ack.input.checked;
    cards.forEach((c) => c.classList.toggle("selected", (c.querySelector("input") as HTMLInputElement).checked));
  };

  const m = modal(h("div", {},
    h("div", { class: "eyebrow" }, "Beyond the gateway"),
    h("h2", {}, `What may Nodex do past the router of ${network.name}?`),
    h("p", { class: "lead" }, "This is separate from the local network's mode. Passive sends nothing past your router; active slowly traces routes to learn what lies between you and the hosts you use."),
    h("div", { class: "modes" }, ...cards),
    ackBox,
    legalNotice(),
    error,
    h("div", { class: "modal-actions" },
      h("span", { class: "spacer" }),
      h("button", { class: "ghost", type: "button", onclick: () => m.close() }, "Cancel"),
      confirm,
    ),
  ), { wide: true });

  confirm.addEventListener("click", async () => {
    confirm.disabled = true;
    try {
      await api.setUpstreamMode(network.id, choice, choice === "active" && ack.input.checked);
      m.close();
      opts.onDone();
    } catch (err) {
      error.hidden = false;
      error.textContent = (err as Error).message;
      confirm.disabled = false;
    }
  });
  update();
}

// ----------------------------------------------------------- legal centre

export function showLegal(consent: Consent, onWithdrawn: () => void): void {
  const m = modal(h("div", {},
    h("div", { class: "eyebrow" }, "Legal & privacy"),
    h("h2", {}, "Terms, policies and your choices"),
    h("p", { class: "lead" },
      consent.accepted && consent.accepted_at
        ? `You accepted agreement version ${consent.version} on ${when(consent.accepted_at)}.`
        : "You haven't accepted the current agreement, so Nodex is idle."),
    legalNotice(),
    h("div", { class: "docs" }, ...sections.map((s) => section(s, true))),
    consent.forced_passive
      ? h("p", { class: "note" }, "This agent was started with -passive: it sends no probes on any network.")
      : null,
    h("div", { class: "modal-actions" },
      h("span", { class: "note" }, `Agreement version ${consent.version}`),
      consent.accepted
        ? h("button", {
            class: "ghost danger",
            type: "button",
            onclick: async () => {
              if (!confirm("Withdraw your agreement? Nodex stops all discovery immediately. Data it already recorded stays on this computer until you delete it.")) return;
              await api.withdraw();
              m.close();
              onWithdrawn();
            },
          }, "Withdraw agreement")
        : null,
      h("button", { class: "primary", type: "button", onclick: () => m.close() }, "Close"),
    ),
  ), { wide: true });
}

// ---------------------------------------------------------- mode labels

export const modeLabel: Record<NetworkMode, string> = {
  "": "Decision needed",
  active: "Learning actively",
  passive: "Passive",
  ignored: "Not monitored",
};
