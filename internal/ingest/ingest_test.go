package ingest

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/anandakrishnone/aletheia/internal/store"
)

func TestParseSamsungCallFilename(t *testing.T) {
	loc := time.FixedZone("IST", 5*3600+30*60)

	cases := []struct {
		name        string
		filename    string
		wantOK      bool
		wantContact string
		wantKind    string
		wantYear    int
		wantMonth   time.Month
		wantDay     int
		wantHour    int
		wantMin     int
		wantSec     int
	}{
		{
			name:        "Modern One UI recording",
			filename:    "Call recording Rahul Sharma_261110_143522.m4a",
			wantOK:      true,
			wantContact: "Rahul Sharma",
			wantKind:    "modern",
			wantYear:    2026, wantMonth: 11, wantDay: 10, wantHour: 14, wantMin: 35, wantSec: 22,
		},
		{
			name:        "Modern with phone number and underscores",
			filename:    "Call recording +91 98765_43210_250803_091500.m4a",
			wantOK:      true,
			wantContact: "+91 98765_43210",
			wantKind:    "modern",
			wantYear:    2025, wantMonth: 8, wantDay: 3, wantHour: 9, wantMin: 15, wantSec: 0,
		},
		{
			name:        "Legacy Samsung format",
			filename:    "Call_Priya Nair_240115_220405.m4a",
			wantOK:      true,
			wantContact: "Priya Nair",
			wantKind:    "legacy",
			wantYear:    2024, wantMonth: 1, wantDay: 15, wantHour: 22, wantMin: 4, wantSec: 5,
		},
		{
			name:     "Unrelated audio file",
			filename: "Voice 001.m4a",
			wantOK:   false,
		},
		{
			name:     "Non-audio file",
			filename: "Call recording Rahul_261110_143522.txt",
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseSamsungCallFilename(tc.filename, loc)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.ContactLabel != tc.wantContact || got.PatternKind != tc.wantKind {
				t.Fatalf("got contact=%q kind=%q, want %q/%q", got.ContactLabel, got.PatternKind, tc.wantContact, tc.wantKind)
			}
			wantTS := time.Date(tc.wantYear, tc.wantMonth, tc.wantDay, tc.wantHour, tc.wantMin, tc.wantSec, 0, loc)
			if !got.StartedAt.Equal(wantTS) {
				t.Fatalf("StartedAt=%v want %v", got.StartedAt, wantTS)
			}
		})
	}
}

func TestSamsungFolderOptInPrivacyFilter(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	person, err := st.UpsertPerson(ctx, store.Person{
		DisplayName:       "Rahul Sharma",
		Phone:             "+91 98765 43210",
		CallMatchPatterns: []string{"Rahul Sharma", "Rahul"},
	})
	if err != nil {
		t.Fatalf("upsert person: %v", err)
	}

	tmpDir := t.TempDir()
	files := []string{
		"Call recording Rahul Sharma_261110_143522.m4a",
		"Call_+91 98765 43210_261111_090000.m4a",
		"Call recording Unselected Stranger_261110_150000.m4a", // MUST be ignored!
		"Call recording Rahulan Other_261110_160000.m4a",       // Word boundary protects against false partial match!
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(tmpDir, f), []byte("fake-m4a-data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	res, err := SyncSamsungCallsFolder(ctx, st, person, tmpDir, SamsungSyncOptions{Location: time.UTC})
	if err != nil {
		t.Fatalf("sync folder: %v", err)
	}
	if res.ScannedFiles != 4 || res.MatchedFiles != 2 || res.SkippedOther != 2 || res.ImportedNew != 2 {
		t.Fatalf("unexpected sync result: %+v", res)
	}

	calls, err := st.ListCalls(ctx, person.ID, 0, 0, false)
	if err != nil || len(calls) != 2 {
		t.Fatalf("expected exactly 2 indexed calls, got %d (err=%v)", len(calls), err)
	}
}

func TestParseWhatsAppTXTAndZip(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	person, err := st.UpsertPerson(ctx, store.Person{
		DisplayName: "Ananya",
		SelfNames:   []string{"Anand"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Includes Android narrow no-break space before am/pm and multiline body.
	sample := "\uFEFF14/11/2026, 9:15\u202fam - Messages and calls are end-to-end encrypted.\n" +
		"14/11/2026, 9:16\u202fam - Ananya: Hey, I will send the signed agreement today\n" +
		"before 5pm for sure.\n" +
		"14/11/2026, 9:20\u202fam - Anand: Great, waiting for it!\n"

	zipPath := filepath.Join(t.TempDir(), "WhatsApp Chat with Ananya.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("_chat.txt")
	_, _ = w.Write([]byte(sample))
	_ = zw.Close()
	_ = zf.Close()

	res, err := ImportWhatsAppFile(ctx, st, person, zipPath, time.UTC)
	if err != nil {
		t.Fatalf("import zip: %v", err)
	}
	if res.ParsedCount != 2 || res.IndexedCount != 2 {
		t.Fatalf("unexpected import result: %+v", res)
	}
	msgs, err := st.ListMessages(ctx, person.ID, 0, 0, 0, 0)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	if msgs[0].FromMe || !msgs[1].FromMe {
		t.Fatalf("unexpected FromMe attribution: msg0=%v msg1=%v", msgs[0].FromMe, msgs[1].FromMe)
	}
	if msgs[0].Body != "Hey, I will send the signed agreement today\nbefore 5pm for sure." {
		t.Fatalf("unexpected multiline body: %q", msgs[0].Body)
	}
}

func TestParseWAConnectJSON(t *testing.T) {
	raw := `[
		{"chat_jid":"919876543210@s.whatsapp.net","id":"MSG1","sender_name":"Rahul","from_me":false,"timestamp":1762770000,"msg_type":"text","body":"Done!"},
		{"chat_jid":"919876543210@s.whatsapp.net","id":"MSG2","sender_name":"Me","from_me":true,"timestamp":1762770120,"msg_type":"text","body":"Thanks"}
	]`
	msgs, err := ParseWAConnectJSON([]byte(raw), 1)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("parse waconnect json: len=%d err=%v", len(msgs), err)
	}
	if msgs[0].ExternalID != "MSG1" || msgs[0].FromMe || !msgs[1].FromMe {
		t.Fatalf("unexpected parsed msgs: %+v", msgs)
	}
}

func TestParseWhatsAppDottedAMPMAndIOSAttachments(t *testing.T) {
	person := store.Person{ID: 1, DisplayName: "Priya", SelfNames: []string{"Anand"}}
	sample := "14/11/2026, 9:16 p.m. - Priya: Sent invoice <This message was edited>\n" +
		"[14/11/2026, 9:18:05 p.m.] Anand: <attached: 00000012-AUDIO-2026-11-14.opus>\n"

	msgs := ParseWhatsAppTXT(sample, person, time.UTC)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 parsed messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Body != "Sent invoice" || time.Unix(msgs[0].Timestamp, 0).UTC().Hour() != 21 {
		t.Fatalf("unexpected msg0: %+v", msgs[0])
	}
	if msgs[1].MsgType != "audio" || msgs[1].MediaFilename != "00000012-AUDIO-2026-11-14.opus" || !msgs[1].FromMe {
		t.Fatalf("unexpected msg1: %+v", msgs[1])
	}
}
