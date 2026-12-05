package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/anandakrishnone/aletheia/internal/store"
)

func seedBenchEnv(b *testing.B) (*store.Store, *sdkmcp.ClientSession, func()) {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	st, err := store.Open(filepath.Join(dir, "bench.db"))
	if err != nil {
		b.Fatal(err)
	}

	// Seed 25 opted-in contacts, with "Rahul Sharma" holding 2,000 WhatsApp messages + 100 calls.
	var rahul store.Person
	for i := 0; i < 25; i++ {
		name := fmt.Sprintf("Contact %02d", i)
		phone := fmt.Sprintf("+91 98000 %05d", i)
		if i == 0 {
			name = "Rahul Sharma"
			phone = "+91 98765 43210"
		}
		p, err := st.UpsertPerson(ctx, store.Person{
			DisplayName:  name,
			Phone:        phone,
			Role:         "Partner",
			Relationship: "Co-founder",
		})
		if err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			rahul = p
		}
	}

	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC).Unix()
	msgs := make([]store.Message, 0, 2000)
	for i := 0; i < 2000; i++ {
		fromMe := i%2 == 0
		body := fmt.Sprintf("Routine update #%d about project milestones and sprint status.", i)
		if i%40 == 0 {
			body = fmt.Sprintf("Invoice payment #%d transferred via NEFT, sharing UTR receipt shortly.", i)
		}
		msgs = append(msgs, store.Message{
			ExternalID: fmt.Sprintf("m-%d", i),
			Source:     "waconnect",
			SenderName: "Rahul Sharma",
			FromMe:     fromMe,
			Timestamp:  base + int64(i)*900,
			MsgType:    "text",
			Body:       body,
		})
	}
	if _, err := st.UpsertMessages(ctx, rahul.ID, msgs); err != nil {
		b.Fatal(err)
	}

	for i := 0; i < 100; i++ {
		c, _, err := st.UpsertCall(ctx, store.Call{
			PersonID:     rahul.ID,
			CallUID:      fmt.Sprintf("Call recording Rahul Sharma_2601%02d_%02d0000.m4a", (i%28)+1, i%24),
			Source:       "samsung_adb",
			Filename:     fmt.Sprintf("Call recording Rahul Sharma_2601%02d_%02d0000.m4a", (i%28)+1, i%24),
			LocalPath:    fmt.Sprintf("/tmp/call_%d.m4a", i),
			ContactLabel: "Rahul Sharma",
			StartedAt:    base + int64(i)*18000,
			DurationSec:  180 + float64(i%120),
		})
		if err != nil {
			b.Fatal(err)
		}
		txt := fmt.Sprintf("Call #%d discussing design schedule and vendor timelines.", i)
		if i%10 == 0 {
			txt = fmt.Sprintf("Call #%d: actually I have not sent the invoice payment yet, I will clear it by Friday.", i)
		}
		if _, err := st.SaveCallTranscript(ctx, c.ID, "whisper", "en", txt, "Call summary", nil); err != nil {
			b.Fatal(err)
		}
	}

	svc := New(st, dir, "bench")
	t1, t2 := sdkmcp.NewInMemoryTransports()
	srvSess, err := svc.Server().Connect(ctx, t1, nil)
	if err != nil {
		b.Fatal(err)
	}
	cli := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "bench-client", Version: "1.0"}, nil)
	cliSess, err := cli.Connect(ctx, t2, nil)
	if err != nil {
		b.Fatal(err)
	}
	cleanup := func() {
		_ = cliSess.Close()
		_ = srvSess.Close()
		_ = st.Close()
	}
	return st, cliSess, cleanup
}

func BenchmarkResolvePerson(b *testing.B) {
	st, _, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := st.ResolvePerson(ctx, "Rahul Sharma"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkToolsList(b *testing.B) {
	_, cli, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	var payloadBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cli.ListTools(ctx, nil)
		if err != nil {
			b.Fatal(err)
		}
		if i == 0 {
			raw, _ := json.Marshal(res.Tools)
			payloadBytes = len(raw)
		}
	}
	b.ReportMetric(float64(payloadBytes), "bytes/payload")
}

func BenchmarkGetPersonStats(b *testing.B) {
	_, cli, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	var payloadBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cli.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "get_person_stats",
			Arguments: map[string]any{"person": "Rahul Sharma"},
		})
		if err != nil || res.IsError {
			b.Fatalf("err=%v res=%+v", err, res)
		}
		if i == 0 {
			payloadBytes = len(res.Content[0].(*sdkmcp.TextContent).Text)
		}
	}
	b.ReportMetric(float64(payloadBytes), "bytes/payload")
}

func BenchmarkSearchEvidence(b *testing.B) {
	_, cli, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	var payloadBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cli.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "search_evidence",
			Arguments: map[string]any{"person": "Rahul Sharma", "query": "invoice payment", "limit": 10},
		})
		if err != nil || res.IsError {
			b.Fatalf("err=%v res=%+v", err, res)
		}
		if i == 0 {
			payloadBytes = len(res.Content[0].(*sdkmcp.TextContent).Text)
		}
	}
	b.ReportMetric(float64(payloadBytes), "bytes/payload")
}

func BenchmarkCheckClaim(b *testing.B) {
	_, cli, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	var payloadBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cli.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "check_claim",
			Arguments: map[string]any{"person": "Rahul Sharma", "claim": "Rahul already sent the invoice payment", "limit": 10},
		})
		if err != nil || res.IsError {
			b.Fatalf("err=%v res=%+v", err, res)
		}
		if i == 0 {
			payloadBytes = len(res.Content[0].(*sdkmcp.TextContent).Text)
		}
	}
	b.ReportMetric(float64(payloadBytes), "bytes/payload")
}

func BenchmarkGetTimeline(b *testing.B) {
	_, cli, cleanup := seedBenchEnv(b)
	defer cleanup()
	ctx := context.Background()
	var payloadBytes int
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := cli.CallTool(ctx, &sdkmcp.CallToolParams{
			Name:      "get_timeline",
			Arguments: map[string]any{"person": "Rahul Sharma", "limit": 25, "newest_first": true},
		})
		if err != nil || res.IsError {
			b.Fatalf("err=%v res=%+v", err, res)
		}
		if i == 0 {
			payloadBytes = len(res.Content[0].(*sdkmcp.TextContent).Text)
		}
	}
	b.ReportMetric(float64(payloadBytes), "bytes/payload")
}
