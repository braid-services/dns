# dns

DNS discovery for [braid.services/proc](https://github.com/braid-services/proc).
Package `procdns` implements both `proc.Membership` and `proc.Resolver`.
One DNS name lists the nodes. Each node's name is its own `host:port`
address, so resolving a peer needs no further lookup.

## Usage

```sh
go get braid.services/dns@v0.6.0
```

Import `procdns "braid.services/dns"` and `"net"`. Given a `proc.Config`
with admission and transport credentials already configured, set its
discovery fields before calling `proc.NewNode`:

```go
lookup := procdns.Hosts(net.DefaultResolver, "ip4", "workers.example.org", "7000")
cluster := procdns.New(lookup)

cfg.Name = "10.0.0.7:7000" // This node's address, as listed by lookup.
cfg.Membership = cluster
cfg.Resolver = cluster
```

Choose one address family for the cluster: `"ip4"` or `"ip6"`. For IPv6,
use a bracketed name such as `[fd00::7]:7000`.

Each watch looks up the name immediately, then every five seconds.
A new address is reported up with incarnation zero. An address is reported
gone after 60 consecutive nonempty answers omit it. Failed and empty
lookups neither add a miss nor reset the count. Use `WithEvery` to set the
poll interval and lookup timeout, and `WithMisses` to set the threshold.

When a node is reported gone, proc drops its links to it. On Kubernetes,
set `publishNotReadyAddresses: true` on the headless Service so a running
pod stays listed while it is unready or draining.

## Tests

With Go 1.27.1 or later, run `go test -race ./...` and `scripts/bugs.sh`.
The tests use scripted DNS answers and in-process proc nodes.
