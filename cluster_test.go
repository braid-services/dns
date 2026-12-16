package procdns_test

import (
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/protobuf/proto"

	procdns "braid.services/dns"
	"braid.services/groups"
	"braid.services/proc"
	"braid.services/proc/proctest"
)

// world is a proctest cluster whose nodes each find the others by a DNS
// answer of their own, and run one groups scope.
type world struct {
	t      *testing.T
	c      *proctest.Cluster
	dns    map[string]*dns
	scopes map[string]*groups.Scope
}

func newWorld(t *testing.T, sees map[string][]string) *world {
	t.Helper()
	w := &world{t: t, dns: map[string]*dns{}, scopes: map[string]*groups.Scope{}}
	names := slices.Sorted(maps.Keys(sees))
	clusters := map[string]*procdns.Cluster{}
	for _, name := range names {
		w.dns[name] = &dns{}
		w.dns[name].answer(sees[name]...)
		clusters[name] = procdns.New(w.dns[name].lookup)
	}
	w.c = proctest.NewWith(t, []proctest.Option{proctest.WithConfig(func(name string, cfg *proc.Config) {
		cfg.Membership = clusters[name]
	})}, names...)
	for _, name := range names {
		sc, err := groups.Start(w.c.Node(name), groups.Config{Scope: "s", Membership: clusters[name]})
		if err != nil {
			t.Fatal(err)
		}
		w.scopes[name] = sc
	}
	return w
}

// join spawns a process on node and has it join g.
func (w *world) join(node, g string) proc.PID {
	w.t.Helper()
	n := w.c.Node(node)
	a, err := n.Spawn(func(p *proc.Process[proto.Message]) error {
		<-p.Context().Done()
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.scopes[node].Join(w.t.Context(), n, g, a.PID()); err != nil {
		w.t.Fatal(err)
	}
	return a.PID()
}

func (w *world) members(node string) []string {
	var names []string
	for _, m := range w.c.Node(node).Members() {
		names = append(names, m.Name)
	}
	return names
}

func (w *world) wantGroup(what, node string, pids ...proc.PID) {
	w.t.Helper()
	synctest.Wait()
	if got := w.scopes[node].Members("g"); !slices.Equal(got, pids) {
		w.t.Fatalf("%s: %s sees %v in g, want %v", what, node, got, pids)
	}
}

// A node that DNS lists to none of the others yet reaches each node it
// finds listed, and they take its group members at once, with no lookup in
// between: a join is as fast as the newcomer's dials. Two newcomers that
// neither answer lists to the other meet only when DNS lists one of them.
func TestJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		w := newWorld(t, map[string][]string{
			"a": {"a", "b"},
			"b": {"a", "b"},
			"c": {"a", "b", "c"},
			"d": {"a", "b", "d"},
		})
		pa, pc := w.join("a", "g"), w.join("c", "g")
		w.wantGroup("a newcomer's members, on a node whose DNS does not list it", "a", pa, pc)
		w.wantGroup("the old node's members, on the newcomer", "c", pa, pc)
		w.wantGroup("another newcomer", "d", pa)
		if took := time.Since(began); took != 0 {
			t.Fatalf("the join took %v", took)
		}
		if got := w.members("a"); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("a's members: %v", got)
		}

		w.dns["d"].answer("a", "b", "c", "d")
		time.Sleep(5 * time.Second)
		w.wantGroup("a newcomer that DNS now lists to another", "d", pa, pc)
	})
}

// A node that crashes takes its group members with it at once, through its
// links, while DNS still lists it; DNS only says later that it left.
func TestLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := []string{"a", "b", "c"}
		w := newWorld(t, map[string][]string{"a": all, "b": all, "c": all})
		pa, pc := w.join("a", "g"), w.join("c", "g")
		w.wantGroup("before", "a", pa, pc)

		began := time.Now()
		w.c.Kill("c")
		w.wantGroup("after c crashed", "a", pa)
		if took := time.Since(began); took != 0 {
			t.Fatalf("the crash took %v to show", took)
		}
		if got := w.members("a"); !slices.Equal(got, all) {
			t.Fatalf("a's members while DNS lists c: %v", got)
		}

		w.dns["a"].answer("a", "b")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if got := w.members("a"); !slices.Equal(got, []string{"a", "b"}) {
			t.Fatalf("a's members once DNS left c out for 5 minutes: %v", got)
		}
	})
}

// A node that runs while DNS leaves it out, as Kubernetes does with a pod
// that is not ready, stays in its groups for the five minutes it takes to be
// reported gone. Then its links are cut, and it is back once DNS lists it.
func TestLeftOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := []string{"a", "b"}
		w := newWorld(t, map[string][]string{"a": all, "b": all})
		pa, pb := w.join("a", "g"), w.join("b", "g")
		w.wantGroup("before", "a", pa, pb)

		w.dns["a"].answer("a")
		time.Sleep(5*time.Minute - 5*time.Second)
		w.wantGroup("left out for under 5 minutes", "a", pa, pb)
		time.Sleep(5 * time.Second)
		w.wantGroup("left out for 5 minutes", "a", pa)

		w.dns["a"].answer("a", "b")
		time.Sleep(5 * time.Second)
		w.wantGroup("listed again", "a", pa, pb)
	})
}
