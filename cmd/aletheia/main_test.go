package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIEndToEndWorkflow(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	// 1. Add opted-in person with flags AFTER positional display name.
	if err := run(ctx, []string{
		"person", "add", "Rahul Sharma",
		"--dir", dataDir,
		"--phone", "+91 98765 43210",
		"--call-match", "Rahul Sharma,Rahul",
		"--role", "Co-founder",
		"--relationship", "Business partner",
		"--self-name", "Anand",
	}); err != nil {
		t.Fatalf("person add: %v", err)
	}

	// 2. Import WhatsApp .txt export.
	waFile := filepath.Join(t.TempDir(), "chat.txt")
	waData := "14/11/2026, 9:16 am - Rahul Sharma: Invoice paid already\n" +
		"14/11/2026, 9:18 am - Anand: Please send UTR\n"
	if err := os.WriteFile(waFile, []byte(waData), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx, []string{"sync", "whatsapp", "--dir", dataDir, "--person", "Rahul Sharma", "--file", waFile}); err != nil {
		t.Fatalf("sync whatsapp: %v", err)
	}

	// 3. Import Samsung call folder (with an unselected contact that must be skipped).
	callsDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(callsDir, "Call recording Rahul Sharma_261114_103000.m4a"), []byte("audio"), 0o600)
	_ = os.WriteFile(filepath.Join(callsDir, "Call recording Other Person_261114_110000.m4a"), []byte("audio"), 0o600)
	if err := run(ctx, []string{"sync", "calls", "--dir", dataDir, "--person", "rahul-sharma", "--folder", callsDir}); err != nil {
		t.Fatalf("sync calls: %v", err)
	}

	// 4. Transcribe in agent-native mode (deferral).
	if err := run(ctx, []string{"transcribe", "--dir", dataDir, "--person", "rahul-sharma", "--backend", "agent-native"}); err != nil {
		t.Fatalf("transcribe agent-native: %v", err)
	}

	// 5. Export dossier report.
	outReport := filepath.Join(t.TempDir(), "dossier.md")
	if err := run(ctx, []string{"export", "--dir", dataDir, "--person", "rahul-sharma", "--format", "md", "--out", outReport}); err != nil {
		t.Fatalf("export: %v", err)
	}
	if st, err := os.Stat(outReport); err != nil || st.Size() == 0 {
		t.Fatalf("expected non-empty report at %s: err=%v", outReport, err)
	}

	// 6. Stats, search, status, list, & connect dry run.
	if err := run(ctx, []string{"stats", "--dir", dataDir, "--person", "rahul-sharma"}); err != nil {
		t.Fatalf("stats: %v", err)
	}
	if err := run(ctx, []string{"search", "--dir", dataDir, "--person", "rahul-sharma", "invoice"}); err != nil {
		t.Fatalf("search: %v", err)
	}
	if err := run(ctx, []string{"connect", "--agent", "cursor", "--no-write", "--json"}); err != nil {
		t.Fatalf("connect dry run: %v", err)
	}
	if err := run(ctx, []string{"person", "list", "--dir", dataDir}); err != nil {
		t.Fatalf("person list: %v", err)
	}
	if err := run(ctx, []string{"status", "--dir", dataDir}); err != nil {
		t.Fatalf("status: %v", err)
	}

	// 7. Remove person with flag after positional arg.
	if err := run(ctx, []string{"person", "remove", "Rahul Sharma", "--dir", dataDir, "--delete-audio"}); err != nil {
		t.Fatalf("person remove: %v", err)
	}
}
