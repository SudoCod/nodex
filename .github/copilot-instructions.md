# GitHub Copilot instructions

All project instructions for AI assistants live in [AGENTS.md](../AGENTS.md) at the repository
root. Follow it for every change. The most important rules:

- **Consent:** never record or send anything before the user accepts the agreement, and only
  probe networks the user set to active mode with confirmed authorisation. Call
  `sweepAllowed()` right before sending any packet.
- **Traffic:** all probing goes through `discovery.Trickle` (≤ 2/s by default, hard cap 10/s).
  No bursts, no port scans, nothing that needs root.
- **Privacy:** no telemetry or uploads; never commit real MACs, hostnames, SSIDs or IPs.
- **Legal texts:** changing what users agree to means bumping `POLICY_VERSION` in
  `web/ui/src/legal.ts` and `policy.Version` in `internal/policy/policy.go` together.
- **Dashboard:** build DOM with `h()` (never `innerHTML` with network data); run
  `npm run build` in `web/ui` and commit `web/dist`.
- **Database:** append new migrations; never edit existing ones.
- **Checks:** `gofmt -l .`, `go vet ./...`, `go test ./...`, cross-builds for Windows and macOS.
