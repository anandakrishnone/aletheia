package analytics

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anandakrishnone/aletheia/internal/store"
)

func seedTestStore(t *testing.T) (*store.Store, store.Person) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	p, err := st.UpsertPerson(ctx, store.Person{
		DisplayName:  "Vikram",
		Role:         "Contractor",
		Relationship: "Home renovation vendor",
		ContextNotes: "Claims tile delivery was delayed by supplier",
	})
	if err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC).Unix()
	msgs := []store.Message{
		{ExternalID: "m1", Source: "waconnect", SenderName: "Me", FromMe: true, Timestamp: base, Body: "Did you place the tile delivery order?"},
		{ExternalID: "m2", Source: "waconnect", SenderName: "Vikram", FromMe: false, Timestamp: base + 600, Body: "Yes, supplier confirmed tile delivery for Monday"},
		{ExternalID: "m3", Source: "waconnect", SenderName: "Me", FromMe: true, Timestamp: base + 1200, Body: "Great, sending advance receipt"},
		// New session 6 hours later (after the call)
		{ExternalID: "m4", Source: "waconnect", SenderName: "Vikram", FromMe: false, Timestamp: base + 7*3600, Body: "Supplier is still holding the tile delivery truck"},
	}
	if _, err := st.UpsertMessages(ctx, p.ID, msgs); err != nil {
		t.Fatal(err)
	}

	call, _, err := st.UpsertCall(ctx, store.Call{
		PersonID:     p.ID,
		CallUID:      "Call recording Vikram_261115_140000.m4a",
		Source:       "samsung_adb",
		Filename:     "Call recording Vikram_261115_140000.m4a",
		LocalPath:    "/tmp/vikram_call.m4a",
		ContactLabel: "Vikram",
		StartedAt:    base + 4*3600,
		DurationSec:  180,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCallTranscript(ctx, call.ID, "gemini", "en",
		"Honestly I forgot to place the tile delivery order last week, I am ordering it today.",
		"Admitted tile order had not been placed yet", nil); err != nil {
		t.Fatal(err)
	}
	return st, p
}

func TestPersonStatsAndTimeline(t *testing.T) {
	ctx := context.Background()
	st, p := seedTestStore(t)
	defer st.Close()

	stats, err := ComputePersonStats(ctx, st, p, 0, 0, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TotalMessages != 4 || stats.MessagesFromMe != 2 || stats.MessagesFromThem != 2 {
		t.Fatalf("unexpected msg stats: %+v", stats)
	}
	if stats.ConversationBlocks != 2 || stats.InitiatedByMe != 1 || stats.InitiatedByThem != 1 {
		t.Fatalf("unexpected session stats: %+v", stats)
	}
	if stats.TotalCalls != 1 || stats.TranscribedCalls != 1 || stats.TotalCallMinutes != 3 {
		t.Fatalf("unexpected call stats: %+v", stats)
	}

	tl, err := BuildTimeline(ctx, st, p, TimelineOptions{Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if tl.TotalMatched != 5 || len(tl.Items) != 5 {
		t.Fatalf("expected 5 unified timeline items, got %d", tl.TotalMatched)
	}
	if tl.Items[3].Channel != "call" {
		t.Fatalf("expected call interleaved at index 3, got %+v", tl.Items[3])
	}
}

func TestCallVsTextDiffCheckClaimAndExport(t *testing.T) {
	ctx := context.Background()
	st, p := seedTestStore(t)
	defer st.Close()

	diff, err := BuildCallVsTextDiff(ctx, st, p, DiffOptions{Topic: "tile delivery", WindowHours: 12, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	if len(diff.Windows) != 1 {
		t.Fatalf("expected 1 call window, got %d", len(diff.Windows))
	}
	if len(diff.Windows[0].TextsBefore) != 3 || len(diff.Windows[0].TextsAfter) != 1 {
		t.Fatalf("unexpected surrounding texts: before=%d after=%d", len(diff.Windows[0].TextsBefore), len(diff.Windows[0].TextsAfter))
	}
	if len(diff.TopicCallHits) == 0 || len(diff.TopicTextHits) == 0 {
		t.Fatalf("expected topic hits on both channels: calls=%d texts=%d", len(diff.TopicCallHits), len(diff.TopicTextHits))
	}

	claimRes, err := CheckClaim(ctx, st, p, ClaimCheckOptions{
		Claim:    "Vikram placed the tile delivery order on time and the supplier delayed it",
		Save:     true,
		Location: time.UTC,
	})
	if err != nil {
		t.Fatal(err)
	}
	if claimRes.SavedClaimID == 0 || len(claimRes.WhatsAppEvidence) == 0 || len(claimRes.CallEvidence) == 0 {
		t.Fatalf("expected cross-channel claim evidence: %+v", claimRes)
	}

	rep, err := ExportReport(ctx, st, p, ExportOptions{Format: "md", OutputDir: t.TempDir(), Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(rep.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "Aletheia Evidence Dossier") || !strings.Contains(string(content), "forgot to place the tile delivery order") {
		t.Fatalf("exported report missing expected sections:\n%s", string(content))
	}
}

func TestParseTimeFilterEndInclusive(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ts, err := ParseTimeFilterEnd("2026-11-15", now)
	if err != nil {
		t.Fatal(err)
	}
	got := time.Unix(ts, 0).UTC()
	if got.Hour() != 23 || got.Minute() != 59 || got.Second() != 59 {
		t.Fatalf("expected 23:59:59 inclusive end-of-day, got %v", got)
	}

	// Verify ParseTimeFilter forms and strict rejection of malformed suffixes like "7abcd".
	if gotToday, err := ParseTimeFilter("today", now); err != nil || time.Unix(gotToday, 0).UTC().Hour() != 0 {
		t.Fatalf("today filter unexpected: %d err=%v", gotToday, err)
	}
	if got7d, err := ParseTimeFilter("7d", now); err != nil || got7d != now.Add(-7*24*time.Hour).Unix() {
		t.Fatalf("7d filter unexpected: %d err=%v", got7d, err)
	}
	if got24h, err := ParseTimeFilter("24h", now); err != nil || got24h != now.Add(-24*time.Hour).Unix() {
		t.Fatalf("24h filter unexpected: %d err=%v", got24h, err)
	}
	if gotRFC, err := ParseTimeFilter("2026-11-10T10:30:00Z", now); err != nil || gotRFC == 0 {
		t.Fatalf("RFC3339 filter unexpected: %d err=%v", gotRFC, err)
	}
	for _, bad := range []string{"7abcd", "-5d", "not-a-date", "0d"} {
		if _, err := ParseTimeFilter(bad, now); err == nil {
			t.Errorf("expected ParseTimeFilter(%q) to fail", bad)
		}
	}
}

func TestExportReportJSON(t *testing.T) {
	ctx := context.Background()
	st, p := seedTestStore(t)
	defer st.Close()

	rep, err := ExportReport(ctx, st, p, ExportOptions{Format: "json", OutputDir: t.TempDir(), Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(rep.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"person"`) || !strings.Contains(string(raw), `"stats"`) {
		t.Fatalf("JSON export missing expected fields:\n%s", string(raw))
	}
}
