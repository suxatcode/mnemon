package memorysvc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/suxatcode/mnemon/internal/model"
)

func TestRememberExplicitSupersede(t *testing.T) {
	svc, actor := graphTestService(t)
	old := rememberID(t, svc, actor, "the viewer uses canvas rendering")

	res, err := svc.Remember(actor, RememberInput{
		Content: "something entirely unrelated so the diff would never match",
		Category: "decision", Importance: 4, SupersedesID: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID         string `json:"id"`
		Action     string `json:"action"`
		ReplacedID string `json:"replaced_id"`
	}
	if err := json.Unmarshal(res.JSON, &out); err != nil {
		t.Fatal(err)
	}
	if out.Action != "updated" || out.ReplacedID != old {
		t.Fatalf("want deterministic update of %s, got %+v", old, out)
	}

	graphRes, err := svc.Graph(actor, GraphInput{})
	if err != nil {
		t.Fatal(err)
	}
	g := decodeGraph(t, graphRes)
	for _, n := range g.Nodes {
		if n.ID == old {
			t.Fatal("superseded insight still active")
		}
	}

	if _, err := svc.Remember(actor, RememberInput{
		Content: "x", Category: "fact", Importance: 3, SupersedesID: old,
	}); err == nil || !strings.Contains(err.Error(), "not found or already deleted") {
		t.Fatalf("superseding a deleted insight should fail, got %v", err)
	}
}

func TestRememberSupersedeForeignForbidden(t *testing.T) {
	svc, alice := graphTestService(t)
	bob := Actor{Principal: "bob@example.com", Role: model.RoleUser}
	aliceNote := rememberID(t, svc, alice, "alice note that bob may not edit")

	if _, err := svc.Remember(bob, RememberInput{
		Content: "bob tries to rewrite history", Category: "fact", Importance: 3, SupersedesID: aliceNote,
	}); err == nil || !strings.HasPrefix(err.Error(), "forbidden:") {
		t.Fatalf("want forbidden error, got %v", err)
	}
}
