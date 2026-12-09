package memorysvc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/store"
)

func graphTestService(t *testing.T) (*Service, Actor) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	svc := New(db, Options{MaxInsights: 100, EnforceACL: true, StoreName: "default"})
	return svc, Actor{Principal: "alice@example.com", Role: model.RoleUser}
}

func rememberID(t *testing.T, svc *Service, actor Actor, content string) string {
	t.Helper()
	res, err := svc.Remember(actor, RememberInput{
		Content: content, Category: "fact", Importance: 3, NoDiff: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(res.JSON, &out); err != nil {
		t.Fatal(err)
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatalf("remember returned no id: %s", res.JSON)
	}
	return id
}

func decodeGraph(t *testing.T, res Result) GraphResult {
	t.Helper()
	var g GraphResult
	if err := json.Unmarshal(res.JSON, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGraphProjection(t *testing.T) {
	svc, actor := graphTestService(t)
	a := rememberID(t, svc, actor, "graph node a")
	b := rememberID(t, svc, actor, "graph node b")
	c := rememberID(t, svc, actor, "graph node c")
	if _, err := svc.Link(actor, LinkInput{SourceID: a, TargetID: b, Type: "causal", Weight: 0.9}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Link(actor, LinkInput{SourceID: b, TargetID: c, Type: "semantic", Weight: 0.5}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Graph(actor, GraphInput{})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGraph(t, res)
	if g.Stats.NodeCount != 3 {
		t.Fatalf("want 3 nodes, got %d", g.Stats.NodeCount)
	}
	// Each manual link writes two directed rows; the projection collapses them.
	byKey := map[string]GraphEdge{}
	for _, e := range g.Edges {
		byKey[e.Type+":"+e.Source+":"+e.Target] = e
		rev := e.Type + ":" + e.Target + ":" + e.Source
		if _, dup := byKey[rev]; dup && e.Source != e.Target {
			t.Fatalf("edge %s/%s type %s present in both directions", e.Source, e.Target, e.Type)
		}
	}
	causal := 0
	for _, e := range g.Edges {
		if e.Type == "causal" {
			causal++
			if e.Metadata["created_by"] != actor.Principal {
				t.Fatalf("created_by not propagated: %v", e.Metadata)
			}
		}
		if e.CreatedAt == "" {
			t.Fatalf("edge missing created_at: %+v", e)
		}
	}
	if causal != 1 {
		t.Fatalf("want 1 deduped causal edge, got %d", causal)
	}
	for _, n := range g.Nodes {
		if n.CreatedAt == "" || n.UpdatedAt == "" {
			t.Fatalf("node %s missing timestamps", n.ID)
		}
		if n.OwnerPrincipal != actor.Principal {
			t.Fatalf("node %s owner %q", n.ID, n.OwnerPrincipal)
		}
	}
}

func TestGraphFiltersDeletedAndDangling(t *testing.T) {
	svc, actor := graphTestService(t)
	a := rememberID(t, svc, actor, "keep me")
	b := rememberID(t, svc, actor, "forget me")
	if _, err := svc.Link(actor, LinkInput{SourceID: a, TargetID: b, Type: "causal", Weight: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Forget(actor, ForgetInput{ID: b}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Graph(actor, GraphInput{})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGraph(t, res)
	for _, n := range g.Nodes {
		if n.ID == b {
			t.Fatal("deleted node present in graph")
		}
	}
	for _, e := range g.Edges {
		if e.Source == b || e.Target == b {
			t.Fatalf("dangling edge present: %+v", e)
		}
	}
}

func TestGraphEdgeTypeFilter(t *testing.T) {
	svc, actor := graphTestService(t)
	a := rememberID(t, svc, actor, "left")
	b := rememberID(t, svc, actor, "right")
	if _, err := svc.Link(actor, LinkInput{SourceID: a, TargetID: b, Type: "causal", Weight: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Link(actor, LinkInput{SourceID: a, TargetID: b, Type: "temporal", Weight: 1}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Graph(actor, GraphInput{EdgeTypes: []string{"causal"}})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGraph(t, res)
	for _, e := range g.Edges {
		if e.Type != "causal" {
			t.Fatalf("filter leaked edge type %s", e.Type)
		}
	}
	if g.Stats.EdgeCount < 1 {
		t.Fatal("causal edge missing after filter")
	}

	if _, err := svc.Graph(actor, GraphInput{EdgeTypes: []string{"supersedes"}}); err == nil ||
		!strings.Contains(err.Error(), "invalid edge type") {
		t.Fatalf("want invalid edge type error, got %v", err)
	}
}

func TestUnlinkRemovesBothDirections(t *testing.T) {
	svc, actor := graphTestService(t)
	a := rememberID(t, svc, actor, "unlink a")
	b := rememberID(t, svc, actor, "unlink b")
	if _, err := svc.Link(actor, LinkInput{SourceID: a, TargetID: b, Type: "semantic", Weight: 0.7}); err != nil {
		t.Fatal(err)
	}
	// Give the target id first: both direction rows must go either way.
	if _, err := svc.Unlink(actor, UnlinkInput{SourceID: b, TargetID: a, Type: "semantic"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Graph(actor, GraphInput{})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGraph(t, res)
	for _, e := range g.Edges {
		if e.Type == "semantic" && ((e.Source == a && e.Target == b) || (e.Source == b && e.Target == a)) {
			t.Fatalf("edge still present after unlink: %+v", e)
		}
	}
}

func TestUnlinkValidation(t *testing.T) {
	svc, actor := graphTestService(t)
	if _, err := svc.Unlink(actor, UnlinkInput{SourceID: "x", TargetID: "y", Type: "bogus"}); err == nil ||
		!strings.Contains(err.Error(), "invalid edge type") {
		t.Fatalf("want invalid edge type error, got %v", err)
	}
	if _, err := svc.Unlink(actor, UnlinkInput{SourceID: "", TargetID: "y", Type: "semantic"}); err == nil ||
		!strings.Contains(err.Error(), "required") {
		t.Fatalf("want required error, got %v", err)
	}
}

func TestUnlinkRejectedWhenReadOnly(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	ro, err := store.OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ro.Close() })
	svc := New(ro, Options{MaxInsights: 100, StoreName: "default"})
	if _, err := svc.Unlink(Actor{Principal: model.LocalOwner, Role: model.RoleUser},
		UnlinkInput{SourceID: "a", TargetID: "b", Type: "semantic"}); err == nil ||
		!strings.Contains(err.Error(), "read-only") {
		t.Fatalf("want read-only error, got %v", err)
	}
}
