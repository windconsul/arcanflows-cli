package cmd

import (
	"strings"
	"testing"
)

// PROPOSAL-148 S5: the pure pieces of the teams and studio groups.

func TestPickTeamByIdPrefixAndName(t *testing.T) {
	teams := []teamCard{
		{ID: "3f9a1111-0000-0000-0000-000000000001", Name: "Market research"},
		{ID: "7c2e2222-0000-0000-0000-000000000002", Name: "Marketing copy"},
		{ID: "9d003333-0000-0000-0000-000000000003", Name: "Support"},
	}
	cases := map[string]string{
		"3f9a":                                 "Market research",
		"market research":                      "Market research",
		"Support":                              "Support",
		"sup":                                  "Support",
		"7c2e2222-0000-0000-0000-000000000002": "Marketing copy",
	}
	for arg, want := range cases {
		got, err := pickTeam(teams, arg)
		if err != nil || got.Name != want {
			t.Errorf("pickTeam(%q) = %q, %v; want %q", arg, got.Name, err, want)
		}
	}
	if _, err := pickTeam(teams, "market"); err == nil || !strings.Contains(err.Error(), "several") {
		t.Errorf("ambiguous prefix should name both teams, got %v", err)
	}
	if _, err := pickTeam(teams, "nope"); err == nil || !strings.Contains(err.Error(), "teams list") {
		t.Errorf("unknown team should point at 'teams list', got %v", err)
	}
}

func TestKVParsesInputs(t *testing.T) {
	m, err := kv([]string{"crop=tomato", "tank_liters = 500", "note=a=b"})
	if err != nil {
		t.Fatal(err)
	}
	if m["crop"] != "tomato" || m["tank_liters"] != "500" || m["note"] != "a=b" {
		t.Errorf("unexpected map %v", m)
	}
	if _, err := kv([]string{"novalue"}); err == nil {
		t.Error("name without = must be refused")
	}
}

func TestTerminalNodesAreTheRunsResults(t *testing.T) {
	// prompt → image → video → assemble ; tts → assemble
	edges := [][2]string{{"p", "img"}, {"img", "vid"}, {"vid", "asm"}, {"tts", "asm"}}
	got := terminalNodes([]string{"p", "img", "vid", "tts", "asm"}, edges)
	if len(got) != 1 || got[0] != "asm" {
		t.Errorf("full plan: want [asm], got %v", got)
	}
	// a partial run (mode node) of img alone: img is its own result
	got = terminalNodes([]string{"img"}, edges)
	if len(got) != 1 || got[0] != "img" {
		t.Errorf("single node: want [img], got %v", got)
	}
	// from_node vid: vid feeds asm inside the plan, so only asm
	got = terminalNodes([]string{"vid", "asm"}, edges)
	if len(got) != 1 || got[0] != "asm" {
		t.Errorf("from vid: want [asm], got %v", got)
	}
}

func TestEventLineReadsTheDetail(t *testing.T) {
	line := eventLine("task_completed", map[string]interface{}{"key": "t2", "title": "Compare vendors", "assignee": "Analyst"})
	for _, want := range []string{"completed t2", "Compare vendors", "Analyst"} {
		if !strings.Contains(line, want) {
			t.Errorf("task_completed line %q lacks %q", line, want)
		}
	}
	if l := eventLine("question", map[string]interface{}{"question": "Which CRM?"}); !strings.Contains(l, "Which CRM?") {
		t.Errorf("question line %q", l)
	}
	if l := eventLine("custom_kind", nil); l != "custom_kind" {
		t.Errorf("unknown kind without detail should print the kind, got %q", l)
	}
}

func TestGraphNodesAndEdgesReadTheStoredGraph(t *testing.T) {
	graph := map[string]interface{}{
		"nodes": []interface{}{
			map[string]interface{}{"id": "n1", "type": "studio", "data": map[string]interface{}{"node_type": "prompt", "label": "Idea"}},
			map[string]interface{}{"id": "n2", "type": "studio", "data": map[string]interface{}{"node_type": "media_image"}},
		},
		"edges": []interface{}{map[string]interface{}{"id": "e", "source": "n1", "target": "n2"}},
	}
	nodes := graphNodes(graph)
	if len(nodes) != 2 || nodes[0].Type != "prompt" || nodes[0].Label != "Idea" || nodes[1].ID != "n2" {
		t.Errorf("nodes %+v", nodes)
	}
	edges := graphEdges(graph)
	if len(edges) != 1 || edges[0] != [2]string{"n1", "n2"} {
		t.Errorf("edges %v", edges)
	}
}
