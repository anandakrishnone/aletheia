package ingest

import (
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

// DefaultSamsungCallDirs are the standard One UI and legacy Samsung call recording directories on Android.
var DefaultSamsungCallDirs = []string{
	"/sdcard/Recordings/Call",
	"/sdcard/Call",
}

// ParsedSamsungCall represents metadata extracted from a Samsung call recording filename.
type ParsedSamsungCall struct {
	Filename     string
	ContactLabel string
	StartedAt    time.Time
	Extension    string
	PatternKind  string // "modern" or "legacy"
}

var (
	samsungAudioExts = map[string]bool{
		".m4a": true, ".amr": true, ".3ga": true, ".mp3": true, ".wav": true, ".ogg": true, ".aac": true,
	}
	// Matches `<prefix><contact>_<YYMMDD or YYYYMMDD>_<HHMMSS>` with optional duplicate suffix like ` (1)`.
	samsungDateSuffixRe = regexp.MustCompile(`^(.*?)_(\d{6}|\d{8})_(\d{6})(?:\s*\(\d+\))?$`)
)

// ParseSamsungCallFilename parses Samsung's fixed recording naming conventions:
//   - `Call recording <Contact>_<YYMMDD>_<HHMMSS>.m4a`
//   - `Call_<Contact>_<YYMMDD>_<HHMMSS>.m4a`
func ParseSamsungCallFilename(filename string, loc *time.Location) (ParsedSamsungCall, bool) {
	if loc == nil {
		loc = time.Local
	}
	base := filepath.Base(strings.TrimSpace(filename))
	ext := strings.ToLower(filepath.Ext(base))
	if !samsungAudioExts[ext] {
		return ParsedSamsungCall{}, false
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))

	var kind, remainder string
	switch {
	case len(stem) > len("Call recording ") && strings.EqualFold(stem[:len("Call recording ")], "Call recording "):
		kind = "modern"
		remainder = stem[len("Call recording "):]
	case len(stem) > len("Call_") && strings.EqualFold(stem[:len("Call_")], "Call_"):
		kind = "legacy"
		remainder = stem[len("Call_"):]
	default:
		return ParsedSamsungCall{}, false
	}

	m := samsungDateSuffixRe.FindStringSubmatch(remainder)
	if m == nil {
		return ParsedSamsungCall{}, false
	}
	contact := strings.TrimSpace(m[1])
	datePart := m[2]
	timePart := m[3]
	if contact == "" {
		return ParsedSamsungCall{}, false
	}

	var year, month, day int
	if len(datePart) == 6 {
		yy, _ := strconv.Atoi(datePart[0:2])
		year = 2000 + yy
		month, _ = strconv.Atoi(datePart[2:4])
		day, _ = strconv.Atoi(datePart[4:6])
	} else {
		year, _ = strconv.Atoi(datePart[0:4])
		month, _ = strconv.Atoi(datePart[4:6])
		day, _ = strconv.Atoi(datePart[6:8])
	}
	hour, _ := strconv.Atoi(timePart[0:2])
	min, _ := strconv.Atoi(timePart[2:4])
	sec, _ := strconv.Atoi(timePart[4:6])

	if month < 1 || month > 12 || day < 1 || day > 31 || hour > 23 || min > 59 || sec > 59 {
		return ParsedSamsungCall{}, false
	}
	started := time.Date(year, time.Month(month), day, hour, min, sec, 0, loc)
	return ParsedSamsungCall{
		Filename:     base,
		ContactLabel: contact,
		StartedAt:    started,
		Extension:    ext,
		PatternKind:  kind,
	}, true
}

// MatchesPerson enforces opt-in contact privacy: returns true ONLY when the Samsung recording's
// contact label matches the explicitly opted-in Person's match patterns, display name, WhatsApp chat, or phone.
func MatchesPerson(p store.Person, contactLabel string) bool {
	label := strings.TrimSpace(contactLabel)
	if label == "" {
		return false
	}
	labelNorm := normalizeMatch(label)
	labelDigits := store.DigitsOnly(label)

	// 1. Phone digits suffix match (>= 7 digits).
	if len(labelDigits) >= 7 {
		candidates := append([]string{p.Phone, p.WAChat}, p.CallMatchPatterns...)
		for _, cand := range candidates {
			cd := store.DigitsOnly(cand)
			if len(cd) >= 7 && (strings.HasSuffix(cd, labelDigits) || strings.HasSuffix(labelDigits, cd)) {
				return true
			}
		}
	}

	// 2. Pattern / name match.
	patterns := make([]string, 0, len(p.CallMatchPatterns)+2)
	patterns = append(patterns, p.CallMatchPatterns...)
	if p.DisplayName != "" {
		patterns = append(patterns, p.DisplayName)
	}
	if p.WAChat != "" && !strings.Contains(p.WAChat, "@") {
		patterns = append(patterns, p.WAChat)
	}

	for _, pat := range patterns {
		pn := normalizeMatch(pat)
		if pn == "" {
			continue
		}
		if labelNorm == pn {
			return true
		}
		// Match whole-word / boundary substring so short names don't falsely match unrelated words.
		if len(pn) >= 3 && containsWordBoundary(labelNorm, pn) {
			return true
		}
	}
	return false
}

func normalizeMatch(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func containsWordBoundary(haystack, needle string) bool {
	if haystack == needle {
		return true
	}
	paddedHay := " " + haystack + " "
	paddedNeedle := " " + needle + " "
	return strings.Contains(paddedHay, paddedNeedle)
}

// SamsungSyncOptions configures selective Samsung call recording sync via ADB or local folder.
type SamsungSyncOptions struct {
	ADBBinary     string
	ADBSerial     string
	FFProbeBinary string
	DeviceDirs    []string // defaults to DefaultSamsungCallDirs
	AudioDir      string   // destination directory for pulled recordings (<dataDir>/audio/<slug>)
	CopyLocal     bool     // for folder import: copy audio into AudioDir instead of referencing in place
	DryRun        bool     // list matching files without pulling or writing to SQLite
	Location      *time.Location
}

// CallSyncResult reports selective call recording ingestion results.
type CallSyncResult struct {
	PersonSlug     string   `json:"person_slug"`
	Source         string   `json:"source"`
	ScannedFiles   int      `json:"scanned_files"`
	MatchedFiles   int      `json:"matched_files"`
	SkippedOther   int      `json:"skipped_unselected"`
	ImportedNew    int      `json:"imported_new"`
	AlreadyIndexed int      `json:"already_indexed"`
	MatchedNames   []string `json:"matched_filenames,omitempty"`
}

// SyncSamsungCallsADB lists Samsung call recordings over ADB and pulls ONLY files matching the opted-in person.
func SyncSamsungCallsADB(ctx context.Context, st *store.Store, person store.Person, opts SamsungSyncOptions) (CallSyncResult, error) {
	adbBin := firstNonEmpty(opts.ADBBinary, "adb")
	if _, err := exec.LookPath(adbBin); err != nil {
		return CallSyncResult{}, fmt.Errorf("adb binary %q not found in PATH: %w", adbBin, err)
	}
	dirs := opts.DeviceDirs
	if len(dirs) == 0 {
		dirs = DefaultSamsungCallDirs
	}
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	if !opts.DryRun {
		if strings.TrimSpace(opts.AudioDir) == "" {
			return CallSyncResult{}, fmt.Errorf("AudioDir is required for ADB pull")
		}
		if err := os.MkdirAll(opts.AudioDir, 0o700); err != nil {
			return CallSyncResult{}, fmt.Errorf("create audio dir: %w", err)
		}
	}

	res := CallSyncResult{PersonSlug: person.Slug, Source: "samsung_adb"}
	foundAnyDir := false
	seenFiles := make(map[string]bool)

	for _, devDir := range dirs {
		devDir = strings.TrimRight(devDir, "/")
		files, ok, err := adbListDir(ctx, adbBin, opts.ADBSerial, devDir)
		if err != nil {
			return res, err
		}
		if !ok {
			continue
		}
		foundAnyDir = true

		for _, fname := range files {
			parsed, valid := ParseSamsungCallFilename(fname, loc)
			if !valid {
				continue
			}
			if seenFiles[parsed.Filename] {
				continue
			}
			seenFiles[parsed.Filename] = true
			res.ScannedFiles++
			if !MatchesPerson(person, parsed.ContactLabel) {
				res.SkippedOther++
				continue
			}
			res.MatchedFiles++
			res.MatchedNames = append(res.MatchedNames, parsed.Filename)
			if opts.DryRun {
				continue
			}

			devPath := devDir + "/" + parsed.Filename
			localPath := filepath.Join(opts.AudioDir, parsed.Filename)

			// Skip re-pull if already indexed and file exists locally.
			if existing, err := st.GetCallByUID(ctx, person.ID, parsed.Filename); err == nil && existing.LocalPath != "" {
				if _, statErr := os.Stat(existing.LocalPath); statErr == nil {
					res.AlreadyIndexed++
					continue
				}
			}

			if err := adbPullFile(ctx, adbBin, opts.ADBSerial, devPath, localPath); err != nil {
				return res, fmt.Errorf("adb pull %s: %w", devPath, err)
			}
			_ = os.Chmod(localPath, 0o600)

			callRec := buildCallRecord(ctx, person.ID, "samsung_adb", devPath, localPath, parsed, opts.FFProbeBinary)
			_, inserted, err := st.UpsertCall(ctx, callRec)
			if err != nil {
				return res, err
			}
			if inserted {
				res.ImportedNew++
			} else {
				res.AlreadyIndexed++
			}
		}
	}

	if !foundAnyDir {
		return res, fmt.Errorf("no Samsung call recording directory found on connected ADB device (checked %s)", strings.Join(dirs, ", "))
	}
	return res, nil
}

// SyncSamsungCallsFolder scans a local folder and indexes ONLY Samsung recordings matching the opted-in person.
func SyncSamsungCallsFolder(ctx context.Context, st *store.Store, person store.Person, folderPath string, opts SamsungSyncOptions) (CallSyncResult, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	entries, err := os.ReadDir(folderPath)
	if err != nil {
		return CallSyncResult{}, fmt.Errorf("read folder %s: %w", folderPath, err)
	}
	if opts.CopyLocal && !opts.DryRun {
		if strings.TrimSpace(opts.AudioDir) == "" {
			return CallSyncResult{}, fmt.Errorf("AudioDir required when CopyLocal is true")
		}
		if err := os.MkdirAll(opts.AudioDir, 0o700); err != nil {
			return CallSyncResult{}, err
		}
	}

	res := CallSyncResult{PersonSlug: person.Slug, Source: "samsung_folder"}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		parsed, valid := ParseSamsungCallFilename(entry.Name(), loc)
		if !valid {
			continue
		}
		res.ScannedFiles++
		if !MatchesPerson(person, parsed.ContactLabel) {
			res.SkippedOther++
			continue
		}
		res.MatchedFiles++
		res.MatchedNames = append(res.MatchedNames, parsed.Filename)
		if opts.DryRun {
			continue
		}

		srcPath, err := filepath.Abs(filepath.Join(folderPath, entry.Name()))
		if err != nil {
			srcPath = filepath.Join(folderPath, entry.Name())
		}
		localPath := srcPath
		if opts.CopyLocal {
			dst := filepath.Join(opts.AudioDir, parsed.Filename)
			if err := copyFile(srcPath, dst); err != nil {
				return res, fmt.Errorf("copy %s: %w", srcPath, err)
			}
			localPath = dst
		}

		callRec := buildCallRecord(ctx, person.ID, "samsung_folder", "", localPath, parsed, opts.FFProbeBinary)
		_, inserted, err := st.UpsertCall(ctx, callRec)
		if err != nil {
			return res, err
		}
		if inserted {
			res.ImportedNew++
		} else {
			res.AlreadyIndexed++
		}
	}
	return res, nil
}

func buildCallRecord(ctx context.Context, personID int64, source, devicePath, localPath string, parsed ParsedSamsungCall, ffprobeBin string) store.Call {
	var fileSize int64
	if st, err := os.Stat(localPath); err == nil {
		fileSize = st.Size()
	}
	sum, _ := fileSHA256(localPath)
	dur, codec := ProbeAudio(ctx, ffprobeBin, localPath)

	return store.Call{
		PersonID:         personID,
		CallUID:          parsed.Filename,
		Source:           source,
		DevicePath:       devicePath,
		LocalPath:        localPath,
		Filename:         parsed.Filename,
		ContactLabel:     parsed.ContactLabel,
		StartedAt:        parsed.StartedAt.Unix(),
		DurationSec:      dur,
		FileSize:         fileSize,
		Codec:            codec,
		SHA256:           sum,
		TranscriptStatus: "pending",
	}
}

// ProbeAudio inspects duration (seconds) and codec via `ffprobe` if installed.
func ProbeAudio(ctx context.Context, ffprobeBin, filePath string) (durationSec float64, codec string) {
	bin := firstNonEmpty(ffprobeBin, "ffprobe")
	if _, err := exec.LookPath(bin); err != nil {
		return 0, ""
	}
	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(pCtx, bin, "-v", "quiet", "-print_format", "json", "-show_format", "-show_streams", filePath)
	out, err := cmd.Output()
	if err != nil {
		return 0, ""
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Duration  string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return 0, ""
	}
	if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && d > 0 {
		durationSec = d
	}
	for _, st := range parsed.Streams {
		if st.CodecType == "audio" {
			codec = st.CodecName
			if durationSec == 0 {
				if d, err := strconv.ParseFloat(st.Duration, 64); err == nil && d > 0 {
					durationSec = d
				}
			}
			break
		}
	}
	return durationSec, codec
}

func adbArgs(serial string, rest ...string) []string {
	if strings.TrimSpace(serial) != "" {
		return append([]string{"-s", serial}, rest...)
	}
	return rest
}

func adbListDir(ctx context.Context, adbBin, serial, devDir string) ([]string, bool, error) {
	// Use sh -c with single-quoted path to handle spaces safely.
	quoted := "'" + strings.ReplaceAll(devDir, "'", "'\\''") + "'"
	script := fmt.Sprintf("if [ -d %s ]; then ls -1 %s; else echo __ALETHEIA_MISSING_DIR__; fi", quoted, quoted)
	cmd := exec.CommandContext(ctx, adbBin, adbArgs(serial, "shell", script)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		errTxt := strings.TrimSpace(stderr.String())
		if strings.Contains(errTxt, "more than one device") {
			return nil, false, fmt.Errorf("multiple ADB devices connected; specify one with --serial <id> (run `adb devices` to list)")
		}
		if strings.Contains(errTxt, "no devices") || strings.Contains(errTxt, "unauthorized") || strings.Contains(errTxt, "offline") {
			return nil, false, fmt.Errorf("adb device unavailable: %s", errTxt)
		}
		return nil, false, fmt.Errorf("adb list %s: %w (%s)", devDir, err, errTxt)
	}
	txt := strings.ReplaceAll(string(out), "\r\n", "\n")
	if strings.TrimSpace(txt) == "__ALETHEIA_MISSING_DIR__" {
		return nil, false, nil
	}
	var files []string
	for _, line := range strings.Split(txt, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line != "__ALETHEIA_MISSING_DIR__" {
			files = append(files, line)
		}
	}
	return files, true, nil
}

func adbPullFile(ctx context.Context, adbBin, serial, devicePath, localPath string) error {
	cmd := exec.CommandContext(ctx, adbBin, adbArgs(serial, "pull", devicePath, localPath)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if dstInfo, err := os.Stat(dst); err == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".aletheia-audio-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
