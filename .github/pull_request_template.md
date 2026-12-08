## Summary

<!-- What does this change, and why? -->

## How was it tested?

<!-- Commands run, platforms tried, screenshots for UI changes (no real network data). -->

## Checklist

- [ ] `gofmt -l .` prints nothing, and `go vet ./...` and `go test ./...` pass
- [ ] Builds for Windows and macOS (`GOOS=windows go build ./...`, `GOOS=darwin go build ./...`)
- [ ] If `web/ui` changed: `npm run build` was run and `web/dist` is committed
- [ ] New active probes are rate-limited (`discovery.Trickle`), skipped in `-passive` mode and need no root/admin
- [ ] Traffic added by this change is described above, and the README's "Network impact" is updated
- [ ] README updated if flags, API or behaviour changed
- [ ] No real network data (MACs, hostnames, SSIDs, IPs) in code, tests or screenshots
