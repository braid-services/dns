# Changes

## v0.6.0 (2026-12-16)

First release. The package is `procdns`. It implements `proc.Membership`
and `proc.Resolver` for [proc v0.6.0](https://github.com/braid-services/proc/releases/tag/v0.6.0).

```sh
go get braid.services/dns@v0.6.0
```

- `Hosts` looks up one DNS name for IPv4 or IPv6 addresses. Each node's
  name is its own `host:port`, so dialing a peer needs no further lookup.
- `New` returns a cluster that reports new addresses on the first answer
  that lists them. By default it polls every five seconds and reports an
  address gone after 60 nonempty answers in a row omit it. Failed and
  empty lookups do not change the count.
- `WithEvery` sets the poll interval and lookup timeout, `WithMisses` the
  threshold for removal, and `WithLogger` the logger for lookup failures.

On Kubernetes, set `publishNotReadyAddresses: true` on the headless
Service. Removing a running pod from DNS can cause peers to drop their
links to it while it drains.
