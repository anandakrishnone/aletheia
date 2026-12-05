package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOptInPrivacyAndFTS5UnifiedSearch(t *testing.T) {
	ctx := context.Background()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Unselected person ID cannot receive messages or calls.
	if _, err := st.UpsertMessages(ctx, 999, []Message{{ExternalID: "m1", Source: "waconnect", Body: "secret", Timestamp: 1700000000}}); err == nil {
		t.Fatalf("expected error inserting messages for non-opted-in person")
	}

	// Explicitly opt in a contact.
	p, err := st.UpsertPerson(ctx, Person{
		DisplayName:       "Rahul Sharma",
		Role:              "Co-founder",
		Relationship:      "Business partner",
		ContextNotes:      "Claims invoices were paid on time",
		WAChat:            "Rahul Sharma",
		Phone:             "+91 98765 43210",
		CallMatchPatterns: []string{"Rahul Sharma", "Rahul"},
	})
	if err != nil {
		t.Fatalf("upsert person: %v", err)
	}
	if p.Slug != "rahul-sharma" {
		t.Fatalf("unexpected slug %q", p.Slug)
	}

	// Resolve by phone suffix and partial name.
	if got, err := st.ResolvePerson(ctx, "9876543210"); err != nil || got.ID != p.ID {
		t.Fatalf("resolve by phone failed: %v %+v", err, got)
	}

	// Insert WhatsApp messages (idempotent upsert check).
	t0 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC).Unix()
	msgs := []Message{
		{ExternalID: "wa-1", Source: "waconnect", SenderName: "Rahul Sharma", FromMe: false, Timestamp: t0, MsgType: "text", Body: "I already transferred the invoice payment yesterday"},
		{ExternalID: "wa-2", Source: "waconnect", SenderName: "Me", FromMe: true, Timestamp: t0 + 300, MsgType: "text", Body: "Can you share the UTR reference number?"},
	}
	n, err := st.UpsertMessages(ctx, p.ID, msgs)
	if err != nil || n != 2 {
		t.Fatalf("upsert messages: n=%d err=%v", n, err)
	}
	// Re-inserting same external IDs should not duplicate rows.
	if _, err := st.UpsertMessages(ctx, p.ID, msgs); err != nil {
		t.Fatalf("re-upsert messages: %v", err)
	}
	listed, err := st.ListMessages(ctx, p.ID, 0, 0, 0, 0)
	if err != nil || len(listed) != 2 {
		t.Fatalf("expected 2 deduplicated messages, got %d (err=%v)", len(listed), err)
	}

	// Insert Samsung call recording (pending transcript initially).
	call, inserted, err := st.UpsertCall(ctx, Call{
		PersonID:     p.ID,
		CallUID:      "Call recording Rahul Sharma_261110_103000.m4a",
		Source:       "samsung_adb",
		Filename:     "Call recording Rahul Sharma_261110_103000.m4a",
		LocalPath:    "/tmp/call1.m4a",
		ContactLabel: "Rahul Sharma",
		StartedAt:    t0 + 1800,
		DurationSec:  245.5,
	})
	if err != nil || !inserted {
		t.Fatalf("upsert call: inserted=%v err=%v", inserted, err)
	}

	// Before transcription, FTS search only hits WhatsApp.
	hits, err := st.SearchEvidence(ctx, SearchOptions{PersonID: p.ID, Query: "invoice payment"})
	if err != nil || len(hits) != 1 || hits[0].Channel != "whatsapp" {
		t.Fatalf("expected 1 whatsapp hit, got %+v (err=%v)", hits, err)
	}

	// Cache call transcript (agent-native flow) -> FTS trigger should index it immediately.
	call, err = st.SaveCallTranscript(ctx, call.ID, "agent-native", "en", "Actually I haven't sent the invoice payment yet, I will send it Friday.", "Admitted invoice not yet paid", []TranscriptSegment{
		{StartSec: 0, EndSec: 6.5, Speaker: "Rahul Sharma", Text: "Actually I haven't sent the invoice payment yet, I will send it Friday."},
	})
	if err != nil || call.TranscriptStatus != "transcribed" {
		t.Fatalf("save transcript: %+v err=%v", call, err)
	}

	// Unified FTS search now finds BOTH WhatsApp and Call evidence!
	hits, err = st.SearchEvidence(ctx, SearchOptions{PersonID: p.ID, Query: "invoice payment"})
	if err != nil || len(hits) != 2 {
		t.Fatalf("expected 2 unified hits (whatsapp+call), got %d: %+v (err=%v)", len(hits), hits, err)
	}

	// RemovePerson cleans up everything including FTS entries.
	if _, err := st.RemovePerson(ctx, p.Slug); err != nil {
		t.Fatalf("remove person: %v", err)
	}
	hits, err = st.SearchEvidence(ctx, SearchOptions{Query: "invoice payment"})
	if err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits after RemovePerson, got %+v (err=%v)", hits, err)
	}
}

func TestRedactOTP(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Your WhatsApp verification code is 482910. Do not share.", "Your WhatsApp verification code is [REDACTED_OTP]. Do not share."},
		{"482-910 is your login code", "[REDACTED_OTP] is your login code"},
		{"Bank OTP: 912345 valid for 5 mins", "Bank OTP: [REDACTED_OTP] valid for 5 mins"},
		// Non-OTP numbers (invoices, phone numbers, dates) MUST stay intact.
		{"Transferred Rs 45000 for invoice 202611 on 14/11/2026", "Transferred Rs 45000 for invoice 202611 on 14/11/2026"},
	}
	for _, tc := range cases {
		if got := RedactOTP(tc.in); got != tc.want {
			t.Errorf("RedactOTP(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFileBackedStoreLifecycleQueriesAndClaims(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sub", "aletheia.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	if st.Path() != dbPath {
		t.Fatalf("Path() = %q, want %q", st.Path(), dbPath)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(dbPath); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions on db file, got err=%v mode=%v", err, fi.Mode().Perm())
		}
	}

	p1, err := st.UpsertPerson(ctx, Person{
		DisplayName: "Rahul Sharma",
		Role:        "Vendor",
		WAChat:      "Rahul Sharma",
		Phone:       "+91 98765 43210",
	})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := st.UpsertPerson(ctx, Person{
		DisplayName:       "Rahul Verma",
		Role:              "Advisor",
		WAChat:            "Rahul Verma",
		Phone:             "+91 91111 22222",
		CallMatchPatterns: []string{"Advisor RV"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// UpdatePersonContext + ListPersons + GetPersonByID + ResolvePerson branches.
	updated, err := st.UpdatePersonContext(ctx, p1.Slug, "Primary Vendor", "Long-term partner", "Tracks billing closely")
	if err != nil || updated.Role != "Primary Vendor" || updated.Relationship != "Long-term partner" || updated.ContextNotes != "Tracks billing closely" {
		t.Fatalf("UpdatePersonContext failed: %+v err=%v", updated, err)
	}
	people, err := st.ListPersons(ctx)
	if err != nil || len(people) != 2 {
		t.Fatalf("ListPersons: len=%d err=%v", len(people), err)
	}
	if got, err := st.GetPersonByID(ctx, p2.ID); err != nil || got.Slug != "rahul-verma" {
		t.Fatalf("GetPersonByID failed: %+v err=%v", got, err)
	}
	if got, err := st.ResolvePerson(ctx, "Advisor RV"); err != nil || got.ID != p2.ID {
		t.Fatalf("resolve by call pattern failed: %+v err=%v", got, err)
	}
	if got, err := st.ResolvePerson(ctx, "Verma"); err != nil || got.ID != p2.ID {
		t.Fatalf("resolve by unique substring failed: %+v err=%v", got, err)
	}
	if _, err := st.ResolvePerson(ctx, "Rahul"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguous error for 'Rahul', got %v", err)
	}
	if _, err := st.ResolvePerson(ctx, "Nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := st.ResolvePerson(ctx, "!!!"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for punctuation-only query, got %v", err)
	}
	if _, err := st.ResolvePerson(ctx, "   "); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for blank query, got %v", err)
	}

	// EffectiveText branches.
	if got := (Message{Body: "hello"}).EffectiveText(); got != "hello" {
		t.Fatalf("EffectiveText body = %q", got)
	}
	if got := (Message{MediaCaption: "receipt", Transcript: "paid yesterday"}).EffectiveText(); got != "receipt [voice note] paid yesterday" {
		t.Fatalf("EffectiveText caption+transcript = %q", got)
	}
	if got := (Message{MsgType: "image", MediaFilename: "bill.jpg"}).EffectiveText(); got != "[image: bill.jpg]" {
		t.Fatalf("EffectiveText media placeholder = %q", got)
	}
	if got := (Message{MsgType: "sticker"}).EffectiveText(); got != "[sticker]" {
		t.Fatalf("EffectiveText bare media type = %q", got)
	}

	// Messages: CountMessages, CountMessagesWindow, ListMessagesOrdered, MessageContext, ListStatsInputs.
	base := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC).Unix()
	msgs := []Message{
		{ExternalID: "m1", Source: "waconnect", SenderName: "Me", FromMe: true, Timestamp: base, Body: "First message"},
		{ExternalID: "m2", Source: "waconnect", SenderName: "Rahul Sharma", FromMe: false, Timestamp: base + 60, Body: "Second message about invoice"},
		{ExternalID: "m3", Source: "waconnect", SenderName: "Me", FromMe: true, Timestamp: base + 120, Body: "Third message"},
		{ExternalID: "m4", Source: "waconnect", SenderName: "Rahul Sharma", FromMe: false, Timestamp: base + 180, Body: "Fourth message"},
	}
	if _, err := st.UpsertMessages(ctx, p1.ID, msgs); err != nil {
		t.Fatal(err)
	}
	if n, err := st.CountMessages(ctx, p1.ID); err != nil || n != 4 {
		t.Fatalf("CountMessages = %d err=%v", n, err)
	}
	if n, err := st.CountMessagesWindow(ctx, p1.ID, base+60, base+120); err != nil || n != 2 {
		t.Fatalf("CountMessagesWindow = %d err=%v", n, err)
	}
	descMsgs, err := st.ListMessagesOrdered(ctx, p1.ID, base, base+180, 2, true)
	if err != nil || len(descMsgs) != 2 || descMsgs[0].ExternalID != "m4" || descMsgs[1].ExternalID != "m3" {
		t.Fatalf("ListMessagesOrdered DESC unexpected: %+v err=%v", descMsgs, err)
	}
	ascMsgs, err := st.ListMessagesOrdered(ctx, p1.ID, base, base+180, 0, false)
	if err != nil || len(ascMsgs) != 4 || ascMsgs[0].ExternalID != "m1" {
		t.Fatalf("ListMessagesOrdered ASC unexpected: %+v err=%v", ascMsgs, err)
	}
	beforeCtx, afterCtx, err := st.MessageContext(ctx, p1.ID, ascMsgs[1].ID, ascMsgs[1].Timestamp, 2, 2)
	if err != nil || len(beforeCtx) != 1 || len(afterCtx) != 2 || beforeCtx[0].ExternalID != "m1" || afterCtx[0].ExternalID != "m3" {
		t.Fatalf("MessageContext unexpected: before=%+v after=%+v err=%v", beforeCtx, afterCtx, err)
	}

	// Calls: UpsertCall, CountCalls, ListCalls, ListCallsOrdered, ListPendingCallMeta, ListStatsInputs.
	c1, _, err := st.UpsertCall(ctx, Call{
		PersonID: p1.ID, CallUID: "c1.m4a", Source: "samsung_folder", Filename: "c1.m4a",
		LocalPath: "/tmp/c1.m4a", StartedAt: base + 300, DurationSec: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, _, err := st.UpsertCall(ctx, Call{
		PersonID: p1.ID, CallUID: "c2.m4a", Source: "samsung_folder", Filename: "c2.m4a",
		LocalPath: "/tmp/c2.m4a", StartedAt: base + 600, DurationSec: 120,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCallTranscript(ctx, c1.ID, "gemini", "en", "Invoice paid on Tuesday", "Paid Tuesday", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCallTranscript(ctx, c2.ID, "gemini", "en", "   ", "", nil); err == nil {
		t.Fatalf("expected error on empty transcript")
	}
	if n, err := st.CountCalls(ctx, p1.ID, base, base+1000); err != nil || n != 2 {
		t.Fatalf("CountCalls = %d err=%v", n, err)
	}
	pendingMeta, err := st.ListPendingCallMeta(ctx, p1.ID, base, base+1000)
	if err != nil || len(pendingMeta) != 1 || pendingMeta[0].ID != c2.ID {
		t.Fatalf("ListPendingCallMeta unexpected: %+v err=%v", pendingMeta, err)
	}
	pendingFull, err := st.ListCalls(ctx, p1.ID, base, base+1000, true)
	if err != nil || len(pendingFull) != 1 || pendingFull[0].ID != c2.ID {
		t.Fatalf("ListCalls(onlyPending=true) unexpected: %+v err=%v", pendingFull, err)
	}
	descCalls, err := st.ListCallsOrdered(ctx, p1.ID, base, base+1000, 1, true)
	if err != nil || len(descCalls) != 1 || descCalls[0].ID != c2.ID {
		t.Fatalf("ListCallsOrdered DESC unexpected: %+v err=%v", descCalls, err)
	}
	statMsgs, statCalls, err := st.ListStatsInputs(ctx, p1.ID, base, base+1000)
	if err != nil || len(statMsgs) != 4 || len(statCalls) != 2 {
		t.Fatalf("ListStatsInputs unexpected: msgs=%d calls=%d err=%v", len(statMsgs), len(statCalls), err)
	}

	// Claims: SaveClaim, UpdateClaim, validation errors, ListClaims.
	cl, err := st.SaveClaim(ctx, p1.ID, "Paid invoice on Monday", "", "initial hypothesis")
	if err != nil || cl.Status != "open" {
		t.Fatalf("SaveClaim: %+v err=%v", cl, err)
	}
	if _, err := st.SaveClaim(ctx, p1.ID, "  ", "", ""); err == nil {
		t.Fatalf("expected error on blank claim text")
	}
	if _, err := st.UpdateClaim(ctx, p1.ID, cl.ID, "bogus", ""); err == nil {
		t.Fatalf("expected error on invalid claim status")
	}
	if _, err := st.UpdateClaim(ctx, p1.ID, 99999, "supported", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing claim, got %v", err)
	}
	clUpd, err := st.UpdateClaim(ctx, p1.ID, cl.ID, "contradicted", "Call says Tuesday")
	if err != nil || clUpd.Status != "contradicted" || clUpd.Notes != "Call says Tuesday" {
		t.Fatalf("UpdateClaim: %+v err=%v", clUpd, err)
	}
	claims, err := st.ListClaims(ctx, p1.ID)
	if err != nil || len(claims) != 1 || claims[0].Status != "contradicted" {
		t.Fatalf("ListClaims: %+v err=%v", claims, err)
	}

	// FTS query sanitization and channel filters.
	if q := BuildFTSQuery(`invoice OR "1=1"*`, false); q != `"invoice"* AND "or"` {
		t.Fatalf("unexpected AND FTS query: %q", q)
	}
	if q := BuildFTSQuery("invoice payment", true); q != `"invoice"* OR "payment"*` {
		t.Fatalf("unexpected OR FTS query: %q", q)
	}
	waOnly, err := st.SearchEvidence(ctx, SearchOptions{PersonID: p1.ID, Query: "invoice", Channel: "whatsapp", AfterTS: base, BeforeTS: base + 1000})
	if err != nil || len(waOnly) != 1 || waOnly[0].Channel != "whatsapp" {
		t.Fatalf("SearchEvidence whatsapp-only: %+v err=%v", waOnly, err)
	}
	callOnly, err := st.SearchEvidence(ctx, SearchOptions{PersonID: p1.ID, Query: "invoice", Channel: "call"})
	if err != nil || len(callOnly) != 1 || callOnly[0].Channel != "call" {
		t.Fatalf("SearchEvidence call-only: %+v err=%v", callOnly, err)
	}

	// Close & reopen to verify migration idempotency on an existing database.
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	st2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st2.Close()
	if reopened, err := st2.ListPersons(ctx); err != nil || len(reopened) != 2 {
		t.Fatalf("reopened ListPersons: len=%d err=%v", len(reopened), err)
	}
}
