package ingest

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestSamsungCopyLocalSelfCopyGuardAndDedup(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	person, err := st.UpsertPerson(ctx, store.Person{
		DisplayName:       "Rahul Sharma",
		CallMatchPatterns: []string{"Rahul Sharma"},
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	fname := "Call recording Rahul Sharma_261110_143522.m4a"
	payload := []byte("non-empty-samsung-m4a-audio-payload")
	srcPath := filepath.Join(dir, fname)
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	// Copy into a distinct AudioDir first.
	audioDir := filepath.Join(t.TempDir(), "audio")
	res1, err := SyncSamsungCallsFolder(ctx, st, person, dir, SamsungSyncOptions{
		AudioDir:      audioDir,
		CopyLocal:     true,
		FFProbeBinary: "nonexistent-ffprobe-binary",
		Location:      time.UTC,
	})
	if err != nil || res1.ImportedNew != 1 {
		t.Fatalf("first folder copy sync failed: %+v err=%v", res1, err)
	}
	copiedPath := filepath.Join(audioDir, fname)
	gotBytes, err := os.ReadFile(copiedPath)
	if err != nil || string(gotBytes) != string(payload) {
		t.Fatalf("copied audio mismatch: %q err=%v", string(gotBytes), err)
	}

	// Self-copy safety: folder == AudioDir must NOT truncate the existing audio file!
	res2, err := SyncSamsungCallsFolder(ctx, st, person, audioDir, SamsungSyncOptions{
		AudioDir:      audioDir,
		CopyLocal:     true,
		FFProbeBinary: "nonexistent-ffprobe-binary",
		Location:      time.UTC,
	})
	if err != nil || res2.AlreadyIndexed != 1 || res2.ImportedNew != 0 {
		t.Fatalf("self-copy sync unexpected: %+v err=%v", res2, err)
	}
	afterBytes, err := os.ReadFile(copiedPath)
	if err != nil || string(afterBytes) != string(payload) {
		t.Fatalf("self-copy corrupted or truncated audio file: %q err=%v", string(afterBytes), err)
	}
}

func TestSyncSamsungCallsADBWithFakeADBAndFFProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test helper")
	}
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	person, err := st.UpsertPerson(ctx, store.Person{
		DisplayName:       "Rahul Sharma",
		CallMatchPatterns: []string{"Rahul Sharma", "Rahul"},
	})
	if err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	pullLog := filepath.Join(binDir, "pulls.log")

	fakeADB := filepath.Join(binDir, "adb")
	adbScript := `#!/bin/sh
if [ "$1" = "-s" ]; then
  shift 2
fi
if [ "$1" = "shell" ]; then
  case "$2" in
    *"/sdcard/Recordings/Call"*)
      printf "Call recording Rahul Sharma_261110_103000.m4a\r\nCall recording Unselected Person_261110_110000.m4a\r\nVoice 001.m4a\r\n"
      exit 0
      ;;
    *"/sdcard/Call"*)
      echo "__ALETHEIA_MISSING_DIR__"
      exit 0
      ;;
    *"/sdcard/Multi"*)
      echo "error: more than one device/emulator" >&2
      exit 1
      ;;
  esac
fi
if [ "$1" = "pull" ]; then
  echo "$2 -> $3" >> "` + pullLog + `"
  printf "fake-adb-m4a-bytes" > "$3"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(fakeADB, []byte(adbScript), 0o755); err != nil {
		t.Fatal(err)
	}

	fakeFFProbe := filepath.Join(binDir, "ffprobe")
	ffprobeScript := `#!/bin/sh
echo '{"format":{"duration":"123.5"},"streams":[{"codec_type":"audio","codec_name":"aac","duration":"123.5"}]}'
`
	if err := os.WriteFile(fakeFFProbe, []byte(ffprobeScript), 0o755); err != nil {
		t.Fatal(err)
	}

	audioDir := filepath.Join(t.TempDir(), "audio")

	// Dry-run matches without pulling or writing DB.
	dryRes, err := SyncSamsungCallsADB(ctx, st, person, SamsungSyncOptions{
		ADBBinary:  fakeADB,
		ADBSerial:  "R58M1234",
		DryRun:     true,
		Location:   time.UTC,
	})
	if err != nil || dryRes.ScannedFiles != 2 || dryRes.MatchedFiles != 1 || dryRes.SkippedOther != 1 || dryRes.ImportedNew != 0 {
		t.Fatalf("ADB dry-run unexpected: %+v err=%v", dryRes, err)
	}

	// Real selective pull pulls ONLY Rahul and runs ffprobe.
	res, err := SyncSamsungCallsADB(ctx, st, person, SamsungSyncOptions{
		ADBBinary:     fakeADB,
		ADBSerial:     "R58M1234",
		FFProbeBinary: fakeFFProbe,
		AudioDir:      audioDir,
		Location:      time.UTC,
	})
	if err != nil || res.ImportedNew != 1 || res.SkippedOther != 1 {
		t.Fatalf("ADB pull unexpected: %+v err=%v", res, err)
	}
	calls, err := st.ListCalls(ctx, person.ID, 0, 0, false)
	if err != nil || len(calls) != 1 || calls[0].DurationSec != 123.5 || calls[0].Codec != "aac" {
		t.Fatalf("probed call unexpected: %+v err=%v", calls, err)
	}

	// Second run skips re-pulling already-indexed local file.
	res2, err := SyncSamsungCallsADB(ctx, st, person, SamsungSyncOptions{
		ADBBinary:     fakeADB,
		ADBSerial:     "R58M1234",
		FFProbeBinary: fakeFFProbe,
		AudioDir:      audioDir,
		Location:      time.UTC,
	})
	if err != nil || res2.AlreadyIndexed != 1 || res2.ImportedNew != 0 {
		t.Fatalf("ADB second run unexpected: %+v err=%v", res2, err)
	}
	logData, _ := os.ReadFile(pullLog)
	if got := strings.Count(string(logData), "->"); got != 1 {
		t.Fatalf("expected exactly 1 ADB pull across 2 runs, got %d:\n%s", got, string(logData))
	}

	// Multi-device error messaging check.
	if _, err := SyncSamsungCallsADB(ctx, st, person, SamsungSyncOptions{
		ADBBinary:  fakeADB,
		DeviceDirs: []string{"/sdcard/Multi"},
		DryRun:     true,
	}); err == nil || !strings.Contains(err.Error(), "--serial") {
		t.Fatalf("expected --serial guidance error, got %v", err)
	}
}

func TestSyncWhatsAppViaWAConnectAndFileFormats(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script test helper")
	}
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	person, err := st.UpsertPerson(ctx, store.Person{
		DisplayName: "Ananya",
		WAChat:      "Ananya",
		SelfNames:   []string{"Anand"},
	})
	if err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	fakeWac := filepath.Join(binDir, "waconnect")
	wacScript := `#!/bin/sh
OUT=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-out" ]; then OUT="$2"; shift 2; continue; fi
  if [ "$1" = "FAIL_CHAT" ]; then echo "chat not found" >&2; exit 1; fi
  shift
done
printf '{"id":"W1","sender_name":"","from_me":false,"timestamp":1762770000,"body":"Hello from JSONL"}\n{"id":"","sender_name":"Me","from_me":true,"timestamp":1762770060,"body":"Reply"}\n' > "$OUT"
`
	if err := os.WriteFile(fakeWac, []byte(wacScript), 0o755); err != nil {
		t.Fatal(err)
	}

	res, err := SyncWhatsAppViaWAConnect(ctx, st, person, WAConnectOptions{
		Binary:  fakeWac,
		DataDir: "/tmp/wac-data",
		After:   "2026-11-01",
		Before:  "2026-12-01",
	})
	if err != nil || res.ParsedCount != 2 || res.IndexedCount != 2 {
		t.Fatalf("SyncWhatsAppViaWAConnect unexpected: %+v err=%v", res, err)
	}
	msgs, err := st.ListMessages(ctx, person.ID, 0, 0, 0, 0)
	if err != nil || len(msgs) != 2 || msgs[0].SenderName != "Ananya" {
		t.Fatalf("expected blank sender fallback to DisplayName, got %+v err=%v", msgs, err)
	}
	if _, err := SyncWhatsAppViaWAConnect(ctx, st, person, WAConnectOptions{Binary: fakeWac, ChatOverride: "FAIL_CHAT"}); err == nil {
		t.Fatalf("expected error on waconnect failure")
	}

	// Test .jsonl, .txt (US MM/DD/YY format), unsupported extension, and zip without .txt.
	tmp := t.TempDir()
	jsonlPath := filepath.Join(tmp, "chat.jsonl")
	_ = os.WriteFile(jsonlPath, []byte(`{"id":"JL1","sender_name":"Ananya","from_me":false,"timestamp":1762770200,"body":"From jsonl"}`+"\n"), 0o600)
	if r, err := ImportWhatsAppFile(ctx, st, person, jsonlPath, time.UTC); err != nil || r.IndexedCount != 1 {
		t.Fatalf("import .jsonl: %+v err=%v", r, err)
	}

	txtPath := filepath.Join(tmp, "us_chat.txt")
	_ = os.WriteFile(txtPath, []byte("11/25/26, 2:30 PM - Ananya: US date format check\n"), 0o600)
	if r, err := ImportWhatsAppFile(ctx, st, person, txtPath, time.UTC); err != nil || r.IndexedCount != 1 {
		t.Fatalf("import .txt: %+v err=%v", r, err)
	}

	if _, err := ImportWhatsAppFile(ctx, st, person, filepath.Join(tmp, "chat.csv"), time.UTC); err == nil {
		t.Fatalf("expected unsupported extension error")
	}

	emptyZip := filepath.Join(tmp, "notxt.zip")
	zf, _ := os.Create(emptyZip)
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("photo.jpg")
	_, _ = w.Write([]byte("jpg"))
	_ = zw.Close()
	_ = zf.Close()
	if _, err := ImportWhatsAppFile(ctx, st, person, emptyZip, time.UTC); err == nil {
		t.Fatalf("expected error when zip has no .txt")
	}
}
