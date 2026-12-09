package memorysvc

import (
	"fmt"
	"time"

	"github.com/suxatcode/mnemon/internal/model"
)

type GraphInput struct {
	EdgeTypes []string
}

// GraphNode is the full projection of an active insight for the graph view.
// Compact recall drops timestamps, so the viewer gets them from here.
type GraphNode struct {
	ID             string   `json:"id"`
	Content        string   `json:"content"`
	Category       string   `json:"category"`
	Importance     int      `json:"importance"`
	Tags           []string `json:"tags"`
	Entities       []string `json:"entities"`
	Source         string   `json:"source"`
	OwnerPrincipal string   `json:"owner_principal"`
	Layer          string   `json:"layer"`
	AccessCount    int      `json:"access_count"`
	CreatedAt      string   `json:"created_at"`
	UpdatedAt      string   `json:"updated_at"`
}

// GraphEdge is one undirected edge; the two directed rows Link writes are
// collapsed into a single entry per source/target/type set.
type GraphEdge struct {
	Source    string            `json:"source"`
	Target    string            `json:"target"`
	Type      string            `json:"type"`
	Weight    float64           `json:"weight"`
	Metadata  map[string]string `json:"metadata"`
	CreatedAt string            `json:"created_at"`
}

type GraphStats struct {
	NodeCount int `json:"node_count"`
	EdgeCount int `json:"edge_count"`
	EdgeRows  int `json:"edge_rows"`
}

type GraphResult struct {
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
	Stats GraphStats  `json:"stats"`
}

// Graph projects the active knowledge graph for a visualization client.
// Soft-deleted insights are excluded and edges touching them are dropped,
// matching the Viz renderers.
func (s *Service) Graph(actor Actor, req GraphInput) (Result, error) {
	wanted := map[model.EdgeType]bool{}
	for _, t := range req.EdgeTypes {
		et := model.EdgeType(t)
		if !model.ValidEdgeTypes[et] {
			return Result{}, fmt.Errorf("invalid edge type %q; valid: temporal, semantic, causal, entity", t)
		}
		wanted[et] = true
	}

	insights, err := s.db.GetAllActiveInsights()
	if err != nil {
		return Result{}, err
	}
	edges, err := s.db.GetAllEdges()
	if err != nil {
		return Result{}, err
	}

	active := make(map[string]bool, len(insights))
	nodes := make([]GraphNode, 0, len(insights))
	for _, i := range insights {
		active[i.ID] = true
		nodes = append(nodes, GraphNode{
			ID:             i.ID,
			Content:        i.Content,
			Category:       string(i.Category),
			Importance:     i.Importance,
			Tags:           emptySlice(i.Tags),
			Entities:       emptySlice(i.Entities),
			Source:         i.Source,
			OwnerPrincipal: i.OwnerPrincipal,
			Layer:          i.Layer,
			AccessCount:    i.AccessCount,
			CreatedAt:      i.CreatedAt.UTC().Format(time.RFC3339),
			UpdatedAt:      i.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}

	seen := map[string]bool{}
	out := make([]GraphEdge, 0, len(edges)/2)
	rows := 0
	for _, e := range edges {
		if !active[e.SourceID] || !active[e.TargetID] {
			continue
		}
		if len(wanted) > 0 && !wanted[e.EdgeType] {
			continue
		}
		rows++
		a, b := e.SourceID, e.TargetID
		if b < a {
			a, b = b, a
		}
		key := a + "|" + b + "|" + string(e.EdgeType)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, GraphEdge{
			Source:    e.SourceID,
			Target:    e.TargetID,
			Type:      string(e.EdgeType),
			Weight:    e.Weight,
			Metadata:  e.Metadata,
			CreatedAt: e.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	return s.encode(GraphResult{
		Nodes: nodes,
		Edges: out,
		Stats: GraphStats{NodeCount: len(nodes), EdgeCount: len(out), EdgeRows: rows},
	}, nil)
}

func emptySlice(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
