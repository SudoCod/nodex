# Contributing to Nodex

Thanks for helping build Nodex. This guide covers what you need installed, how the code is laid
out, and what a pull request needs before it can be merged.

If you use an AI coding assistant, point it at [AGENTS.md](AGENTS.md). It contains the same rules
in more detail, written for AI tools, so generated changes follow the project's conventions.

## Requirements

| Tool    | Version | Needed for                                     |
|---------|---------|------------------------------------------------|
| Go      | 1.26+ (use the latest release) | Building and testing the agent |
| Node.js | 20+     | Building the dashboard (`web/ui`)              |
| Git     | any     | —                                              |

Optional, for testing discovery features:

- **Linux:** `nmcli`, `iw` or `iwgetid` (Wi-Fi name detection)
- **Windows:** [Npcap](https://npcap.com/) for future packet-capture probes

## Workflow

All changes go through pull requests from forks. Nobody pushes to `SudoCod/nodex` directly.

```sh
# one-time setup
gh repo fork SudoCod/nodex --clone
cd nodex
git remote -v        # origin = your fork, upstream = SudoCod/nodex

# for each change
git fetch upstream
git checkout -b feature/short-description upstream/main
# ...work, commit...
git push -u origin feature/short-description
gh pr create --repo SudoCod/nodex --base main
```

Branch names: `feature/…`, `fix/…`, `docs/…` or `refactor/…`.

Keep your fork's `main` in sync with `git fetch upstream && git checkout main && git merge --ff-only upstream/main`.

## Building and running

```sh
go build -o nodex ./cmd/nodex
./nodex                    # dashboard on http://127.0.0.1:7878
./nodex -passive -v        # sends no probes, verbose logs
./nodex -data /tmp/nodex   # throwaway database while testing
```

### Dashboard

The dashboard source is in `web/ui` (TypeScript + Three.js, built with Vite). `npm run build`
writes `web/dist`, which `go build` embeds into the binary. `web/dist` is generated: it's
gitignored and never committed. Without it, `go build` still works and the agent serves a page
explaining how to build the dashboard.

```sh
cd web/ui
npm ci
npm run dev        # hot reload on http://localhost:5173, proxies /api to 127.0.0.1:7878
npm run build      # type-checks, then writes ../dist
```

Run `npm run build` before `go build` whenever you want the real dashboard in your binary.
CI builds the dashboard itself and checks that the agent embeds it.

## Before opening a pull request

Run these and make sure they pass:

```sh
gofmt -l .                 # must print nothing
go vet ./...
go test ./...
(cd web/ui && npm run build)   # if you touched web/ui
```

Then check:

- [ ] New behaviour has tests. Parsers and classifiers need table-driven tests with real
      sample output (anonymise MAC addresses, SSIDs and hostnames).
- [ ] It still builds for other platforms:
      `GOOS=windows go build ./... && GOOS=darwin go build ./...`
- [ ] Anything OS-specific has a fallback, so the agent never fails on other systems.
- [ ] No new feature needs root/admin to work. Privileged probes must be optional.
- [ ] The README is updated if flags, API endpoints or behaviour changed.

## Code guidelines

### Go

- Standard library first. Each new dependency needs a reason in the PR description, and must not
  need cgo (Nodex ships as one static binary).
- Code lives under `internal/`. One package per responsibility (see the project layout in the
  README).
- Pass a `context.Context` to anything that does I/O or runs external commands, and always set
  timeouts.
- Database changes go in a **new** migration appended to `migrations` in `internal/store`. Never
  edit a migration that has already been merged.
- Log with `log/slog`.

### Dashboard

- No framework: plain TypeScript modules. 3D code lives in `web/ui/src/scene`.
- Never put network data into `innerHTML`. Use the `h()` helper in `src/dom.ts`, which only sets
  text. Hostnames and SSIDs come from the network and can contain anything.
- Dispose geometries and materials you create when objects are removed.
- Requests that change state must send the `X-Nodex` header (`api.ts` does this for you).

### Discovery probes

- Probes must be safe to run on networks you don't own: no exploitation, no brute forcing, no
  floods.
- **Learn slowly.** Anything that sends packets must go through the same pacing as the sweep
  (`discovery.Trickle`) and respect `-probe-rate` and its hard cap (`discovery.MaxProbeRate`).
  No bursts, no parallel fan-out to many hosts.
- Cache what you learn and don't ask again until it's stale (see the hostname cache in
  `internal/engine`).
- Anything that sends packets must be skipped when the agent runs with `-passive`.
- Every probe must respect the user's decisions: nothing is sent or recorded before the
  agreement is accepted, active probes run only on networks in active mode (check
  `sweepAllowed()` right before sending), and nothing is recorded on networks that are
  undecided or not monitored.
- Describe the traffic a new probe adds in the PR (packets per host, how often), and update the
  "Network impact" section of the README.
- Prefer unprivileged methods. If a probe needs elevated rights, it must detect that and skip
  itself quietly.

### Legal texts

The agreement users accept lives in `web/ui/src/legal.ts`. If you change what users agree to
(not just typo fixes), bump `POLICY_VERSION` there **and** `policy.Version` in
`internal/policy/policy.go` in the same PR. Every user is then asked to accept again before
Nodex resumes. Explain the change in the PR description.

## Commit messages

- Use the imperative mood in the summary ("Add mDNS probe", not "Added mDNS probe").
- Keep the summary under 72 characters, leave a blank line, then explain *why* in the body.
- One logical change per commit.

## Privacy and test data

Never commit real network data: databases, logs, screenshots or command output from networks
that aren't yours, or that show MAC addresses, hostnames, SSIDs or IP addresses of real devices.
Replace them with documentation values such as `a0:b1:c2:d3:e4:f5`, `192.168.1.0/24` and
`Example-Network`.

## Security checks and dependency updates

Every pull request runs CodeQL, `govulncheck`, `npm audit` and GitHub's dependency review in
addition to the tests. Fix or explain any new finding in the PR; don't dismiss alerts without a
reason.

Dependabot opens weekly update PRs for Go modules, the dashboard's npm packages and GitHub
Actions.

## Releases

Maintainers release by pushing a version tag (`git tag v0.1.0 && git push upstream v0.1.0`). The
release workflow builds the dashboard and binaries for every platform and publishes them.

## Reporting security issues

Don't open a public issue for vulnerabilities. See [SECURITY.md](SECURITY.md): report them
privately through the repository's **Security** tab → **Report a vulnerability**.

## License

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE).
