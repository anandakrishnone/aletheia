package store

import (
	"context"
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
