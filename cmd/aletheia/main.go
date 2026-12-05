package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/anandakrishnone/aletheia/internal/analytics"
	"github.com/anandakrishnone/aletheia/internal/ingest"
	"github.com/anandakrishnone/aletheia/internal/mcpserver"
	"github.com/anandakrishnone/aletheia/internal/setup"
	"github.com/anandakrishnone/aletheia/internal/store"
	"github.com/anandakrishnone/aletheia/internal/transcribe"
)

var version = "0.1.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "aletheia: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}
	cmd := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	switch cmd {
	case "help", "-h", "--help":
		printUsage()
		return nil
	case "version", "-v", "--version":
		fmt.Printf("aletheia %s\n", version)
		return nil
	case "connect":
		return runConnect(ctx, rest)
	case "person":
		return runPerson(ctx, rest)
	case "sync":
		return runSync(ctx, rest)
	case "transcribe":
		return runTranscribe(ctx, rest)
	case "serve", "mcp":
		return runServe(ctx, rest)
	case "stats":
		return runStats(ctx, rest)
	case "search":
		return runSearch(ctx, rest)
	case "export":
		return runExport(ctx, rest)
	case "status":
		return runStatus(ctx, rest)
	default:
		printUsage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func defaultDataDir() string {
	if env := strings.TrimSpace(os.Getenv("ALETHEIA_DIR")); env != "" {
		return expandHome(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".aletheia"
	}
	return filepath.Join(home, ".aletheia")
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

func openStore(dir string) (*store.Store, string, error) {
	dataDir := strings.TrimSpace(dir)
	if dataDir == "" {
		dataDir = defaultDataDir()
	} else {
		dataDir = expandHome(dataDir)
	}
	st, err := store.Open(filepath.Join(dataDir, "aletheia.db"))
	if err != nil {
		return nil, "", err
	}
	return st, dataDir, nil
}

// --- connect ---

func runConnect(_ context.Context, args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	dir := fs.String("dir", "", "Optional custom data directory to pass to `aletheia serve --dir`")
	agent := fs.String("agent", "auto", "Target AI host(s): auto, all, or comma-separated host names")
	noWrite := fs.Bool("no-write", false, "Print config snippets without writing host files")
	asJSON := fs.Bool("json", false, "Output structured JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	exePath, err := os.Executable()
	if err != nil || strings.TrimSpace(exePath) == "" {
		exePath = "aletheia"
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}

	var targets []string
	switch strings.ToLower(strings.TrimSpace(*agent)) {
	case "", "auto":
		targets = setup.DetectInstalled(home)
	case "all":
		targets = append([]string(nil), setup.SupportedTargets...)
	default:
		targets = splitCSV(*agent)
	}

	explicitDir := ""
	if strings.TrimSpace(*dir) != "" {
		explicitDir = expandHome(*dir)
	}
	results := make([]setup.TargetResult, 0, len(targets))
	for _, t := range targets {
		results = append(results, setup.ConfigureTarget(t, home, exePath, explicitDir, *noWrite))
	}

	if *asJSON {
		out := map[string]any{
			"ok":                true,
			"service":           "aletheia",
			"version":           version,
			"executable":        exePath,
			"dry_run":           *noWrite,
			"configured_agents": results,
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return nil
	}

	if *noWrite {
		fmt.Println("aletheia connect (dry run; no files written):")
	} else {
		fmt.Println("aletheia connect:")
	}
	for _, r := range results {
		state := "preview"
		if r.Applied {
			state = "wired"
		} else if r.Error != "" {
			state = "error: " + r.Error
		}
		fmt.Printf("  [%-7s] %-15s %s\n", state, r.Agent, fallback(r.ConfigPath, "(generic stdio snippet)"))
	}
	return nil
}

// --- person ---

func runPerson(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: aletheia person <add|list|remove> [flags]")
		return nil
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]

	switch sub {
	case "add":
		fs := flag.NewFlagSet("person add", flag.ContinueOnError)
		dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
		slug := fs.String("slug", "", "Optional custom slug")
		waChat := fs.String("wa-chat", "", "WhatsApp chat name, phone, or JID for waconnect")
		phone := fs.String("phone", "", "Contact phone number")
		callMatch := fs.String("call-match", "", "Comma-separated Samsung call contact match patterns")
		selfNames := fs.String("self-name", "", "Comma-separated sender name(s) representing 'Me' in .txt/.zip exports")
		role := fs.String("role", "", "Who they are (e.g. Co-founder, Vendor, Landlord)")
		rel := fs.String("relationship", "", "Relationship context")
		notes := fs.String("notes", "", "Freeform context notes")
		if err := fs.Parse(reorderFlagsFirst(rest, map[string]bool{
			"dir": true, "slug": true, "wa-chat": true, "phone": true,
			"call-match": true, "self-name": true, "role": true, "relationship": true, "notes": true,
		})); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: aletheia person add <display-name> [flags]")
		}
		displayName := strings.TrimSpace(strings.Join(fs.Args(), " "))

		st, _, err := openStore(*dir)
		if err != nil {
			return err
		}
		defer st.Close()

		p, err := st.UpsertPerson(ctx, store.Person{
			Slug:              *slug,
			DisplayName:       displayName,
			Role:              *role,
			Relationship:      *rel,
			ContextNotes:      *notes,
			WAChat:            *waChat,
			Phone:             *phone,
			CallMatchPatterns: splitCSV(*callMatch),
			SelfNames:         splitCSV(*selfNames),
		})
		if err != nil {
			return err
		}
		fmt.Printf("Opted in %s (slug: %s)\n", p.DisplayName, p.Slug)
		fmt.Printf("  WhatsApp chat : %s\n", fallback(p.WAChat, p.DisplayName))
		fmt.Printf("  Call matchers : %s\n", strings.Join(p.CallMatchPatterns, ", "))
		if p.Role != "" || p.Relationship != "" {
			fmt.Printf("  Context       : %s (%s)\n", p.Role, p.Relationship)
		}
		return nil

	case "list":
		fs := flag.NewFlagSet("person list", flag.ContinueOnError)
		dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		st, _, err := openStore(*dir)
		if err != nil {
			return err
		}
		defer st.Close()

		people, err := st.ListPersons(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			b, _ := json.MarshalIndent(people, "", "  ")
			fmt.Println(string(b))
			return nil
		}
		if len(people) == 0 {
			fmt.Println("No opted-in contacts yet. Add one with: aletheia person add \"Name\" --role \"...\"")
			return nil
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "SLUG\tNAME\tROLE\tWA MSGS\tCALLS (TRANSCRIBED/TOTAL)\tCLAIMS")
		for _, p := range people {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d/%d\t%d\n",
				p.Slug, p.DisplayName, fallback(p.Role, "-"), p.MessageCount, p.TranscribedCalls, p.CallCount, p.ClaimCount)
		}
		return tw.Flush()

	case "remove", "rm":
		fs := flag.NewFlagSet("person remove", flag.ContinueOnError)
		dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
		delAudio := fs.Bool("delete-audio", false, "Also delete locally pulled audio folder for this person")
		if err := fs.Parse(reorderFlagsFirst(rest, map[string]bool{"dir": true})); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: aletheia person remove <name-or-slug> [--delete-audio]")
		}
		target := strings.Join(fs.Args(), " ")
		st, dataDir, err := openStore(*dir)
		if err != nil {
			return err
		}
		defer st.Close()

		removed, err := st.RemovePerson(ctx, target)
		if err != nil {
			return err
		}
		if *delAudio {
			_ = os.RemoveAll(filepath.Join(dataDir, "audio", removed.Slug))
		}
		fmt.Printf("Removed %s (%s) and purged all indexed messages, calls, claims, and FTS entries.\n", removed.DisplayName, removed.Slug)
		return nil

	default:
		return fmt.Errorf("unknown person subcommand %q (expected add, list, or remove)", sub)
	}
}

// --- sync ---

func runSync(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Println("Usage: aletheia sync <whatsapp|calls> --person <name-or-slug> [flags]")
		return nil
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]

	switch sub {
	case "whatsapp", "wa":
		fs := flag.NewFlagSet("sync whatsapp", flag.ContinueOnError)
		dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
		personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
		via := fs.String("via", "waconnect", "Source: waconnect or file")
		filePath := fs.String("file", "", "Path to WhatsApp .zip, .txt, .json, or .jsonl export")
		chat := fs.String("chat", "", "Override WhatsApp chat query passed to waconnect")
		after := fs.String("after", "", "Optional -after filter passed to waconnect")
		before := fs.String("before", "", "Optional -before filter passed to waconnect")
		waDir := fs.String("waconnect-dir", "", "Optional -dir passed to waconnect")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*personQ) == "" {
			return fmt.Errorf("--person is required (aletheia never syncs unselected contacts)")
		}
		st, _, err := openStore(*dir)
		if err != nil {
			return err
		}
		defer st.Close()

		person, err := st.ResolvePerson(ctx, *personQ)
		if err != nil {
			return err
		}

		var res ingest.WhatsAppSyncResult
		if strings.TrimSpace(*filePath) != "" || strings.EqualFold(*via, "file") {
			if strings.TrimSpace(*filePath) == "" {
				return fmt.Errorf("--file is required when --via file")
			}
			res, err = ingest.ImportWhatsAppFile(ctx, st, person, expandHome(*filePath), time.Local)
		} else {
			res, err = ingest.SyncWhatsAppViaWAConnect(ctx, st, person, ingest.WAConnectOptions{
				DataDir:      *waDir,
				ChatOverride: *chat,
				After:        *after,
				Before:       *before,
			})
		}
		if err != nil {
			return err
		}
		fmt.Printf("Synced WhatsApp for %s via %s: parsed=%d indexed=%d\n", person.DisplayName, res.Source, res.ParsedCount, res.IndexedCount)
		return nil

	case "calls", "samsung":
		fs := flag.NewFlagSet("sync calls", flag.ContinueOnError)
		dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
		personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
		via := fs.String("via", "adb", "Source: adb or folder")
		folder := fs.String("folder", "", "Local folder containing Samsung call recordings")
		serial := fs.String("serial", "", "Optional ADB device serial (-s)")
		devDir := fs.String("device-dir", "", "Optional comma-separated Android directories (defaults to /sdcard/Recordings/Call,/sdcard/Call)")
		copyLocal := fs.Bool("copy", false, "Copy matching recordings into local data dir when syncing from folder")
		dryRun := fs.Bool("dry-run", false, "List matching recordings without pulling or indexing")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if strings.TrimSpace(*personQ) == "" {
			return fmt.Errorf("--person is required (aletheia never pulls unselected contacts)")
		}
		st, dataDir, err := openStore(*dir)
		if err != nil {
			return err
		}
		defer st.Close()

		person, err := st.ResolvePerson(ctx, *personQ)
		if err != nil {
			return err
		}

		opts := ingest.SamsungSyncOptions{
			ADBSerial:  *serial,
			DeviceDirs: splitCSV(*devDir),
			AudioDir:   filepath.Join(dataDir, "audio", person.Slug),
			CopyLocal:  *copyLocal,
			DryRun:     *dryRun,
			Location:   time.Local,
		}

		var res ingest.CallSyncResult
		if strings.TrimSpace(*folder) != "" || strings.EqualFold(*via, "folder") {
			if strings.TrimSpace(*folder) == "" {
				return fmt.Errorf("--folder is required when --via folder")
			}
			res, err = ingest.SyncSamsungCallsFolder(ctx, st, person, expandHome(*folder), opts)
		} else {
			res, err = ingest.SyncSamsungCallsADB(ctx, st, person, opts)
		}
		if err != nil {
			return err
		}
		fmt.Printf("Samsung calls (%s) for %s: scanned=%d matched=%d skipped_unselected=%d new=%d existing=%d\n",
			res.Source, person.DisplayName, res.ScannedFiles, res.MatchedFiles, res.SkippedOther, res.ImportedNew, res.AlreadyIndexed)
		if *dryRun && len(res.MatchedNames) > 0 {
			for _, f := range res.MatchedNames {
				fmt.Printf("  [match] %s\n", f)
			}
		}
		return nil

	default:
		return fmt.Errorf("unknown sync target %q (expected whatsapp or calls)", sub)
	}
}

// --- transcribe ---

func runTranscribe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("transcribe", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
	backend := fs.String("backend", "agent-native", "Transcription backend: agent-native, gemini, or whisper")
	model := fs.String("model", "", "Model name (Gemini model or Whisper model path/size)")
	lang := fs.String("language", "", "Optional language hint (e.g. en, ml, hi, ta, auto)")
	limit := fs.Int("limit", 0, "Max calls to transcribe (0 = all pending)")
	force := fs.Bool("force", false, "Re-transcribe calls that already have transcripts")
	if err := fs.Parse(restArgs(args)); err != nil {
		return err
	}
	if strings.TrimSpace(*personQ) == "" {
		return fmt.Errorf("--person is required")
	}

	st, _, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()

	person, err := st.ResolvePerson(ctx, *personQ)
	if err != nil {
		return err
	}
	calls, err := st.ListCalls(ctx, person.ID, 0, 0, !*force)
	if err != nil {
		return err
	}
	if len(calls) == 0 {
		fmt.Printf("No pending call recordings to transcribe for %s.\n", person.DisplayName)
		return nil
	}

	cfg := transcribe.Config{
		Backend:  *backend,
		Language: *lang,
	}
	if strings.EqualFold(*backend, "gemini") {
		cfg.GeminiModel = *model
	} else {
		cfg.WhisperModel = *model
	}

	tr, err := transcribe.New(cfg)
	if err != nil {
		return err
	}

	count := 0
	for _, c := range calls {
		if *limit > 0 && count >= *limit {
			break
		}
		res, err := tr.Transcribe(ctx, c)
		if err != nil {
			fmt.Fprintf(os.Stderr, "  [error] call #%d (%s): %v\n", c.ID, c.Filename, err)
			continue
		}
		if res.Deferred {
			fmt.Printf("  [agent-native] call_id=%d  date=%s  dur=%.0fs  path=%s\n",
				c.ID, time.Unix(c.StartedAt, 0).Format("2006-01-02 15:04"), c.DurationSec, res.AudioPath)
			count++
			continue
		}
		if _, err := st.SaveCallTranscript(ctx, c.ID, res.Backend, res.Language, res.Text, res.Summary, res.Segments); err != nil {
			fmt.Fprintf(os.Stderr, "  [save error] call #%d: %v\n", c.ID, err)
			continue
		}
		fmt.Printf("  [ok] call #%d (%s) via %s (%d chars)\n", c.ID, c.Filename, res.Backend, len(res.Text))
		count++
	}
	if tr.Name() == "agent-native" && count > 0 {
		fmt.Println("\nTip: Connect Aletheia to your multimodal MCP client (`aletheia serve`) so your agent can inspect these local .m4a files and cache them via `save_call_transcript`.")
	}
	return nil
}

// --- serve ---

func runServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, dataDir, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()

	svc := mcpserver.New(st, dataDir, version)
	return svc.RunStdio(ctx)
}

// --- stats ---

func runStats(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
	after := fs.String("after", "", "Optional start filter (YYYY-MM-DD, 30d, 24h)")
	before := fs.String("before", "", "Optional end filter (YYYY-MM-DD)")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{
		"dir": true, "person": true, "after": true, "before": true,
	})); err != nil {
		return err
	}
	target := strings.TrimSpace(*personQ)
	if target == "" && fs.NArg() > 0 {
		target = strings.TrimSpace(strings.Join(fs.Args(), " "))
	}
	if target == "" {
		return fmt.Errorf("usage: aletheia stats --person <name-or-slug> [--after ...] [--before ...] [--json]")
	}
	st, _, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()
	person, err := st.ResolvePerson(ctx, target)
	if err != nil {
		return err
	}
	now := time.Now()
	aTS, err := analytics.ParseTimeFilter(*after, now)
	if err != nil {
		return err
	}
	bTS, err := analytics.ParseTimeFilterEnd(*before, now)
	if err != nil {
		return err
	}
	stats, err := analytics.ComputePersonStats(ctx, st, person, aTS, bTS, time.Local)
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(stats, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	fmt.Printf("%s (%s)\n", person.DisplayName, person.Slug)
	fmt.Printf("  Messages : %d total (%d Me / %d Them) · %d active days\n", stats.TotalMessages, stats.MessagesFromMe, stats.MessagesFromThem, stats.ActiveDays)
	fmt.Printf("  Sessions : %d total (initiated %d Me / %d Them)\n", stats.ConversationBlocks, stats.InitiatedByMe, stats.InitiatedByThem)
	fmt.Printf("  Latency  : Me median %.1fm (p90 %.1fm) · Them median %.1fm (p90 %.1fm)\n", stats.MyReplyMedianMin, stats.MyReplyP90Min, stats.TheirReplyMedianMin, stats.TheirReplyP90Min)
	fmt.Printf("  Calls    : %d total (%d transcribed, %d pending) · %.1f min total\n", stats.TotalCalls, stats.TranscribedCalls, stats.PendingCalls, stats.TotalCallMinutes)
	return nil
}

// --- search ---

func runSearch(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
	channel := fs.String("channel", "all", "Channel filter: all, whatsapp, or call")
	after := fs.String("after", "", "Optional start filter (YYYY-MM-DD, 30d, 24h)")
	before := fs.String("before", "", "Optional end filter (YYYY-MM-DD)")
	limit := fs.Int("limit", 20, "Max results")
	matchAny := fs.Bool("any", false, "Match any term (OR) instead of all terms (AND)")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(reorderFlagsFirst(args, map[string]bool{
		"dir": true, "person": true, "channel": true, "after": true, "before": true, "limit": true,
	})); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if strings.TrimSpace(*personQ) == "" || query == "" {
		return fmt.Errorf("usage: aletheia search --person <name-or-slug> <query> [--channel all|whatsapp|call] [--json]")
	}
	st, _, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()
	person, err := st.ResolvePerson(ctx, *personQ)
	if err != nil {
		return err
	}
	now := time.Now()
	aTS, err := analytics.ParseTimeFilter(*after, now)
	if err != nil {
		return err
	}
	bTS, err := analytics.ParseTimeFilterEnd(*before, now)
	if err != nil {
		return err
	}
	hits, err := st.SearchEvidence(ctx, store.SearchOptions{
		PersonID: person.ID,
		Query:    query,
		Channel:  *channel,
		AfterTS:  aTS,
		BeforeTS: bTS,
		MatchAny: *matchAny,
		Limit:    *limit,
	})
	if err != nil {
		return err
	}
	for i := range hits {
		hits[i].Snippet = store.RedactOTP(hits[i].Snippet)
		hits[i].FullText = store.RedactOTP(hits[i].FullText)
	}
	if *asJSON {
		b, _ := json.MarshalIndent(hits, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	if len(hits) == 0 {
		fmt.Printf("No matches for %q in %s.\n", query, person.DisplayName)
		return nil
	}
	for _, h := range hits {
		ts := time.Unix(h.Timestamp, 0).Format("2006-01-02 15:04")
		fmt.Printf("[%s] %-8s %s (id:%d): %s\n", ts, h.Channel, h.Speaker, h.ItemID, h.Snippet)
	}
	return nil
}

// --- export ---

func runExport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	personQ := fs.String("person", "", "Opted-in contact name, slug, or phone (required)")
	format := fs.String("format", "md", "Output format: md or json")
	outPath := fs.String("out", "", "Optional explicit output path")
	after := fs.String("after", "", "Optional start filter (YYYY-MM-DD, 30d, 24h)")
	before := fs.String("before", "", "Optional end filter")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*personQ) == "" {
		return fmt.Errorf("--person is required")
	}
	st, dataDir, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()

	person, err := st.ResolvePerson(ctx, *personQ)
	if err != nil {
		return err
	}
	now := time.Now()
	aTS, err := analytics.ParseTimeFilter(*after, now)
	if err != nil {
		return err
	}
	bTS, err := analytics.ParseTimeFilterEnd(*before, now)
	if err != nil {
		return err
	}

	res, err := analytics.ExportReport(ctx, st, person, analytics.ExportOptions{
		Format:     *format,
		OutputDir:  filepath.Join(dataDir, "reports"),
		OutputPath: expandHome(*outPath),
		AfterTS:    aTS,
		BeforeTS:   bTS,
		Location:   time.Local,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Exported %s dossier (%d bytes): %s\n", res.Format, res.Bytes, res.Path)
	return nil
}

// --- status ---

func runStatus(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	dir := fs.String("dir", "", "Data directory (default ~/.aletheia)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	st, dataDir, err := openStore(*dir)
	if err != nil {
		return err
	}
	defer st.Close()

	people, err := st.ListPersons(ctx)
	if err != nil {
		return err
	}
	var dbSize int64
	if info, err := os.Stat(st.Path()); err == nil {
		dbSize = info.Size()
	}

	fmt.Printf("aletheia %s\n", version)
	fmt.Printf("Data directory : %s\n", dataDir)
	fmt.Printf("SQLite store   : %s (%d bytes)\n", st.Path(), dbSize)
	fmt.Printf("Opted-in people: %d\n", len(people))

	totalMsgs, totalCalls, totalTrans := 0, 0, 0
	for _, p := range people {
		totalMsgs += p.MessageCount
		totalCalls += p.CallCount
		totalTrans += p.TranscribedCalls
	}
	fmt.Printf("Indexed totals : %d WhatsApp messages · %d calls (%d transcribed)\n\n", totalMsgs, totalCalls, totalTrans)

	fmt.Println("Local Integrations:")
	for _, tool := range []string{"waconnect", "adb", "ffmpeg", "ffprobe", "whisper-cli", "whisper"} {
		if p, err := exec.LookPath(tool); err == nil {
			fmt.Printf("  [ok] %-12s %s\n", tool, p)
		} else {
			fmt.Printf("  [--] %-12s not found in PATH\n", tool)
		}
	}
	if strings.TrimSpace(os.Getenv("GEMINI_API_KEY")) != "" {
		fmt.Printf("  [ok] %-12s set\n", "GEMINI_API_KEY")
	} else {
		fmt.Printf("  [--] %-12s not set (optional; needed only for --backend gemini)\n", "GEMINI_API_KEY")
	}
	return nil
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func fallback(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func restArgs(args []string) []string { return args }

// reorderFlagsFirst moves flags ahead of positional arguments so users can write
// either `aletheia person add "Name" --role "..."` or `aletheia person add --role "..." "Name"`.
func reorderFlagsFirst(args []string, takesValue map[string]bool) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(name, "=") && takesValue[name] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func printUsage() {
	fmt.Printf(`aletheia %s - 100%% local-first MCP server & CLI for opt-in WhatsApp + Samsung call evidence

Usage:
  aletheia connect [flags]              Auto-detect and wire local AI hosts over MCP stdio
  aletheia person add <name> [flags]    Explicitly opt in a contact (privacy gate)
  aletheia person list                  List opted-in contacts and indexed counts
  aletheia person remove <person>       Purge a contact and all their indexed data
  aletheia sync whatsapp --person <p>   Sync WhatsApp via local waconnect or .zip/.txt export
  aletheia sync calls --person <p>      Selectively pull/import Samsung calls via ADB or folder
  aletheia transcribe --person <p>      Transcribe pending calls (agent-native, gemini, whisper)
  aletheia stats --person <p>           Print deterministic communication stats in terminal
  aletheia search --person <p> <query>  Search WhatsApp and call transcripts via local FTS5
  aletheia export --person <p>          Export an evidence-backed Markdown or JSON dossier
  aletheia serve                        Start the local MCP server over stdio
  aletheia status                       Show index totals and local toolchain status
  aletheia version                      Print version
`, version)
}
