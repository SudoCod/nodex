# Nodex

[![CI](https://github.com/SudoCod/nodex/actions/workflows/ci.yml/badge.svg)](https://github.com/SudoCod/nodex/actions/workflows/ci.yml)
[![CodeQL](https://github.com/SudoCod/nodex/actions/workflows/codeql.yml/badge.svg)](https://github.com/SudoCod/nodex/actions/workflows/codeql.yml)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

**Nodex learns every network you connect to, and shows it to you as a 3D world.**

Nodex is a cross-platform network discovery app. It runs as a small local agent on your computer and gives you a web dashboard on `localhost`. Each time you join a network, Nodex recognises it, finds the devices on it, gathers what it can about each one, and remembers it all. When you come back to a network, you see what changed since your last visit.

> ⚠️ **Status:** early development. See the [roadmap](#roadmap) for what works today and
> what's planned.

## Quick start

**Download:** grab the archive for your system from the
[releases page](https://github.com/SudoCod/nodex/releases), unpack it and run `nodex`
(`nodex.exe` on Windows).

**Or build from source** (Go 1.26+ and Node.js 20+):

```sh
git clone https://github.com/SudoCod/nodex.git
cd nodex
(cd web/ui && npm ci && npm run build)   # the dashboard
go build -o nodex ./cmd/nodex
./nodex
```

Open **http://127.0.0.1:7878**. No root or admin rights are needed.

On first start Nodex asks you to accept its Terms of Use, Acceptable Use Policy and Privacy
Notice, and every time you join a new network it asks what it may do there (see
[Consent and discovery modes](#consent-and-discovery-modes)). Until you answer, it records nothing
and sends nothing.

---

## Features

- **Network fingerprinting:** recognises a network from its gateway MAC, SSID/BSSID, subnet, DHCP server and DNS servers, then loads that network's saved profile when you reconnect.
- **Device discovery:** finds the devices on the local network using several methods (see [Discovery methods](#discovery-methods)).
- **Device profiling:** collects vendor, hostname, OS guess, open ports, running services, model and manufacturer details where the device exposes them.
- **Persistent memory:** stores every network and device it sees, with first-seen and last-seen times and full change history.
- **Change detection:** flags new devices, devices that have gone away, IP changes and newly opened ports.
- **Identity across visits:** links the same device across sessions using several signals, so it copes with MAC randomisation on phones.
- **3D world view:** every known network floats as a platform around an "Internet" globe. Devices
  appear as 3D models of their type (router, laptop, phone, TV, printer, speaker, camera…), wired
  links as cables with moving packets, Wi-Fi links as radio waves. Click anything for details.
- **Live updates:** new devices, reconnects and scans stream in over Server-Sent Events.
- **Activity console:** a terminal-style window (top-bar button or the `` ` `` key) that shows what
  Nodex is doing right now: every table read, every probe and discovery packet with where it went,
  pass progress, and why it's allowed or idle.
- **Runs anywhere:** a single binary for Linux, macOS and Windows on x86_64 and ARM64.
- **Works without admin rights:** runs in a limited mode by default, and unlocks deeper discovery when it has elevated privileges.
- **Passive mode:** listens without sending probes, for networks you don't control.

## Architecture

Browsers can't scan networks (no raw sockets, ARP or multicast), so Nodex is a **local agent that serves a web UI**:

```
┌──────────────────────────────────────────────────────────┐
│                    Nodex agent (Go binary)               │
│                                                          │
│  ┌────────────┐   ┌─────────────┐   ┌─────────────────┐  │
│  │  Network   │──▶│   Probes    │──▶│   Inventory     │  │
│  │  monitor   │   │ (plugins)   │   │ (merge/identity)│  │
│  └────────────┘   └─────────────┘   └────────┬────────┘  │
│                                              ▼           │
│  ┌────────────────────────┐        ┌─────────────────┐   │
│  │ REST + WebSocket API   │◀──────▶│  SQLite store   │   │
│  └───────────┬────────────┘        └─────────────────┘   │
│              │   embedded web UI (go:embed)              │
└──────────────┼───────────────────────────────────────────┘
               ▼
      http://127.0.0.1:<port>  ← your browser
```

### Tech stack

| Layer           | Technology                                          |
|-----------------|-----------------------------------------------------|
| Agent / backend | Go                                                  |
| Packet capture  | gopacket + libpcap / Npcap (optional)               |
| Storage         | SQLite (`modernc.org/sqlite`, pure Go)              |
| Frontend        | TypeScript + Three.js, built with Vite, embedded     |
| Live updates    | Server-Sent Events                                  |
| Desktop shell   | Wails (optional, planned)                           |

## Discovery methods

Each method is a self-contained **probe**. Nodex runs whichever probes the current OS and privilege level allow, then merges their results into one record per device.

| Probe                    | What it reveals                                   | Needs privileges |
|--------------------------|---------------------------------------------------|:----------------:|
| OS ARP / neighbour table | IP ↔ MAC of recently seen hosts                   | No               |
| OUI lookup               | Device vendor from MAC prefix                     | No               |
| Reverse DNS              | Hostnames                                         | No               |
| mDNS / Bonjour ✅        | Names, models, services (printers, Apple, Cast)   | No               |
| SSDP / UPnP ✅           | Friendly name, manufacturer, model (routers, TVs) | No               |
| NetBIOS / LLMNR          | Windows hostnames and workgroups                  | No               |
| TCP connect scan         | Open ports                                        | No               |
| Banner grabbing          | HTTP server/title, SSH version, TLS certificates  | No               |
| SNMP                     | System description, interfaces                    | No               |
| Slow subnet sweep        | Quiet hosts the OS hasn't talked to yet           | No               |
| Raw ARP sweep            | Every live host, including firewalled ones        | Yes              |
| Passive sniffing         | DHCP fingerprints (OS), hostnames, broadcast chat | Yes              |
| TCP/IP fingerprinting    | OS guess from TTL and TCP window size             | Yes              |
| nmap integration         | Detailed OS and service detection (if installed)  | Depends          |

## Project layout

```
nodex/
├── cmd/nodex/          # entrypoint and flags
├── internal/
│   ├── netinfo/        # detects the current interface, subnet, gateway, DNS, SSID
│   ├── netid/          # network fingerprinting
│   ├── arp/            # reads the OS ARP table (Linux, macOS/BSD, Windows)
│   ├── discovery/      # rate-limited subnet sweep and reverse DNS
│   ├── mdns/           # asks devices to describe themselves over Bonjour
│   ├── ssdp/           # UPnP search and device descriptions
│   ├── oui/            # MAC vendor lookup (IEEE registry, cached)
│   ├── mac/            # MAC address parsing and classification
│   ├── classify/       # device type and connection guesses
│   ├── engine/         # scan loop, change detection, live event hub
│   ├── store/          # SQLite schema, migrations and queries
│   ├── auth/           # dashboard access token and sign-in rate limit
│   └── api/            # REST API and Server-Sent Events stream
└── web/
    ├── ui/             # dashboard source (TypeScript + Three.js)
    ├── dist/           # built dashboard, embedded into the binary (generated, not committed)
    └── fallback/       # page shown when the dashboard wasn't built
```

## Getting started

Ready-made binaries for Linux, macOS and Windows (Intel and ARM) are on the
[releases page](https://github.com/SudoCod/nodex/releases).

To build from source you need Go 1.26 or newer and Node.js 20+. Build with the **latest Go
release**: it includes security fixes for the standard library that older 1.26.x releases lack
(CI checks this with `govulncheck`).

```sh
(cd web/ui && npm ci && npm run build)   # builds the dashboard into web/dist
go build -o nodex ./cmd/nodex            # embeds it into the binary
./nodex
```

`go build` also works without the first step; the agent then shows a page explaining how to
build the dashboard instead of the dashboard itself.

Then open **http://127.0.0.1:7878**. Nodex starts learning the network straight away and keeps
learning slowly in the background (see [Network impact](#network-impact)). On the first run it
downloads the IEEE vendor database (about 4 MB) and the public-domain [iptoasn.com](https://iptoasn.com)
address-owner database (about 11 MB) into the data directory, and refreshes them about once a
month. Owner lookups (which provider or company an internet address belongs to) happen locally;
no address is ever sent anywhere to look it up.

| Flag           | Default                  | Description                                              |
|----------------|--------------------------|----------------------------------------------------------|
| `-addr`        | `127.0.0.1:7878`         | Dashboard address(es), comma-separated                   |
| `-data`        | OS config dir + `/nodex` | Where the database and vendor cache live                 |
| `-passive`     | `false`                  | Send no probes; only read what the OS already knows      |
| `-interval`    | `1m`                     | How often to read the local ARP table (sends no packets) |
| `-probe-rate`  | `2`                      | Maximum probes per second while learning (hard cap: 10)  |
| `-sweep-every` | `30m`                    | Time between background sweep passes                     |
| `-trace-target` | `1.1.1.1`               | Public IPv4 address to trace the route toward; `off` never traces |
| `-routes-per-pass` | `3`                  | Routes to hosts this computer talks to learned per pass (max 10); `0` learns none |
| `-auth`        | `remote`                 | When the access token is needed: `remote` (other machines only) or `always` (this computer too) |
| `-reset-token` | `false`                  | Replace the access token, signing out every device       |
| `-v`           | `false`                  | Verbose logging                                          |

### Using the dashboard from another device

By default the dashboard only listens on `127.0.0.1`. To open it from your phone or another
computer, add an address it can be reached on, ideally a private one such as your Tailscale IP:

```sh
./nodex -addr 127.0.0.1:7878,100.64.0.7:7878
```

On other addresses the dashboard needs **Nodex's access token**, a random secret created on first
start and saved as `access-token` in the data folder (readable only by you). At startup Nodex
prints a sign-in link for each such address:

```
msg="sign in from another device by opening this link once (keep it private)" link=http://100.64.0.7:7878/?token=…
```

Open that link once on the other device, or open the address and paste the token into the
sign-in page. The browser then stays signed in. Scripts can send
`Authorization: Bearer <token>` instead.

- **Sign out** a browser from the globe's panel ("Everything Nodex knows").
- **Lost a device, or shared the link by mistake?** Run `./nodex -reset-token` once: it creates a
  new token and signs out every device.
- Wrong tokens are rate-limited: 10 failed attempts lock a device out for 10 minutes.

### Consent and discovery modes

Nodex never decides on its own to scan a network.

1. **Agreement.** On first start the dashboard shows the Terms of Use, Acceptable Use Policy,
   Privacy Notice and a description of the traffic Nodex sends. Nodex is idle until you accept.
   The agreement is versioned: if it changes, Nodex pauses and asks again. You can reread it or
   withdraw it at any time from **Legal & privacy** at the bottom of the screen; withdrawing stops
   all discovery immediately.
2. **A decision for every network.** When you join a network Nodex hasn't seen, it records only
   the network's identity and asks what it may do there:

   | Mode | What Nodex does | Use it on |
   |------|-----------------|-----------|
   | **Learn actively** | Reads this computer's network tables and slowly probes quiet addresses (see below). Requires you to confirm you own the network or have the owner's permission. | Your own networks, or ones you're authorised to scan |
   | **Passive only** | Reads this computer's network tables. **Sends nothing.** Finds fewer devices. | Networks you don't control: work, school, hotels, public Wi-Fi |
   | **Don't monitor** | Records nothing about the network's devices, and deletes any it had. | Anywhere you'd rather Nodex keep nothing |

   **Beyond the gateway** is a separate choice for each network, next to the local mode:

   | Mode | What Nodex does past your router |
   |------|----------------------------------|
   | **Passive** (default) | Sends nothing past the router. Still shows what this computer already knows: the DNS servers it uses and, if you record them, the hosts it talks to and who owns them. |
   | **Learn the routes** | Traces the route out of the network and, if you record the hosts this computer talks to, slowly learns the route to each of them (see below). Requires you to acknowledge that these probes reach routers run by your provider and other organisations. |

   So a network can be passive locally but learn routes beyond the gateway, or the other way
   round. Not monitoring a network (or leaving it undecided) sends nothing on either side.

   The two pills in the top bar show the current network's local mode and its mode beyond the
   gateway, and change them. Every
   decision is recorded with a timestamp in the network's activity log. **Forget network**
   deletes everything about a network.
3. **`-passive`** starts the agent in passive mode for every network; active mode can't be
   chosen in the dashboard until you restart without it.

These rules are enforced by the agent, not just the dashboard: the API refuses active mode
without the authorisation confirmation, and the sweep checks permission before every packet.

### Network impact

Nodex learns networks **slowly** and never floods them.

- **Every minute** it reads this computer's own ARP table. This sends nothing.
- **Only on networks you set to active**, in the background it sends one tiny UDP packet at a time to addresses it hasn't heard from,
  at most `-probe-rate` per second (2 by default, never more than 10). Each packet makes the OS
  send a single ARP request. Hosts the OS already knows are skipped.
- A full pass runs **when you join a network** and then every **30 minutes**. On a /24 that's
  about 250 small packets spread over ~2 minutes, then silence until the next pass.
- **Once per pass** (active networks only) it asks devices to describe themselves: up to 3
  Multicast DNS (Bonjour) packets and 1 SSDP (UPnP) search. Like the OS's own Bonjour service,
  it listens for the Bonjour answers on the mDNS multicast address, but only for the few seconds
  after its own questions. For each device with a UPnP description, it downloads that small file
  from the device itself (no redirects, 64 KB limit, at the probe rate), at most once a day. It
  records announced names, models, manufacturers and service types, never serial numbers.
- **Once per pass** (active networks only), if the router publishes a UPnP internet-gateway
  description, it asks the router for its public address with one small UPnP request
  (`GetExternalIPAddress`) sent to the router itself. This shows whether the network is behind
  carrier-grade or double NAT, and a change of public address is recorded in the history.
- **Every 6 hours** (only with beyond the gateway set to "learn the routes") it traces the route out, like
  `traceroute`: one small probe per hop toward `-trace-target` (1.1.1.1 by default), at the
  probe rate, at most 16 hops, stopping at the target or after 5 hops that don't answer. These
  probes leave your network: the routers of your provider and beyond answer them. No root or
  admin rights are needed (Linux uses the same method as `tracepath`, Windows the same API as
  `tracert`, macOS runs `traceroute` one hop at a time). `-trace-target off` turns this off.
- **Route learning** (beyond the gateway set to "learn the routes", with "record the hosts this computer talks to" on): in the
  background it also traces the route to the hosts this computer **already talks to**, the same
  way, to learn how packets reach them and which routers are in between. One trace at a time,
  at most 3 destinations per pass (`-routes-per-pass`, 0 turns it off), each at most once a
  week; then it looks up the routers' names (router names often say where they are), at most 32
  per pass. It never picks hosts on its own.
- **After each pass** (active networks only) it asks each device it knows for its NetBIOS name,
  the computer name Windows PCs, Samba servers and many NAS boxes answer to: one small UDP packet
  to port 137 of the device (like `nbtstat -A`), one device at a time at the probe rate, and at
  most once a day per device, whether it answered or not. It records the name; it ignores
  everything else in the reply.
- **Hostnames** are looked up once per device, at most two queries at a time, and cached for
  6 hours.
- **Internet hosts this computer talks to** are recorded only if you turn this on in the Internet
  panel (off by default). Nodex then reads this computer's own connection table (like `netstat`)
  at each refresh, which sends nothing. On active networks it also looks up the hosts' names with
  reverse DNS: at most 32 new names per refresh, cached like device names. Hosts not seen for 30
  days are deleted, at most 500 are kept per network, and turning the option off deletes them all.
- **Scan** in the dashboard reads the ARP table now and starts a pass if none is running. It's
  rate-limited like everything else.

On networks in passive mode, or with `-passive`, Nodex sends no probes at all.

#### If few devices describe themselves

- **Host firewall:** SSDP (UPnP) devices always answer by unicast, which stateful firewalls such as
  `ufw` drop. To allow the replies from your own network only, for example:
  `sudo ufw allow proto udp from 192.168.1.0/24 port 1900`. Bonjour answers use multicast and
  are allowed by default firewall rules.
- **The network itself:** many routers, mesh systems and shared or guest Wi-Fi networks filter
  multicast between clients. Then only some devices hear the questions, and there's nothing
  Nodex can do about it.

Build for another OS with `GOOS`/`GOARCH`, for example
`GOOS=windows GOARCH=amd64 go build -o nodex.exe ./cmd/nodex`.

Run the tests with `go test ./...`.

### Working on the dashboard

The dashboard is built into `web/dist`, which is generated and not committed. You need
Node.js 20+:

```sh
cd web/ui
npm ci
npm run dev      # hot-reloading dev server; proxies /api to an agent on 127.0.0.1:7878
npm run build    # type-checks and writes web/dist; rebuild the Go binary afterwards
```

Set `NODEX_URL` to point the dev server at an agent elsewhere.

### Releases

Pushing a tag such as `v0.1.0` runs `.github/workflows/release.yml`: it builds the dashboard,
runs the checks, builds binaries for Linux, macOS and Windows (amd64 and arm64) with the dashboard
embedded, and publishes them with a `SHA256SUMS` file as a GitHub release.

### API

| Method & path                        | Description                         |
|--------------------------------------|-------------------------------------|
| `GET /api/session`                   | Whether this client needs the access token, and is signed in |
| `POST /api/login`                    | Sign in: `{"token": "..."}`; sets the session cookie |
| `POST /api/logout`                   | Sign out this browser               |
| `GET /api/status`                    | Current connection, scan state and path to the internet (`upstream`) |
| `GET /api/graph`                     | All networks with classified devices |
| `GET /api/activity`                  | Recent activity-console lines (`?after=ID`) |
| `GET /api/networks`                  | All known networks                  |
| `GET /api/networks/{id}`             | One network                         |
| `PATCH /api/networks/{id}`           | Rename: `{"name": "..."}`           |
| `PUT /api/networks/{id}/mode`        | Set mode: `{"mode": "active"\|"passive"\|"ignored", "authorized": true}` |
| `PUT /api/networks/{id}/upstream-mode` | Beyond the gateway: `{"mode": "active"\|"passive", "acknowledged": true}` |
| `DELETE /api/networks/{id}`          | Forget a network and all its data   |
| `GET /api/consent`                   | Agreement version and whether it's accepted |
| `POST /api/consent`                  | Accept: `{"version", "terms", "authorized_use", "privacy"}` |
| `DELETE /api/consent`                | Withdraw the agreement (stops discovery) |
| `GET /api/networks/{id}/devices`     | Devices on a network                |
| `GET /api/networks/{id}/events`      | Change history (`?limit=`)          |
| `GET /api/networks/{id}/path`         | Last traced route to the internet   |
| `GET /api/remote-networks`            | Everything beyond the gateway, grouped by owning organisation, with what's identified about each host |
| `GET /api/networks/{id}/remote-hosts` | Internet hosts this computer talked to on that network (`?limit=`) |
| `PUT /api/settings/record-connections` | Record remote hosts: `{"enabled": true\|false}`; `false` deletes them |
| `POST /api/scan`                     | Start a scan now                    |
| `GET /api/stream`                    | Live updates (Server-Sent Events)   |

Requests other than `GET` must send an `X-Nodex` header.

### Privileges

- **Linux:** run as root, or grant the raw-socket capability:
  `sudo setcap cap_net_raw,cap_net_admin+eip ./nodex`
- **macOS:** run with `sudo` for ARP sweeps and packet capture.
- **Windows:** install [Npcap](https://npcap.com/) and run as Administrator for full discovery.

Without these, Nodex still runs and uses only the unprivileged probes. Everything in the current
version works without elevated privileges.

## Roadmap

**Working today**

- [x] Network detection and fingerprinting (Linux, macOS, Windows)
- [x] Device discovery from the OS ARP table and a slow, rate-limited sweep
- [x] Vendor lookup (IEEE OUI), reverse DNS, randomized-MAC detection
- [x] Device type and connection guesses (Wi-Fi, wired)
- [x] History: first seen, last seen, change events per network
- [x] 3D dashboard with live updates
- [x] Passive mode
- [x] Agreement on first start and a per-network permission decision

**Next**

- [x] mDNS / Bonjour and SSDP / UPnP: devices' own names, models and services
- [x] NetBIOS names (Windows PCs, Samba servers, NAS boxes)
- [x] Upstream map (beyond the gateway): DNS servers, VPN / Tailscale / virtual interfaces, the router's
  public address and NAT type
- [x] Upstream map: remote hosts this computer talks to (from the OS connection table, opt-in)
- [x] Upstream map: the route beyond the gateway (traceroute through the provider)
- [x] Upstream map: who owns each public address (offline ASN database)
- [x] Route learning: how packets reach each host this computer talks to, and the routers in between
- [x] Upstream map in the 3D world: every organisation as its own platform (like a local network),
  with its servers, the routers on your route, and what's identified about each (service,
  region/city from host-name codes, what it's used for)
- [ ] Port scan and banner grabbing for services
- [ ] Optional privileged mode: ARP sweep, DHCP fingerprinting, OS detection
- [x] Access token for using the dashboard from other machines
- [x] Listening on several addresses at once (for example localhost and Tailscale)
- [ ] Release binaries for each platform

## Security and responsible use

> **Legal notice.** Only scan networks you own or have explicit permission to scan. Unauthorised
> scanning may be illegal where you are. Nodex is provided "as is" under the Apache License 2.0;
> you're responsible for using it lawfully. Nothing in Nodex is legal advice.

- The dashboard binds to `127.0.0.1` by default and rejects requests whose `Host` isn't a loopback
  name, which blocks DNS-rebinding attacks.
- `-addr` takes several addresses, for example `-addr 127.0.0.1:7878,100.64.0.7:7878` to reach
  the dashboard locally and over Tailscale. Requests must then use one of those IPs (or a
  loopback name) as the host; other names are refused, so DNS rebinding stays blocked. Binding to
  `0.0.0.0` or a hostname turns that check off.
- **Access token.** On any address other than localhost, the dashboard and API need Nodex's
  access token (see [Using the dashboard from another device](#using-the-dashboard-from-another-device)).
  Requests on localhost come from your own computer and don't need it, unless you run with
  `-auth always` (useful on computers shared with other people).
- The token travels with every request, so only expose the dashboard over connections you trust
  or that are encrypted, such as Tailscale or another VPN. Plain HTTP on a shared LAN or the
  internet lets others on that network read it. Never bind to a public address.
- The database holds a map of every network you have visited. Treat it as sensitive.
- Found a vulnerability? Please report it privately; see [SECURITY.md](SECURITY.md).
- **Only actively scan networks you own or are authorised to test.** On public, hotel or corporate networks, use passive mode. Port scanning can break acceptable-use policies and, in some places, the law.

## Contributing

Contributions are welcome. Development happens on forks, with changes merged back through pull
requests to `SudoCod/nodex:main`.

Read **[CONTRIBUTING.md](CONTRIBUTING.md)** first. It covers the required tools (Go 1.26+, and
Node.js 20+ for dashboard work), the branch workflow, the checks every pull request must pass, and
the rules for discovery probes and test data.

Using an AI coding assistant? It should follow **[AGENTS.md](AGENTS.md)**, which most tools read
automatically (Claude Code through `CLAUDE.md`, GitHub Copilot through
`.github/copilot-instructions.md`). It spells out the consent, traffic, privacy and legal rules
that every change must keep.

## License

Nodex is licensed under the [Apache License 2.0](LICENSE).

Copyright 2026 SudoCod. See [NOTICE](NOTICE) for attribution requirements.
