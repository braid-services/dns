// Package procdns is a cluster found by DNS: a proc.Membership that asks a
// name for the cluster's nodes every few seconds, and the proc.Resolver of
// those nodes. A node's name is its address, host:port, so the answer to one
// lookup is both who the members are and where they listen.
//
// DNS has no watch and no incarnations. A node is reported up with
// incarnation 0 at the first answer that lists it, and gone once WithMisses
// answers in a row have left it out. A lookup that fails, or that lists no
// node, reports nothing: it is no answer, not an empty cluster.
//
// proc cuts its links to a node reported gone, so a node that still runs is
// to stay listed: one that is stopping or not ready, above all, which a
// Kubernetes headless Service lists only with publishNotReadyAddresses. A
// node that has died needs no report, as its links say so themselves. Hence
// the default waits five minutes of answers.
package procdns

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"slices"
	"time"

	"braid.services/proc"
)

// Lookup lists the cluster's nodes, each by its name, which is its address.
type Lookup func(ctx context.Context) ([]string, error)

// IPResolver is the part of net.Resolver that Hosts uses.
type IPResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Hosts lists a node for each address of host, at port: the pods of a
// Kubernetes headless Service, say. network is "ip4" or "ip6", the family
// of the addresses the nodes are named by: a node of both has one name. r
// is usually net.DefaultResolver.
func Hosts(r IPResolver, network, host, port string) Lookup {
	return func(ctx context.Context) ([]string, error) {
		addrs, err := r.LookupNetIP(ctx, network, host)
		if err != nil {
			return nil, err
		}
		names := make([]string, len(addrs))
		for i, addr := range addrs {
			names[i] = net.JoinHostPort(addr.Unmap().String(), port)
		}
		return names, nil
	}
}

// Option configures a Cluster.
type Option func(*Cluster)

// WithEvery sets how often the cluster is looked up, and how long one
// lookup may take. Default: 5s, as for a d of 0 or less.
func WithEvery(d time.Duration) Option { return func(c *Cluster) { c.every = d } }

// WithMisses sets how many answers in a row must leave a node out before it
// is reported gone; less than 1 is 1. Default: 60, five minutes' worth.
func WithMisses(n int) Option { return func(c *Cluster) { c.misses = n } }

// WithLogger sets where a failed lookup is logged. Default: slog.Default().
func WithLogger(l *slog.Logger) Option { return func(c *Cluster) { c.log = l } }

// Cluster is a proc.Membership and a proc.Resolver over a Lookup.
type Cluster struct {
	lookup Lookup
	every  time.Duration
	misses int
	log    *slog.Logger
}

// New makes a Cluster of the nodes lookup lists.
func New(lookup Lookup, opts ...Option) *Cluster {
	c := &Cluster{lookup: lookup, every: 5 * time.Second, misses: 60, log: slog.Default()}
	for _, o := range opts {
		o(c)
	}
	if c.every <= 0 {
		c.every = 5 * time.Second
	}
	c.misses = max(c.misses, 1)
	return c
}

// Resolve returns node: a node's name is its address.
func (*Cluster) Resolve(_ context.Context, node string) (string, error) { return node, nil }

// Watch looks the cluster up now and then every WithEvery, and reports each
// node an answer lists anew as up, with incarnation 0, and each one that
// WithMisses answers in a row left out as gone. It never fails: the first
// lookup runs once Watch has returned.
func (c *Cluster) Watch(ctx context.Context) (<-chan proc.MemberEvent, error) {
	out := make(chan proc.MemberEvent)
	go c.follow(ctx, out)
	return out, nil
}

func (c *Cluster) follow(ctx context.Context, out chan<- proc.MemberEvent) {
	defer close(out)
	missed := map[string]int{} // each node reported up: the answers in a row that left it out
	for {
		for _, ev := range c.changes(ctx, missed) {
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(c.every):
		}
	}
}

// changes looks the cluster up once and returns what the answer changes:
// the nodes up in name order, then the nodes gone.
func (c *Cluster) changes(ctx context.Context, missed map[string]int) []proc.MemberEvent {
	ctx, cancel := context.WithTimeout(ctx, c.every)
	names, err := c.lookup(ctx)
	cancel()
	if err != nil {
		if dns, ok := errors.AsType[*net.DNSError](err); !ok || !dns.IsNotFound {
			c.log.Warn("procdns: lookup failed; the members stay as they were", "err", err)
		}
		return nil
	}
	if len(names) == 0 {
		return nil
	}
	var evs []proc.MemberEvent
	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		if _, known := missed[name]; !known {
			evs = append(evs, proc.MemberEvent{Member: proc.Member{Name: name}, Up: true})
		}
		missed[name] = -1 // listed by this answer
	}
	for _, name := range slices.Sorted(maps.Keys(missed)) {
		missed[name]++
		if missed[name] >= c.misses {
			delete(missed, name)
			evs = append(evs, proc.MemberEvent{Member: proc.Member{Name: name}})
		}
	}
	return evs
}
