package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anandakrishnone/aletheia/internal/store"
)

func TestMCPServerEndToEndToolsPromptsAndResources(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p, err := st.UpsertPerson(ctx, store.Person{
		DisplayName:  "Meera",
		Role:         "Landlord",
		Relationship: "Apartment owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 20, 11, 0, 0, 0, time.UTC).Unix()
	if _, err := st.UpsertMessages(ctx, p.ID, []store.Message{
		{ExternalID: "w1", Source: "waconnect", SenderName: "Meera", FromMe: false, Timestamp: t0, Body: "Deposit refund will be credited by Monday"},
	}); err != nil {
		t.Fatal(err)
	}
	call, _, err := st.UpsertCall(ctx, store.Call{
		PersonID:     p.ID,
		CallUID:      "Call recording Meera_261120_120000.m4a",
		Source:       "samsung_adb",
		Filename:     "Call recording Meera_261120_120000.m4a",
		LocalPath:    "/tmp/meera_call.m4a",
		ContactLabel: "Meera",
		StartedAt:    t0 + 3600,
		DurationSec:  95,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := New(st, t.TempDir(), "test")
	t1, t2 := sdkmcp.NewInMemoryTransports()
	srvSess, err := svc.Server().Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer srvSess.Close()

	cli := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	cliSess, err := cli.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cliSess.Close()

	// Verify all required tools exist.
	toolsRes, err := cliSess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	toolSet := make(map[string]bool)
	for _, tl := range toolsRes.Tools {
		toolSet[tl.Name] = true
	}
	requiredTools := []string{
		"list_people", "set_person_context", "get_person_stats", "get_timeline",
		"search_evidence", "call_vs_text_diff", "check_claim", "save_call_transcript", "export_report",
	}
	for _, name := range requiredTools {
		if !toolSet[name] {
			t.Fatalf("missing required MCP tool %q", name)
		}
	}

	// Verify all required prompts exist.
	promptsRes, err := cliSess.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	promptSet := make(map[string]bool)
	for _, pr := range promptsRes.Prompts {
		promptSet[pr.Name] = true
	}
	for _, name := range []string{"analyze-person", "verify-claim", "call-vs-text-diff"} {
		if !promptSet[name] {
			t.Fatalf("missing required MCP prompt %q", name)
		}
	}

	// Simulate agent-native flow: save_call_transcript -> check_claim -> export_report.
	saveRes, err := cliSess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "save_call_transcript",
		Arguments: map[string]any{
			"call_id":         call.ID,
			"transcript_text": "I need two more weeks before sending the deposit refund.",
			"summary":         "Requested two extra weeks for deposit refund.",
			"language":        "en",
			"backend":         "agent-native",
		},
	})
	if err != nil || saveRes.IsError {
		t.Fatalf("save_call_transcript failed: err=%v res=%+v", err, saveRes)
	}

	claimRes, err := cliSess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "check_claim",
		Arguments: map[string]any{
			"person": "Meera",
			"claim":  "Meera promised the deposit refund by Monday",
			"save":   true,
		},
	})
	if err != nil || claimRes.IsError {
		t.Fatalf("check_claim failed: err=%v res=%+v", err, claimRes)
	}
	txt := claimRes.Content[0].(*sdkmcp.TextContent).Text
	if !strings.Contains(txt, "two more weeks") || !strings.Contains(txt, "credited by Monday") {
		t.Fatalf("expected both WhatsApp and Call evidence in check_claim output:\n%s", txt)
	}

	// Persist verified verdict on saved claim #1 via set_person_context.
	updRes, err := cliSess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "set_person_context",
		Arguments: map[string]any{
			"person":       "Meera",
			"claim_id":     1,
			"claim_status": "contradicted",
			"claim_notes":  "Call on Nov 20 requested two additional weeks.",
		},
	})
	if err != nil || updRes.IsError {
		t.Fatalf("set_person_context claim update failed: err=%v res=%+v", err, updRes)
	}

	expRes, err := cliSess.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "export_report",
		Arguments: map[string]any{"person": "Meera", "format": "md"},
	})
	if err != nil || expRes.IsError {
		t.Fatalf("export_report failed: err=%v res=%+v", err, expRes)
	}
}
