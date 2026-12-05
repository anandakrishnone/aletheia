package ingest

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/anandakrishnone/aletheia/internal/store"
)

// WAConnectOptions configures selective WhatsApp export via local `waconnect` CLI.
type WAConnectOptions struct {
	Binary       string // defaults to "waconnect"
	DataDir      string // optional -dir passed to waconnect
	ChatOverride string // overrides person.WAChat if set
	After        string // optional -after passed to waconnect
	Before       string // optional -before passed to waconnect
}

// WhatsAppSyncResult summarizes a WhatsApp ingestion run.
type WhatsAppSyncResult struct {
	PersonSlug   string `json:"person_slug"`
	Source       string `json:"source"`
	ChatQuery    string `json:"chat_query,omitempty"`
	ParsedCount  int    `json:"parsed_count"`
	IndexedCount int    `json:"indexed_count"`
}

// waConnectMessage mirrors `waconnect export -format json` output fields.
type waConnectMessage struct {
	ChatJID       string `json:"chat_jid"`
	ChatName      string `json:"chat_name"`
	ID            string `json:"id"`
	SenderJID     string `json:"sender_jid"`
	SenderName    string `json:"sender_name"`
	FromMe        bool   `json:"from_me"`
	Timestamp     int64  `json:"timestamp"`
	MsgType       string `json:"msg_type"`
	Body          string `json:"body"`
	MediaCaption  string `json:"media_caption"`
	MediaFilename string `json:"media_filename"`
	Transcript    string `json:"transcript"`
	ReplyToID     string `json:"reply_to_id"`
}

// SyncWhatsAppViaWAConnect exports ONLY the opted-in person's chat via local `waconnect` CLI
// and indexes it into the local SQLite + FTS5 store.
func SyncWhatsAppViaWAConnect(ctx context.Context, st *store.Store, person store.Person, opts WAConnectOptions) (WhatsAppSyncResult, error) {
	chat := firstNonEmpty(opts.ChatOverride, person.WAChat, person.Phone, person.DisplayName)
	if chat == "" {
		return WhatsAppSyncResult{}, fmt.Errorf("person %q has no wa_chat, phone, or display_name configured", person.Slug)
	}
	bin := opts.Binary
	if strings.TrimSpace(bin) == "" {
		bin = "waconnect"
	}
	if _, err := exec.LookPath(bin); err != nil {
		return WhatsAppSyncResult{}, fmt.Errorf("waconnect binary %q not found in PATH: %w", bin, err)
	}

	tmpDir, err := os.MkdirTemp("", "aletheia-waconnect-*")
	if err != nil {
		return WhatsAppSyncResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	outFile := filepath.Join(tmpDir, "export.json")
	args := []string{"export", "-chat", chat, "-format", "json", "-out", outFile}
	if strings.TrimSpace(opts.DataDir) != "" {
		args = append(args, "-dir", opts.DataDir)
	}
	if strings.TrimSpace(opts.After) != "" {
		args = append(args, "-after", opts.After)
	}
	if strings.TrimSpace(opts.Before) != "" {
		args = append(args, "-before", opts.Before)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(string(out))
		}
		return WhatsAppSyncResult{}, fmt.Errorf("waconnect export failed: %w (%s)", err, detail)
	}

	data, err := os.ReadFile(outFile)
	if err != nil {
		return WhatsAppSyncResult{}, fmt.Errorf("read waconnect export: %w", err)
	}
	msgs, err := ParseWAConnectJSON(data, person.ID)
	if err != nil {
		return WhatsAppSyncResult{}, err
	}
	for i := range msgs {
		if !msgs[i].FromMe && strings.TrimSpace(msgs[i].SenderName) == "" {
			msgs[i].SenderName = person.DisplayName
		}
	}
	indexed, err := st.UpsertMessages(ctx, person.ID, msgs)
	if err != nil {
		return WhatsAppSyncResult{}, err
	}
	return WhatsAppSyncResult{
		PersonSlug:   person.Slug,
		Source:       "waconnect",
		ChatQuery:    chat,
		ParsedCount:  len(msgs),
		IndexedCount: indexed,
	}, nil
}

// ImportWhatsAppFile imports a standard WhatsApp `.zip` / `.txt` export or a `waconnect` `.json` / `.jsonl` export
// strictly for the specified opted-in person.
func ImportWhatsAppFile(ctx context.Context, st *store.Store, person store.Person, filePath string, loc *time.Location) (WhatsAppSyncResult, error) {
	if loc == nil {
		loc = time.Local
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	var msgs []store.Message
	var source string

	switch ext {
	case ".json", ".jsonl":
		data, err := os.ReadFile(filePath)
		if err != nil {
			return WhatsAppSyncResult{}, err
		}
		var errParse error
		msgs, errParse = ParseWAConnectJSON(data, person.ID)
		if errParse != nil {
			return WhatsAppSyncResult{}, errParse
		}
		source = "waconnect"
	case ".txt":
		data, err := os.ReadFile(filePath)
		if err != nil {
			return WhatsAppSyncResult{}, err
		}
		msgs = ParseWhatsAppTXT(string(data), person, loc)
		source = "export_txt"
	case ".zip":
		txtContent, err := extractChatTxtFromZip(filePath)
		if err != nil {
			return WhatsAppSyncResult{}, err
		}
		msgs = ParseWhatsAppTXT(txtContent, person, loc)
		source = "export_zip"
	default:
		return WhatsAppSyncResult{}, fmt.Errorf("unsupported WhatsApp export file extension %q (expected .json, .jsonl, .txt, or .zip)", ext)
	}

	for i := range msgs {
		msgs[i].Source = source
	}
	indexed, err := st.UpsertMessages(ctx, person.ID, msgs)
	if err != nil {
		return WhatsAppSyncResult{}, err
	}
	return WhatsAppSyncResult{
		PersonSlug:   person.Slug,
		Source:       source,
		ParsedCount:  len(msgs),
		IndexedCount: indexed,
	}, nil
}

// ParseWAConnectJSON parses either JSON array (`waconnect export -format json`) or JSONL output.
func ParseWAConnectJSON(data []byte, personID int64) ([]store.Message, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var raw []waConnectMessage
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return nil, fmt.Errorf("parse waconnect JSON array: %w", err)
		}
	} else {
		sc := bufio.NewScanner(bytes.NewReader(trimmed))
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var m waConnectMessage
			if err := json.Unmarshal(line, &m); err != nil {
				return nil, fmt.Errorf("parse waconnect JSONL line: %w", err)
			}
			raw = append(raw, m)
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}

	out := make([]store.Message, 0, len(raw))
	for i, rm := range raw {
		extID := strings.TrimSpace(rm.ID)
		if extID == "" {
			extID = hashExternalID(rm.Timestamp, rm.SenderName, rm.Body, i)
		}
		msgType := rm.MsgType
		if msgType == "" {
			msgType = "text"
		}
		out = append(out, store.Message{
			PersonID:      personID,
			ExternalID:    extID,
			Source:        "waconnect",
			ChatJID:       rm.ChatJID,
			SenderName:    rm.SenderName,
			FromMe:        rm.FromMe,
			Timestamp:     rm.Timestamp,
			MsgType:       msgType,
			Body:          rm.Body,
			MediaCaption:  rm.MediaCaption,
			MediaFilename: rm.MediaFilename,
			Transcript:    rm.Transcript,
			ReplyToID:     rm.ReplyToID,
		})
	}
	return out, nil
}

func extractChatTxtFromZip(zipPath string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	defer zr.Close()

	var chosen *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := strings.ToLower(filepath.Base(f.Name))
		if !strings.HasSuffix(base, ".txt") {
			continue
		}
		if base == "_chat.txt" || strings.HasPrefix(base, "whatsapp chat") {
			chosen = f
			break
		}
		if chosen == nil {
			chosen = f
		}
	}
	if chosen == nil {
		return "", fmt.Errorf("no WhatsApp .txt transcript found inside %s", zipPath)
	}
	rc, err := chosen.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	// Guard against zip bombs (cap single chat transcript at 256 MiB).
	const maxChatTxtBytes = 256 << 20
	b, err := io.ReadAll(io.LimitReader(rc, maxChatTxtBytes+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxChatTxtBytes {
		return "", fmt.Errorf("WhatsApp transcript inside %s exceeds 256 MiB safety limit", zipPath)
	}
	return string(b), nil
}

// Matches both Android ("12/05/26, 9:41 am - Name: text", "12/05/26, 9:41 p.m. - Name: text")
// and iOS ("[12/05/26, 9:41:12 AM] Name: text").
var (
	waAndroidLineRe = regexp.MustCompile(`^(\d{1,2}[/.\-]\d{1,2}[/.\-]\d{2,4}),?\s+(\d{1,2}:\d{2}(?::\d{2})?(?:\s*[aApP]\.?[mM]\.?)?)\s*[-–]\s*(.*)$`)
	waIOSLineRe     = regexp.MustCompile(`^\[(\d{1,2}[/.\-]\d{1,2}[/.\-]\d{2,4}),?\s+(\d{1,2}:\d{2}(?::\d{2})?(?:\s*[aApP]\.?[mM]\.?)?)\]\s*(.*)$`)
	waIOSAttachRe   = regexp.MustCompile(`(?i)<attached:\s*([^>]+)>`)
)

type rawTxtMsg struct {
	dateStr string
	timeStr string
	sender  string
	body    string
}

// ParseWhatsAppTXT parses standard WhatsApp mobile `.txt` exports (Android & iOS, 12h/24h, multiline).
func ParseWhatsAppTXT(content string, person store.Person, loc *time.Location) []store.Message {
	if loc == nil {
		loc = time.Local
	}
	content = strings.TrimPrefix(content, "\uFEFF")
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")

	var rawMsgs []rawTxtMsg
	for _, rawLine := range lines {
		line := cleanWhatsAppLine(rawLine)
		var m []string
		if mm := waIOSLineRe.FindStringSubmatch(line); mm != nil {
			m = mm
		} else if mm := waAndroidLineRe.FindStringSubmatch(line); mm != nil {
			m = mm
		}

		if m != nil {
			rest := m[3]
			colonIdx := strings.Index(rest, ": ")
			if colonIdx <= 0 {
				// System notice (e.g. encryption banner, missed call notice without sender prefix).
				continue
			}
			sender := strings.TrimSpace(rest[:colonIdx])
			body := strings.TrimSpace(rest[colonIdx+2:])
			rawMsgs = append(rawMsgs, rawTxtMsg{
				dateStr: m[1],
				timeStr: m[2],
				sender:  sender,
				body:    body,
			})
		} else if len(rawMsgs) > 0 && strings.TrimSpace(line) != "" {
			rawMsgs[len(rawMsgs)-1].body += "\n" + line
		}
	}

	if len(rawMsgs) == 0 {
		return nil
	}

	// Infer DD/MM vs MM/DD across the export.
	dayFirst := inferDayFirst(rawMsgs)

	// Count distinct senders so we can infer `from_me` cleanly for 1-on-1 chats when self_names is unset.
	senderSet := make(map[string]bool)
	for _, rm := range rawMsgs {
		senderSet[rm.sender] = true
	}

	dupCounter := make(map[string]int)
	out := make([]store.Message, 0, len(rawMsgs))
	for _, rm := range rawMsgs {
		ts, ok := parseWhatsAppDateTime(rm.dateStr, rm.timeStr, dayFirst, loc)
		if !ok {
			continue
		}
		fromMe := isSenderMe(rm.sender, person, len(senderSet))
		cleanBody := strings.TrimSpace(strings.ReplaceAll(rm.body, "<This message was edited>", ""))
		msgType := "text"
		mediaFilename := ""
		lowerBody := strings.ToLower(cleanBody)
		if am := waIOSAttachRe.FindStringSubmatch(cleanBody); am != nil {
			mediaFilename = strings.TrimSpace(am[1])
			ext := strings.ToLower(filepath.Ext(mediaFilename))
			switch ext {
			case ".opus", ".m4a", ".mp3", ".ogg", ".wav":
				msgType = "audio"
			case ".mp4", ".mov":
				msgType = "video"
			case ".jpg", ".jpeg", ".png", ".webp":
				msgType = "image"
			default:
				msgType = "document"
			}
		} else {
			switch {
			case strings.Contains(lowerBody, "<media omitted>") || strings.Contains(lowerBody, "image omitted"):
				msgType = "media"
			case strings.Contains(lowerBody, "audio omitted"):
				msgType = "audio"
			case strings.Contains(lowerBody, "video omitted"):
				msgType = "video"
			case strings.Contains(lowerBody, "document omitted"):
				msgType = "document"
			case strings.Contains(lowerBody, "sticker omitted"):
				msgType = "sticker"
			case lowerBody == "this message was deleted" || lowerBody == "you deleted this message":
				msgType = "deleted"
			}
		}

		sig := fmt.Sprintf("%d|%s|%s", ts.Unix(), rm.sender, cleanBody)
		occ := dupCounter[sig]
		dupCounter[sig] = occ + 1

		out = append(out, store.Message{
			PersonID:      person.ID,
			ExternalID:    hashExternalID(ts.Unix(), rm.sender, cleanBody, occ),
			Source:        "export_txt",
			SenderName:    rm.sender,
			FromMe:        fromMe,
			Timestamp:     ts.Unix(),
			MsgType:       msgType,
			Body:          cleanBody,
			MediaFilename: mediaFilename,
		})
	}
	return out
}

func cleanWhatsAppLine(line string) string {
	// Normalize narrow no-break spaces (Android 14+ / iOS before am/pm) and strip bidi/zero-width marks.
	r := strings.NewReplacer(
		"\u202f", " ",
		"\u00a0", " ",
		"\u200b", "",
		"\u200e", "",
		"\u200f", "",
		"\u202a", "",
		"\u202c", "",
		"\u2060", "",
		"\u2066", "",
		"\u2069", "",
		"\ufeff", "",
	)
	return r.Replace(line)
}

func inferDayFirst(msgs []rawTxtMsg) bool {
	for _, m := range msgs {
		parts := splitDateParts(m.dateStr)
		if len(parts) != 3 {
			continue
		}
		a, err1 := strconv.Atoi(parts[0])
		b, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil {
			continue
		}
		if a > 12 {
			return true
		}
		if b > 12 {
			return false
		}
	}
	return true // default DD/MM (global & India standard)
}

func splitDateParts(s string) []string {
	for _, sep := range []string{"/", "-", "."} {
		if strings.Contains(s, sep) {
			return strings.Split(s, sep)
		}
	}
	return nil
}

func parseWhatsAppDateTime(dateStr, timeStr string, dayFirst bool, loc *time.Location) (time.Time, bool) {
	parts := splitDateParts(dateStr)
	if len(parts) != 3 {
		return time.Time{}, false
	}
	p0, err0 := strconv.Atoi(parts[0])
	p1, err1 := strconv.Atoi(parts[1])
	yr, err2 := strconv.Atoi(parts[2])
	if err0 != nil || err1 != nil || err2 != nil {
		return time.Time{}, false
	}
	if yr < 100 {
		yr += 2000
	}
	day, month := p0, p1
	if !dayFirst {
		month, day = p0, p1
	}
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}

	tsClean := strings.ToUpper(strings.TrimSpace(timeStr))
	tsClean = strings.ReplaceAll(tsClean, ".", "")
	tsClean = strings.Join(strings.Fields(tsClean), " ")
	isAM := strings.HasSuffix(tsClean, "AM")
	isPM := strings.HasSuffix(tsClean, "PM")
	if isAM || isPM {
		tsClean = strings.TrimSpace(tsClean[:len(tsClean)-2])
	}

	tParts := strings.Split(tsClean, ":")
	if len(tParts) < 2 || len(tParts) > 3 {
		return time.Time{}, false
	}
	hour, errH := strconv.Atoi(tParts[0])
	min, errM := strconv.Atoi(tParts[1])
	sec := 0
	if len(tParts) == 3 {
		sec, _ = strconv.Atoi(tParts[2])
	}
	if errH != nil || errM != nil {
		return time.Time{}, false
	}
	if isAM && hour == 12 {
		hour = 0
	} else if isPM && hour < 12 {
		hour += 12
	}
	return time.Date(yr, time.Month(month), day, hour, min, sec, 0, loc), true
}

func isSenderMe(sender string, person store.Person, distinctSenders int) bool {
	s := strings.TrimSpace(sender)
	if strings.EqualFold(s, "me") || strings.EqualFold(s, "you") {
		return true
	}
	for _, selfName := range person.SelfNames {
		if strings.EqualFold(s, strings.TrimSpace(selfName)) {
			return true
		}
	}
	// If this is a 1-on-1 chat and the sender clearly does NOT match the opted-in person, treat as Me.
	if distinctSenders == 2 && !MatchesPerson(person, s) {
		return true
	}
	return false
}

func hashExternalID(ts int64, sender, body string, occ int) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s|%d", ts, sender, body, occ)))
	return "txt_" + hex.EncodeToString(h[:12])
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
