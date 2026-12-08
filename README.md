# Nodex

**Nodex learns every network you connect to.**

Nodex is a cross-platform network discovery app. It runs as a small local agent on your computer and gives you a web dashboard on `localhost`. Each time you join a network, Nodex recognises it, finds the devices on it, gathers what it can about each one, and remembers it all. When you come back to a network, you see what changed since your last visit.

> ⚠️ **Status:** early development. The features below describe the planned design.

---

## Features

- **Network fingerprinting:** recognises a network from its gateway MAC, SSID/BSSID, subnet, DHCP server and DNS servers, then loads that network's saved profile when you reconnect.
- **Device discovery:** finds the devices on the local network using several methods (see [Discovery methods](#discovery-methods)).
- **Device profiling:** collects vendor, hostname, OS guess, open ports, running services, model and manufacturer details where the device exposes them.
- **Persistent memory:** stores every network and device it sees, with first-seen and last-seen times and full change history.
- **Change detection:** flags new devices, devices that have gone away, IP changes and newly opened ports.
- **Identity across visits:** links the same device across sessions using several signals, so it copes with MAC randomisation on phones.
- **Live dashboard:** real-time updates over WebSocket, device lists and a topology graph.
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
| Frontend        | SvelteKit or React + Vite (static build, embedded)  |
| Live updates    | WebSocket / Server-Sent Events                      |
| Topology graph  | Cytoscape.js                                        |
| Desktop shell   | Wails (optional, planned)                           |

## Discovery methods

Each method is a self-contained **probe**. Nodex runs whichever probes the current OS and privilege level allow, then merges their results into one record per device.

| Probe                    | What it reveals                                   | Needs privileges |
|--------------------------|---------------------------------------------------|:----------------:|
| OS ARP / neighbour table | IP ↔ MAC of recently seen hosts                   | No               |
| OUI lookup               | Device vendor from MAC prefix                     | No               |
| Reverse DNS              | Hostnames                                         | No               |
| mDNS / Bonjour           | Names, models, services (printers, Apple, Cast)   | No               |
| SSDP / UPnP              | Manufacturer, model, serial (routers, TVs)        | No               |
| NetBIOS / LLMNR          | Windows hostnames and workgroups                  | No               |
| TCP connect scan         | Open ports                                        | No               |
| Banner grabbing          | HTTP server/title, SSH version, TLS certificates  | No               |
| SNMP                     | System description, interfaces                    | No               |
| ARP sweep                | Every live host on the subnet                     | Yes              |
| Passive sniffing         | DHCP fingerprints (OS), hostnames, broadcast chat | Yes              |
| TCP/IP fingerprinting    | OS guess from TTL and TCP window size             | Yes              |
| nmap integration         | Detailed OS and service detection (if installed)  | Depends          |

## Project layout (planned)

```
nodex/
├── cmd/nodex/          # entrypoint
├── internal/
│   ├── netid/          # network fingerprinting
│   ├── probes/         # arp, mdns, ssdp, netbios, portscan, dhcp, ...
│   ├── inventory/      # device merging, identity, confidence scoring
│   ├── store/          # SQLite schema and migrations
│   └── api/            # REST + WebSocket handlers
└── web/                # frontend, embedded into the binary at build time
```

## Getting started

> Build instructions will be added once the first version of the agent is ready.

```sh
# planned
nodex            # start the agent and open the dashboard
nodex --passive  # listen only, send no probes
```

### Privileges

- **Linux:** run as root, or grant the raw-socket capability:
  `sudo setcap cap_net_raw,cap_net_admin+eip ./nodex`
- **macOS:** run with `sudo` for ARP sweeps and packet capture.
- **Windows:** install [Npcap](https://npcap.com/) and run as Administrator for full discovery.

Without these, Nodex still runs and uses only the unprivileged probes.

## Security and responsible use

- The dashboard binds to `127.0.0.1` only and requires an access token.
- The database holds a map of every network you have visited. Treat it as sensitive.
- **Only actively scan networks you own or are authorised to test.** On public, hotel or corporate networks, use passive mode. Port scanning can break acceptable-use policies and, in some places, the law.

## Contributing

Development happens on forks, with changes merged back through pull requests:

1. Fork `SudoCod/nodex`.
2. Create a feature branch: `git checkout -b feature/my-change`.
3. Commit, push to your fork, and open a pull request against `SudoCod/nodex:main`.

## License

Nodex is licensed under the [Apache License 2.0](LICENSE).

Copyright 2026 SudoCod. See [NOTICE](NOTICE) for attribution requirements.
