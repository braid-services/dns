package procdns_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	procdns "braid.services/dns"
	"braid.services/proc"
)

// dns is a name whose answer the test sets.
type dns struct {
	mu    sync.Mutex
	names []string
	err   error
	asked int
}

func (d *dns) answer(names ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.names, d.err = names, nil
}

func (d *dns) fail(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = err
}

func (d *dns) lookup(context.Context) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked++
	return slices.Clone(d.names), d.err
}

// seen collects a watch's events as "+name" and "-name".
type seen struct {
	mu     sync.Mutex
	events []string
	closed bool
}

func watch(t *testing.T, ctx context.Context, c *procdns.Cluster) *seen {
	t.Helper()
	ch, err := c.Watch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := &seen{}
	go func() {
		for ev := range ch {
			sign := "-"
			if ev.Up {
				sign = "+"
			}
			if ev.Member.Incarnation != 0 || ev.Member.Metadata != nil {
				sign = "?"
			}
			s.mu.Lock()
			s.events = append(s.events, sign+ev.Member.Name)
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
	}()
	return s
}

// next waits for the watch to settle and returns the events since the last
// call.
func (s *seen) next() string {
	synctest.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	got := strings.Join(s.events, " ")
	s.events = nil
	return got
}

func want(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

// A node is up at the first answer that lists it, and gone once as many
// answers in a row as WithMisses says have left it out; one that comes back
// in between never left.
func TestWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &dns{}
		d.answer("b:1", "a:1", "b:1")
		ctx, cancel := context.WithCancel(t.Context())
		s := watch(t, ctx, procdns.New(d.lookup, procdns.WithMisses(2)))
		want(t, "the first answer", s.next(), "+a:1 +b:1")

		d.answer("a:1", "b:1", "c:1")
		time.Sleep(5 * time.Second)
		want(t, "a node listed anew", s.next(), "+c:1")

		d.answer("a:1", "c:1")
		time.Sleep(5 * time.Second)
		want(t, "left out once", s.next(), "")
		d.answer("a:1", "b:1", "c:1")
		time.Sleep(5 * time.Second)
		want(t, "listed again", s.next(), "")

		d.answer("a:1")
		time.Sleep(5 * time.Second)
		want(t, "left out once", s.next(), "")
		time.Sleep(5 * time.Second)
		want(t, "left out twice", s.next(), "-b:1 -c:1")

		d.answer("a:1", "b:1")
		time.Sleep(5 * time.Second)
		want(t, "back after it left", s.next(), "+b:1")

		cancel()
		synctest.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed {
			t.Fatal("the channel is open after ctx is done")
		}
	})
}

// A lookup that fails, finds no such name or lists no node is no answer:
// the members stay, and count no miss.
func TestNoAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logged strings.Builder
		d := &dns{}
		d.fail(&net.DNSError{Err: "no such host", IsNotFound: true})
		c := procdns.New(d.lookup, procdns.WithMisses(2), procdns.WithLogger(slog.New(slog.NewTextHandler(&logged, nil))))
		s := watch(t, t.Context(), c)
		want(t, "no such name yet", s.next(), "")
		d.answer("a:1", "b:1")
		time.Sleep(5 * time.Second)
		want(t, "the first answer", s.next(), "+a:1 +b:1")

		for _, err := range []error{
			errors.New("server misbehaving"),
			fmt.Errorf("lookup: %w", &net.DNSError{Err: "no such host", IsNotFound: true}),
			&net.DNSError{Err: "i/o timeout", IsTimeout: true},
		} {
			d.fail(err)
			time.Sleep(15 * time.Second)
			want(t, err.Error(), s.next(), "")
		}
		d.answer()
		time.Sleep(15 * time.Second)
		want(t, "an answer that lists no node", s.next(), "")
		if n := strings.Count(logged.String(), "lookup failed"); n != 6 {
			t.Fatalf("%d failed lookups logged, want the 6 that were not \"no such host\":\n%s", n, logged.String())
		}

		d.answer("a:1")
		time.Sleep(5 * time.Second)
		want(t, "left out once, after no answers", s.next(), "")
		time.Sleep(5 * time.Second)
		want(t, "left out twice", s.next(), "-b:1")
	})
}

// WithEvery and WithMisses set the pace; a lookup is cut off after
// WithEvery; values that would spin or never report are replaced.
func TestOptions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &dns{}
		d.answer("a:1", "b:1")
		s := watch(t, t.Context(), procdns.New(d.lookup, procdns.WithEvery(time.Second), procdns.WithMisses(1)))
		want(t, "the first answer", s.next(), "+a:1 +b:1")
		d.answer("a:1")
		time.Sleep(time.Second)
		want(t, "left out once, with one miss allowed", s.next(), "-b:1")

		d = &dns{}
		d.answer("a:1")
		s = watch(t, t.Context(), procdns.New(d.lookup, procdns.WithEvery(0), procdns.WithMisses(0)))
		want(t, "the first answer", s.next(), "+a:1")
		time.Sleep(4 * time.Second)
		synctest.Wait()
		d.mu.Lock()
		asked := d.asked
		d.mu.Unlock()
		if asked != 1 {
			t.Fatalf("%d lookups in 4s with no pace set, want 1", asked)
		}

		var cut error
		slow := func(ctx context.Context) ([]string, error) {
			<-ctx.Done()
			cut = context.Cause(ctx)
			return nil, ctx.Err()
		}
		ctx, cancel := context.WithCancel(t.Context())
		s = watch(t, ctx, procdns.New(slow, procdns.WithEvery(time.Second), procdns.WithLogger(slog.New(slog.DiscardHandler))))
		time.Sleep(time.Second)
		want(t, "a lookup that does not return", s.next(), "")
		if !errors.Is(cut, context.DeadlineExceeded) {
			t.Fatalf("the lookup's ctx ended with %v", cut)
		}
		cancel() // during a lookup
		synctest.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed {
			t.Fatal("the channel is open after ctx is done")
		}
	})
}

// A watch whose reader is gone ends with its ctx.
func TestWatchUnread(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &dns{}
		d.answer("a:1")
		ctx, cancel := context.WithCancel(t.Context())
		ch, err := procdns.New(d.lookup).Watch(ctx)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait() // it waits to report a:1
		cancel()
		if ev, ok := <-ch; ok {
			t.Fatalf("read %v from a watch whose ctx is done", ev)
		}
	})
}

type hosts map[string][]string

func (h hosts) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	var addrs []netip.Addr
	for _, s := range h[host] {
		if a := netip.MustParseAddr(s); a.Unmap().Is4() == (network == "ip4") {
			addrs = append(addrs, a)
		}
	}
	if addrs == nil {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return addrs, nil
}

// Hosts lists each address of the host in the family asked, at the port, so
// a node of two families is listed once; a node's name resolves to itself.
func TestHosts(t *testing.T) {
	h := hosts{"console": {"10.0.0.7", "fd00::7", "::ffff:10.0.0.8", "fd00::8"}}
	for network, want := range map[string][]string{
		"ip4": {"10.0.0.7:7000", "10.0.0.8:7000"},
		"ip6": {"[fd00::7]:7000", "[fd00::8]:7000"},
	} {
		got, err := procdns.Hosts(h, network, "console", "7000")(t.Context())
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("Hosts over %s: %v, %v, want %v", network, got, err, want)
		}
		var r proc.Resolver = procdns.New(nil)
		if addr, err := r.Resolve(t.Context(), got[1]); err != nil || addr != got[1] {
			t.Fatalf("Resolve: %q, %v", addr, err)
		}
	}
	if _, err := procdns.Hosts(h, "ip4", "nowhere", "7000")(t.Context()); err == nil {
		t.Fatal("Hosts of a name that does not resolve: no error")
	}
}
