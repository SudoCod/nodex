# Security policy

## Reporting a vulnerability

**Please don't open a public issue for security problems.**

Report them privately through GitHub: open the repository's **Security** tab and choose
**Report a vulnerability**. Include what you found, how to reproduce it, and the impact you
expect. We aim to acknowledge reports within a few days and will keep you updated while we work
on a fix. We're happy to credit you in the release notes unless you'd rather stay anonymous.

## Supported versions

Nodex is in early development. Security fixes go into the `main` branch; there are no
maintained release branches yet.

## Scope

Especially interesting:

- Ways for a web page, another device on the network, or a malicious device announcement
  (hostname, mDNS/UPnP data) to read or change Nodex's data, or run code
- Bypasses of the consent rules: discovery traffic before the agreement is accepted, on networks
  that aren't in active mode, or after switching to passive
- Probing that exceeds the documented rate limits or reaches outside the local subnet
- Leaks of collected data off the user's computer
- Ways to use the dashboard or API from another machine without the access token, to guess or
  steal the token, or to keep access after `-reset-token`

Out of scope: running Nodex on networks you aren't authorised to scan (see the Acceptable Use
Policy in the dashboard), and findings that require root on the user's own machine.

## How Nodex is checked

Every change runs through CodeQL code scanning, `govulncheck`, `npm audit`, GitHub's dependency
review, secret scanning with push protection, and Dependabot alerts and updates.
