<p align="center"><img src="https://raw.githubusercontent.com/braid-services/.github/main/braid.svg" alt="" width="100%"></p>

# dns

[![CI](https://github.com/braid-services/dns/actions/workflows/ci.yml/badge.svg)](https://github.com/braid-services/dns/actions/workflows/ci.yml)
[![Coverage: 100%](https://img.shields.io/badge/coverage-100%25-brightgreen)](https://github.com/braid-services/dns/actions/workflows/ci.yml)

Cluster membership for [braid.services/proc](https://github.com/braid-services/proc)
through DNS, package `procdns`: one DNS name lists the nodes, as a
Kubernetes headless Service does, and each node's name is its own
`host:port` address, so finding a peer needs no lookup of its own. A
`Cluster` is both a node's `proc.Membership` and its `proc.Resolver`.

```sh
go get braid.services/dns
```

Go 1.27.1 or later, as for proc.

**Pre-1.0.** Until 1.0 a minor release may change the API;
[CHANGES.md](CHANGES.md) says what changed and how to move.

## Use

Given a `proc.Config` with its admission and transport credentials, set
its discovery fields before `proc.NewNode`:

```go
lookup := procdns.Hosts(net.DefaultResolver, "ip4", "nodes.example.internal", "7000")
cluster := procdns.New(lookup)

cfg.Name = "10.0.0.7:7000" // this node's address, as the lookup lists it
cfg.Membership = cluster
cfg.Resolver = cluster
```

`Hosts` lists a node for each address of the name, at the port given.
Choose one address family for the cluster, `"ip4"` or `"ip6"`: a node of
both has one name. For IPv6, a node's name is bracketed, as in
`[fd00::7]:7000`. Any other source of the list is a `Lookup`, a function
that returns the nodes' names.

## Members up and down

DNS has no watch and no incarnations, so `Watch` asks again and again:
once it has returned, then every five seconds.

| The answer | What is reported |
|---|---|
| lists a node it did not list before | the node up, with incarnation 0 and no metadata |
| leaves out a node 60 times in a row | the node gone |
| fails, or lists no node | nothing: it is no answer, not an empty cluster |

When a node is reported gone, proc drops its links to it, so a node that
still runs must stay listed: one that is stopping or not ready, above all.
A node that has died needs no report, as its links say so themselves.
Hence the default waits five minutes of answers. On Kubernetes, set
`publishNotReadyAddresses: true` on the headless Service, so that a
running pod stays listed while it is unready or draining.

`Resolve` returns the node's name, which is its address, so a node
reported gone can still be dialed.

| Option | What it sets | Default |
|---|---|---|
| `WithEvery(d)` | How often the name is looked up, and how long one lookup may take. | 5s |
| `WithMisses(n)` | How many answers in a row must leave a node out before it is reported gone. | 60 |
| `WithLogger(l)` | Where a failed lookup is logged. | `slog.Default()` |

## How it is checked

The tests give each node a scripted DNS answer and run proc nodes in one
process, with a [groups](https://github.com/braid-services/groups) scope
on each, on a fake clock. Nodes join, crash, and are left out of the
answers, and the tests check when the others' groups gain and lose their
members: a newcomer's at once, a crashed node's at once through its
links, and a running node left out of the answers only after five
minutes. `scripts/bugs.sh` puts back bugs, each of which a test must
catch. CI runs both, under the race detector, and fails below 100%
coverage.

## Documentation

- The guide on braid.services:
  [discovery with DNS](https://braid.services/docs/dns).
- [pkg.go.dev/braid.services/dns](https://pkg.go.dev/braid.services/dns):
  the API, each identifier with its contract.
- [CHANGES.md](CHANGES.md): what changed, release by release.

## License

MIT: see [LICENSE](LICENSE).
