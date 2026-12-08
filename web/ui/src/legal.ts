// The agreement shown to users. Its version must match policy.Version in
// internal/policy/policy.go: when you change what users agree to, bump both,
// and every user is asked to accept again before Nodex resumes.

export const POLICY_VERSION = "2026-12-09";

export interface LegalSection {
  id: string;
  title: string;
  summary: string;
  body: string[];
}

export const LEGAL_NOTICE =
  "Only scan networks you own or have explicit permission to scan. Unauthorised scanning may be illegal where you are.";

export const sections: LegalSection[] = [
  {
    id: "terms",
    title: "Terms of Use",
    summary: "Nodex is provided as-is under the Apache License 2.0. You are responsible for how you use it.",
    body: [
      "Nodex is open-source software licensed under the Apache License, Version 2.0. It is provided \"AS IS\", without warranties or conditions of any kind. The authors and contributors are not liable for any damage or legal consequences arising from its use.",
      "By using Nodex you confirm that you are legally able to agree to these terms, and that you will use Nodex in accordance with the Acceptable Use Policy below and the laws that apply to you.",
      "These terms may change. When they do, Nodex stops discovering and asks you to read and accept the new version before continuing.",
      "Nothing in Nodex, including these texts, is legal advice. If you are unsure whether you may scan a network, ask its owner or a lawyer before you do.",
    ],
  },
  {
    id: "aup",
    title: "Acceptable Use Policy",
    summary: "Active discovery only on networks you own or have permission to scan. Use passive mode everywhere else.",
    body: [
      "You may use active discovery only on networks that you own, or for which you have the explicit permission of the owner or administrator. Your home network is usually fine; networks at work, school, hotels, cafés, airports and other public places usually are not, unless their operator has allowed it.",
      "Many countries treat scanning or probing computers without authorisation as an offence or a breach of contract, for example under computer-misuse and cybercrime laws and the acceptable-use terms of network providers. The rules differ between countries and between networks, and you are responsible for following the ones that apply to you.",
      "You must not use Nodex to gain unauthorised access, to disrupt networks or devices, to track or monitor people without a lawful basis, or to collect information about others in a way that breaks privacy or data-protection laws.",
      "When you join a network for the first time, Nodex asks what it may do there. Choose \"Passive\" or \"Don't monitor\" whenever you aren't sure you are authorised.",
    ],
  },
  {
    id: "privacy",
    title: "Privacy Notice",
    summary: "Everything stays on this computer. Device details can be personal data, so handle them with care.",
    body: [
      "What Nodex records: for each network you allow, its name, Wi-Fi name (SSID), address range, gateway and DNS servers, and, in active mode, the public internet address its router reports; and for each device seen on it, its IP and MAC address, vendor, hostname, and when it was first and last seen.",
      "Only if you turn it on (it is off by default): the internet hosts this computer talks to while on each network you allow, read from this computer's own connection table: their address, name, the ports used, and when. This is close to a record of where you go online. Hosts not seen for 30 days are deleted, at most 500 are kept per network, and turning the option off deletes them all.",
      "Where it is kept: only in a local database in Nodex's data folder on this computer. Nodex has no accounts, analytics or telemetry, and never uploads what it learns. The only outbound requests besides discovery are downloading two public databases about once a month: the IEEE vendor list, and the iptoasn.com list of which organisation owns which internet addresses. Looking an address up in them happens on this computer; no address is ever sent anywhere to be looked up.",
      "Your responsibility: MAC addresses, hostnames and presence information can identify people and are personal data in many jurisdictions (for example under the GDPR). Only collect what you have a legitimate reason to collect, keep the data secure, and delete it when you no longer need it.",
      "Your controls: choose \"Don't monitor\" for a network to delete its devices (and any recorded internet hosts) and stop recording, use \"Forget network\" to delete everything about it, or withdraw your agreement to stop all discovery. Deleting Nodex's data folder removes everything.",
    ],
  },
  {
    id: "activity",
    title: "What Nodex sends on the network",
    summary: "Passive mode sends nothing. Active mode sends at most a couple of tiny packets per second, then stays quiet.",
    body: [
      "Passive mode: Nodex only reads what this computer already knows about the network (its ARP table). It sends no packets of its own. You will only see devices that have talked to this computer recently.",
      "Active mode: in addition, Nodex slowly sends one tiny packet at a time to addresses it hasn't heard from, at most 2 per second by default (never more than 10). A full pass runs when you join the network and then every 30 minutes; in between it is silent. It also looks up device names from the network's DNS server, at most two at a time, and caches the answers for hours.",
      "Also in active mode, once per pass, Nodex asks devices to describe themselves using the standard local discovery protocols that phones and computers already use: up to three Multicast DNS (Bonjour) questions and one SSDP (UPnP) search. Like the operating system's own Bonjour service, it listens for the Bonjour answers on the shared multicast address, but only for the few seconds after its own questions. For each device that publishes a UPnP description, Nodex downloads that small file from the device, at the same slow rate and at most once a day. From these answers it records the device's announced name, model, manufacturer and service types; it never records serial numbers.",
      "Also in active mode, once per pass, if the network's router describes its internet connection over UPnP, Nodex asks the router (and only the router) for its public internet address with one small request. It uses the answer to show how the network reaches the internet, for example whether your provider shares one address between customers.",
      "Also in active mode, after each pass, Nodex asks each device it has found for its NetBIOS name (the computer name Windows PCs, file servers and many network drives answer to): one small packet to the device, one device at a time at the same slow rate, at most once a day per device. It records only the name.",
      "Beyond the gateway is set separately for each network and is passive (sends nothing past your router) unless you turn it on. If you set it to active, then about every 6 hours Nodex traces the route from your network to the internet, like the traceroute tool: one small packet per step toward a single public address (1.1.1.1 unless you choose another or turn it off), at the same slow rate, at most 16 steps. These packets leave your network, and the routers of your internet provider and beyond answer them. Nodex records which routers answered and how long they took.",
      "If beyond the gateway is active and you also chose to record the internet hosts this computer talks to, Nodex slowly learns how packets reach those hosts, the same way: one trace at a time, a few per pass, each host at most once a week, and it looks up the names of the routers on the way. It only traces hosts this computer already talks to; it never picks hosts on its own.",
      "Nodex never scans ports, guesses passwords, exploits devices, probes internet hosts or sends anything beyond the above.",
    ],
  },
];

/** What Nodex may do beyond a network's gateway, chosen separately from its local mode. */
export const upstreamModeInfo = {
  passive: {
    title: "Passive beyond the gateway",
    tag: "Sends nothing past the router",
    description:
      "Nodex sends nothing beyond your router. It still shows what this computer already knows: the DNS servers it uses, and (if you record them) the internet hosts it talks to, with who owns them.",
  },
  active: {
    title: "Learn the routes beyond the gateway",
    tag: "Probes leave your network",
    description:
      "Nodex traces the route out of your network every 6 hours and, if you record the hosts this computer talks to, slowly learns the route to each of them: one small probe per step, at most 2 per second, each host at most once a week. It also looks up the routers' names.",
  },
} as const;

export const modeInfo = {
  active: {
    title: "Learn actively",
    tag: "Owner or permission",
    description:
      "Reads this computer's network tables, slowly sends tiny packets to find quiet devices, and asks devices to describe themselves (Bonjour/UPnP/NetBIOS). At most 2 packets per second, a pass every 30 minutes.",
    finds: "Finds nearly every device on the network, often with its real name and model.",
  },
  passive: {
    title: "Passive only",
    tag: "Sends nothing",
    description:
      "Only reads what this computer already knows about the network. Sends no packets of its own, so it's invisible to the network.",
    finds: "Finds devices this computer has recently talked to, often the router and a few others. More appear over time.",
  },
  ignored: {
    title: "Don't monitor",
    tag: "Records nothing",
    description: "Nodex remembers only your choice for this network and records nothing about its devices.",
    finds: "Nothing is shown for this network.",
  },
} as const;
