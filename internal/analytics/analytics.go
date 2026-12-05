package analytics

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anandakrishnone/aletheia/internal/store"
)

// PersonStats holds deterministic communication analytics for one opted-in person.
type PersonStats struct {
	Person              store.Person   `json:"person"`
	WindowAfter         string         `json:"window_after,omitempty"`
	WindowBefore        string         `json:"window_before,omitempty"`
	FirstInteractionAt  string         `json:"first_interaction_at,omitempty"`
	LastInteractionAt   string         `json:"last_interaction_at,omitempty"`
	ActiveDays          int            `json:"active_days"`
	TotalMessages       int            `json:"total_messages"`
	MessagesFromMe      int            `json:"messages_from_me"`
	MessagesFromThem    int            `json:"messages_from_them"`
	AvgCharsMe          float64        `json:"avg_chars_me"`
	AvgCharsThem        float64        `json:"avg_chars_them"`
	MediaMessages       int            `json:"media_messages"`
	ConversationBlocks  int            `json:"conversation_sessions"`
	InitiatedByMe       int            `json:"initiated_by_me"`
	InitiatedByThem     int            `json:"initiated_by_them"`
	MyReplyMedianMin    float64        `json:"my_reply_median_min"`
	MyReplyP90Min       float64        `json:"my_reply_p90_min"`
	TheirReplyMedianMin float64        `json:"their_reply_median_min"`
	TheirReplyP90Min    float64        `json:"their_reply_p90_min"`
	LongestSilenceHours float64        `json:"longest_silence_hours"`
	TotalCalls          int            `json:"total_calls"`
	TranscribedCalls    int            `json:"transcribed_calls"`
	PendingCalls        int            `json:"pending_calls"`
	TotalCallMinutes    float64        `json:"total_call_minutes"`
	AvgCallMinutes      float64        `json:"avg_call_minutes"`
	LongestCallMinutes  float64        `json:"longest_call_minutes"`
	PeakTextHour        int            `json:"peak_text_hour"`
	PeakCallHour        int            `json:"peak_call_hour"`
	HourlyMessages      map[string]int `json:"hourly_messages"`
	WeekdayMessages     map[string]int `json:"weekday_messages"`
	TopKeywords         []TermFreq     `json:"top_keywords,omitempty"`
}

type TermFreq struct {
	Term  string `json:"term"`
	Count int    `json:"count"`
}

// ComputePersonStats calculates deterministic communication statistics across WhatsApp + Samsung Calls.
func ComputePersonStats(ctx context.Context, st *store.Store, person store.Person, afterTS, beforeTS int64, loc *time.Location) (PersonStats, error) {
	if loc == nil {
		loc = time.Local
	}
	msgs, calls, err := st.ListStatsInputs(ctx, person.ID, afterTS, beforeTS)
	if err != nil {
		return PersonStats{}, err
	}

	ps := PersonStats{
		Person:          person,
		HourlyMessages:  make(map[string]int),
		WeekdayMessages: make(map[string]int),
		PeakTextHour:    -1,
		PeakCallHour:    -1,
	}
	if afterTS > 0 {
		ps.WindowAfter = time.Unix(afterTS, 0).In(loc).Format(time.RFC3339)
	}
	if beforeTS > 0 {
		ps.WindowBefore = time.Unix(beforeTS, 0).In(loc).Format(time.RFC3339)
	}

	activeDays := make(map[int]struct{}, 64)
	termCounts := make(map[string]int, 128)
	var firstTS, lastTS int64
	trackTS := func(ts int64, t time.Time) {
		if ts <= 0 {
			return
		}
		if firstTS == 0 || ts < firstTS {
			firstTS = ts
		}
		if ts > lastTS {
			lastTS = ts
		}
		y, mo, d := t.Date()
		activeDays[y*10000+int(mo)*100+d] = struct{}{}
	}

	var charsMe, charsThem int
	var myRepliesMin, theirRepliesMin []float64
	var maxGapSec int64
	var hourCounts [24]int
	var weekdayCounts [7]int

	const sessionGapSec = 4 * 3600
	const replyCapSec = 24 * 3600

	for i, m := range msgs {
		t := time.Unix(m.Timestamp, 0).In(loc)
		trackTS(m.Timestamp, t)
		ps.TotalMessages++
		text := statsRowText(m)
		runeLen := utf8.RuneCountInString(text)
		if m.FromMe {
			ps.MessagesFromMe++
			charsMe += runeLen
		} else {
			ps.MessagesFromThem++
			charsThem += runeLen
		}
		if m.MsgType != "" && m.MsgType != "text" {
			ps.MediaMessages++
		}
		hourCounts[t.Hour()]++
		weekdayCounts[t.Weekday()]++
		countTerms(termCounts, text)

		if i == 0 {
			ps.ConversationBlocks++
			if m.FromMe {
				ps.InitiatedByMe++
			} else {
				ps.InitiatedByThem++
			}
			continue
		}
		prev := msgs[i-1]
		gap := m.Timestamp - prev.Timestamp
		if gap > maxGapSec {
			maxGapSec = gap
		}
		if gap >= sessionGapSec {
			ps.ConversationBlocks++
			if m.FromMe {
				ps.InitiatedByMe++
			} else {
				ps.InitiatedByThem++
			}
		} else if prev.FromMe != m.FromMe && gap >= 0 && gap <= replyCapSec {
			mins := float64(gap) / 60.0
			if m.FromMe {
				myRepliesMin = append(myRepliesMin, mins)
			} else {
				theirRepliesMin = append(theirRepliesMin, mins)
			}
		}
	}

	for h, cnt := range hourCounts {
		if cnt > 0 {
			ps.HourlyMessages[hourKeys[h]] = cnt
		}
	}
	for wd, cnt := range weekdayCounts {
		if cnt > 0 {
			ps.WeekdayMessages[weekdayKeys[wd]] = cnt
		}
	}

	if ps.MessagesFromMe > 0 {
		ps.AvgCharsMe = round2(float64(charsMe) / float64(ps.MessagesFromMe))
	}
	if ps.MessagesFromThem > 0 {
		ps.AvgCharsThem = round2(float64(charsThem) / float64(ps.MessagesFromThem))
	}
	ps.MyReplyMedianMin = round2(percentile(myRepliesMin, 50))
	ps.MyReplyP90Min = round2(percentile(myRepliesMin, 90))
	ps.TheirReplyMedianMin = round2(percentile(theirRepliesMin, 50))
	ps.TheirReplyP90Min = round2(percentile(theirRepliesMin, 90))
	ps.LongestSilenceHours = round2(float64(maxGapSec) / 3600.0)
	ps.PeakTextHour = argMax(hourCounts[:])

	// Call stats
	var callHours [24]int
	var totalCallSec, maxCallSec float64
	for _, c := range calls {
		if c.StartedAt > 0 {
			ct := time.Unix(c.StartedAt, 0).In(loc)
			trackTS(c.StartedAt, ct)
			callHours[ct.Hour()]++
		}
		ps.TotalCalls++
		if c.TranscriptStatus == "transcribed" {
			ps.TranscribedCalls++
			countTerms(termCounts, c.TranscriptText)
		} else {
			ps.PendingCalls++
		}
		totalCallSec += c.DurationSec
		if c.DurationSec > maxCallSec {
			maxCallSec = c.DurationSec
		}
	}
	ps.TotalCallMinutes = round2(totalCallSec / 60.0)
	if ps.TotalCalls > 0 {
		ps.AvgCallMinutes = round2((totalCallSec / float64(ps.TotalCalls)) / 60.0)
	}
	ps.LongestCallMinutes = round2(maxCallSec / 60.0)
	ps.PeakCallHour = argMax(callHours[:])

	ps.ActiveDays = len(activeDays)
	if firstTS > 0 {
		ps.FirstInteractionAt = time.Unix(firstTS, 0).In(loc).Format(time.RFC3339)
	}
	if lastTS > 0 {
		ps.LastInteractionAt = time.Unix(lastTS, 0).In(loc).Format(time.RFC3339)
	}
	ps.TopKeywords = topTerms(termCounts, 15)
	return ps, nil
}

// TimelineItem represents either a WhatsApp message or a Samsung call recording in a unified timeline.
type TimelineItem struct {
	Channel          string  `json:"channel"` // "whatsapp" or "call"
	ItemID           int64   `json:"item_id"`
	Timestamp        int64   `json:"timestamp"`
	Time             string  `json:"time"`
	Speaker          string  `json:"speaker"`
	FromMe           bool    `json:"from_me,omitempty"`
	Text             string  `json:"text,omitempty"`
	MsgType          string  `json:"msg_type,omitempty"`
	DurationSec      float64 `json:"duration_sec,omitempty"`
	TranscriptStatus string  `json:"transcript_status,omitempty"`
	Summary          string  `json:"summary,omitempty"`
	Filename         string  `json:"filename,omitempty"`
	AudioPath        string  `json:"audio_path,omitempty"`
}

// TimelineOptions configures BuildTimeline.
type TimelineOptions struct {
	Channel     string // "all", "whatsapp", "call"
	AfterTS     int64
	BeforeTS    int64
	Limit       int
	Offset      int
	NewestFirst bool
	Location    *time.Location
}

// TimelineResult holds a slice of unified chronological events and totals.
type TimelineResult struct {
	Person       store.Person   `json:"person"`
	TotalMatched int            `json:"total_matched"`
	Items        []TimelineItem `json:"items"`
}

// BuildTimeline interleaves WhatsApp messages and Samsung calls chronologically in O(limit+offset)
// by querying bounded slices from SQLite and formatting/redacting only the final returned window.
func BuildTimeline(ctx context.Context, st *store.Store, person store.Person, opts TimelineOptions) (TimelineResult, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	ch := strings.ToLower(strings.TrimSpace(opts.Channel))
	if ch == "" {
		ch = "all"
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 80
	}
	need := offset + limit

	total := 0
	type rawEvent struct {
		channel string
		ts      int64
		id      int64
		msg     store.Message
		call    store.Call
	}
	var merged []rawEvent

	if ch == "all" || ch == "whatsapp" {
		mc, err := st.CountMessagesWindow(ctx, person.ID, opts.AfterTS, opts.BeforeTS)
		if err != nil {
			return TimelineResult{}, err
		}
		total += mc
		msgs, err := st.ListMessagesOrdered(ctx, person.ID, opts.AfterTS, opts.BeforeTS, need, opts.NewestFirst)
		if err != nil {
			return TimelineResult{}, err
		}
		for _, m := range msgs {
			merged = append(merged, rawEvent{channel: "whatsapp", ts: m.Timestamp, id: m.ID, msg: m})
		}
	}
	if ch == "all" || ch == "call" {
		cc, err := st.CountCalls(ctx, person.ID, opts.AfterTS, opts.BeforeTS)
		if err != nil {
			return TimelineResult{}, err
		}
		total += cc
		calls, err := st.ListCallsOrdered(ctx, person.ID, opts.AfterTS, opts.BeforeTS, need, opts.NewestFirst)
		if err != nil {
			return TimelineResult{}, err
		}
		for _, c := range calls {
			merged = append(merged, rawEvent{channel: "call", ts: c.StartedAt, id: c.ID, call: c})
		}
	}

	sort.SliceStable(merged, func(i, j int) bool {
		if opts.NewestFirst {
			if merged[i].ts != merged[j].ts {
				return merged[i].ts > merged[j].ts
			}
			return merged[i].id > merged[j].id
		}
		if merged[i].ts != merged[j].ts {
			return merged[i].ts < merged[j].ts
		}
		return merged[i].id < merged[j].id
	})

	if offset >= len(merged) {
		return TimelineResult{Person: person, TotalMatched: total}, nil
	}
	end := offset + limit
	if end > len(merged) {
		end = len(merged)
	}
	window := merged[offset:end]

	items := make([]TimelineItem, 0, len(window))
	for _, ev := range window {
		if ev.channel == "whatsapp" {
			m := ev.msg
			speaker := m.SenderName
			if m.FromMe {
				speaker = "Me"
			} else if speaker == "" {
				speaker = person.DisplayName
			}
			items = append(items, TimelineItem{
				Channel:   "whatsapp",
				ItemID:    m.ID,
				Timestamp: m.Timestamp,
				Time:      time.Unix(m.Timestamp, 0).In(loc).Format("2006-01-02 15:04:05"),
				Speaker:   speaker,
				FromMe:    m.FromMe,
				Text:      store.RedactOTP(m.EffectiveText()),
				MsgType:   m.MsgType,
			})
		} else {
			c := ev.call
			items = append(items, TimelineItem{
				Channel:          "call",
				ItemID:           c.ID,
				Timestamp:        c.StartedAt,
				Time:             time.Unix(c.StartedAt, 0).In(loc).Format("2006-01-02 15:04:05"),
				Speaker:          c.ContactLabel,
				Text:             store.RedactOTP(c.TranscriptText),
				Summary:          store.RedactOTP(c.TranscriptSummary),
				DurationSec:      round2(c.DurationSec),
				TranscriptStatus: c.TranscriptStatus,
				Filename:         c.Filename,
				AudioPath:        c.LocalPath,
			})
		}
	}

	return TimelineResult{
		Person:       person,
		TotalMatched: total,
		Items:        items,
	}, nil
}

func statsRowText(r store.MsgStatsRow) string {
	b := strings.TrimSpace(r.Body)
	c := strings.TrimSpace(r.MediaCaption)
	tr := strings.TrimSpace(r.Transcript)
	if c == "" && tr == "" {
		if b != "" {
			return b
		}
		if r.MsgType != "" && r.MsgType != "text" {
			return r.MsgType
		}
		return ""
	}
	var parts []string
	if b != "" {
		parts = append(parts, b)
	}
	if c != "" && c != b {
		parts = append(parts, c)
	}
	if tr != "" {
		parts = append(parts, tr)
	}
	return strings.Join(parts, " ")
}

// CallTextWindow pairs a Samsung call recording with surrounding WhatsApp messages
// before and after the call to highlight verbal-vs-written alignment or divergence.
type CallTextWindow struct {
	CallID           int64          `json:"call_id"`
	Filename         string         `json:"filename"`
	StartedAt        string         `json:"started_at"`
	DurationSec      float64        `json:"duration_sec"`
	TranscriptStatus string         `json:"transcript_status"`
	TranscriptText   string         `json:"transcript_text,omitempty"`
	Summary          string         `json:"summary,omitempty"`
	AudioPath        string         `json:"audio_path,omitempty"`
	TextsBefore      []TimelineItem `json:"texts_before"`
	TextsAfter       []TimelineItem `json:"texts_after"`
}

// CallVsTextDiffResult holds structured cross-channel comparison evidence.
type CallVsTextDiffResult struct {
	Person           store.Person      `json:"person"`
	Topic            string            `json:"topic,omitempty"`
	WindowHours      int               `json:"window_hours"`
	TotalCalls       int               `json:"total_calls"`
	TranscribedCalls int               `json:"transcribed_calls"`
	PendingCalls     int               `json:"pending_calls"`
	TotalMessages    int               `json:"total_messages"`
	PeakTextHour     int               `json:"peak_text_hour"`
	PeakCallHour     int               `json:"peak_call_hour"`
	Windows          []CallTextWindow  `json:"call_windows"`
	TopicCallHits    []store.SearchHit `json:"topic_call_hits,omitempty"`
	TopicTextHits    []store.SearchHit `json:"topic_whatsapp_hits,omitempty"`
	PendingAudio     []PendingCallInfo `json:"pending_audio,omitempty"`
}

type PendingCallInfo struct {
	CallID      int64   `json:"call_id"`
	Filename    string  `json:"filename"`
	StartedAt   string  `json:"started_at"`
	DurationSec float64 `json:"duration_sec"`
	AudioPath   string  `json:"audio_path"`
}

// DiffOptions configures BuildCallVsTextDiff.
type DiffOptions struct {
	Topic       string
	WindowHours int
	AfterTS     int64
	BeforeTS    int64
	LimitCalls  int
	Location    *time.Location
}

// BuildCallVsTextDiff compares verbal call recordings against surrounding WhatsApp texts
// and (if topic is given) contrasts FTS5 matches side-by-side across both channels.
func BuildCallVsTextDiff(ctx context.Context, st *store.Store, person store.Person, opts DiffOptions) (CallVsTextDiffResult, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	winHours := opts.WindowHours
	if winHours <= 0 {
		winHours = 24
	}
	limitCalls := opts.LimitCalls
	if limitCalls <= 0 {
		limitCalls = 15
	}

	stats, err := ComputePersonStats(ctx, st, person, opts.AfterTS, opts.BeforeTS, loc)
	if err != nil {
		return CallVsTextDiffResult{}, err
	}
	calls, err := st.ListCalls(ctx, person.ID, opts.AfterTS, opts.BeforeTS, false)
	if err != nil {
		return CallVsTextDiffResult{}, err
	}

	res := CallVsTextDiffResult{
		Person:           person,
		Topic:            strings.TrimSpace(opts.Topic),
		WindowHours:      winHours,
		TotalCalls:       len(calls),
		TranscribedCalls: stats.TranscribedCalls,
		PendingCalls:     stats.PendingCalls,
		TotalMessages:    stats.TotalMessages,
		PeakTextHour:     stats.PeakTextHour,
		PeakCallHour:     stats.PeakCallHour,
	}

	// Track untranscribed audio so agent-native workflows can transcribe missing recordings.
	for _, c := range calls {
		if c.TranscriptStatus != "transcribed" {
			res.PendingAudio = append(res.PendingAudio, PendingCallInfo{
				CallID:      c.ID,
				Filename:    c.Filename,
				StartedAt:   time.Unix(c.StartedAt, 0).In(loc).Format("2006-01-02 15:04:05"),
				DurationSec: round2(c.DurationSec),
				AudioPath:   c.LocalPath,
			})
		}
	}

	// If topic is specified, run side-by-side FTS5 retrieval across calls vs WhatsApp.
	topicCallIDs := make(map[int64]bool)
	if res.Topic != "" {
		callHits, err := st.SearchEvidence(ctx, store.SearchOptions{
			PersonID: person.ID,
			Query:    res.Topic,
			Channel:  "call",
			AfterTS:  opts.AfterTS,
			BeforeTS: opts.BeforeTS,
			MatchAny: true,
			Limit:    25,
		})
		if err != nil {
			return CallVsTextDiffResult{}, err
		}
		textHits, err := st.SearchEvidence(ctx, store.SearchOptions{
			PersonID: person.ID,
			Query:    res.Topic,
			Channel:  "whatsapp",
			AfterTS:  opts.AfterTS,
			BeforeTS: opts.BeforeTS,
			MatchAny: true,
			Limit:    25,
		})
		if err != nil {
			return CallVsTextDiffResult{}, err
		}
		for i := range callHits {
			callHits[i].Snippet = store.RedactOTP(callHits[i].Snippet)
			callHits[i].FullText = store.RedactOTP(callHits[i].FullText)
		}
		for i := range textHits {
			textHits[i].Snippet = store.RedactOTP(textHits[i].Snippet)
			textHits[i].FullText = store.RedactOTP(textHits[i].FullText)
		}
		res.TopicCallHits = callHits
		res.TopicTextHits = textHits
		for _, h := range callHits {
			topicCallIDs[h.ItemID] = true
		}
	}

	// Select relevant calls (most recent first, preferring topic-matching calls when topic is set).
	selected := make([]store.Call, 0, len(calls))
	for i := len(calls) - 1; i >= 0; i-- {
		c := calls[i]
		if len(topicCallIDs) > 0 && !topicCallIDs[c.ID] {
			continue
		}
		selected = append(selected, c)
		if len(selected) >= limitCalls {
			break
		}
	}

	// Fetch only WhatsApp messages inside the bounding window around the selected calls.
	var msgs []store.Message
	winSec := int64(winHours) * 3600
	if len(selected) > 0 {
		minTS := selected[0].StartedAt
		maxTS := selected[0].StartedAt
		for _, c := range selected[1:] {
			if c.StartedAt < minTS {
				minTS = c.StartedAt
			}
			if c.StartedAt > maxTS {
				maxTS = c.StartedAt
			}
		}
		wAfter := minTS - winSec
		if opts.AfterTS > 0 && opts.AfterTS > wAfter {
			wAfter = opts.AfterTS
		}
		wBefore := maxTS + winSec
		if opts.BeforeTS > 0 && opts.BeforeTS < wBefore {
			wBefore = opts.BeforeTS
		}
		msgs, err = st.ListMessages(ctx, person.ID, wAfter, wBefore, 0, 0)
		if err != nil {
			return CallVsTextDiffResult{}, err
		}
	}

	for _, c := range selected {
		w := CallTextWindow{
			CallID:           c.ID,
			Filename:         c.Filename,
			StartedAt:        time.Unix(c.StartedAt, 0).In(loc).Format("2006-01-02 15:04:05"),
			DurationSec:      round2(c.DurationSec),
			TranscriptStatus: c.TranscriptStatus,
			TranscriptText:   store.RedactOTP(c.TranscriptText),
			Summary:          store.RedactOTP(c.TranscriptSummary),
			AudioPath:        c.LocalPath,
		}
		for _, m := range msgs {
			if m.Timestamp >= c.StartedAt-winSec && m.Timestamp < c.StartedAt {
				w.TextsBefore = append(w.TextsBefore, msgToTimelineItem(m, person.DisplayName, loc))
			} else if m.Timestamp >= c.StartedAt && m.Timestamp <= c.StartedAt+winSec {
				w.TextsAfter = append(w.TextsAfter, msgToTimelineItem(m, person.DisplayName, loc))
			}
		}
		// Keep windows focused (last 8 messages before, first 8 messages after).
		if len(w.TextsBefore) > 8 {
			w.TextsBefore = w.TextsBefore[len(w.TextsBefore)-8:]
		}
		if len(w.TextsAfter) > 8 {
			w.TextsAfter = w.TextsAfter[:8]
		}
		res.Windows = append(res.Windows, w)
	}
	return res, nil
}

// ClaimCheckOptions configures CheckClaim.
type ClaimCheckOptions struct {
	Claim    string
	Keywords []string
	AfterTS  int64
	BeforeTS int64
	Limit    int
	Save     bool
	Location *time.Location
}

// ClaimEvidenceHit pairs an FTS5 hit with surrounding conversation context.
type ClaimEvidenceHit struct {
	Hit           store.SearchHit `json:"hit"`
	Time          string          `json:"time"`
	ContextBefore []TimelineItem  `json:"context_before,omitempty"`
	ContextAfter  []TimelineItem  `json:"context_after,omitempty"`
}

// ClaimCheckResult provides deterministic multi-channel evidence for evaluating a claim.
type ClaimCheckResult struct {
	Person            store.Person       `json:"person"`
	Claim             string             `json:"claim"`
	SavedClaimID      int64              `json:"saved_claim_id,omitempty"`
	ExtractedKeywords []string           `json:"extracted_keywords"`
	WhatsAppEvidence  []ClaimEvidenceHit `json:"whatsapp_evidence"`
	CallEvidence      []ClaimEvidenceHit `json:"call_evidence"`
	CoverageWarnings  []string           `json:"coverage_warnings,omitempty"`
	PendingAudio      []PendingCallInfo  `json:"pending_audio,omitempty"`
}

// CheckClaim performs deterministic evidence retrieval across WhatsApp and Call transcripts
// for a user-supplied claim or hypothesis.
func CheckClaim(ctx context.Context, st *store.Store, person store.Person, opts ClaimCheckOptions) (ClaimCheckResult, error) {
	claim := strings.TrimSpace(opts.Claim)
	if claim == "" {
		return ClaimCheckResult{}, fmt.Errorf("claim text is required")
	}
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	keywords := extractSalientKeywords(claim, opts.Keywords)
	res := ClaimCheckResult{
		Person:            person,
		Claim:             claim,
		ExtractedKeywords: keywords,
	}

	if opts.Save {
		saved, err := st.SaveClaim(ctx, person.ID, claim, "open", "")
		if err == nil {
			res.SavedClaimID = saved.ID
		}
	}

	// Retrieve evidence: strict AND first, then broad OR, deduplicated.
	queryStr := strings.Join(keywords, " ")
	seen := make(map[string]bool)
	var combined []store.SearchHit
	addHits := func(hits []store.SearchHit) {
		for _, h := range hits {
			key := fmt.Sprintf("%s:%d", h.Channel, h.ItemID)
			if !seen[key] {
				seen[key] = true
				combined = append(combined, h)
			}
		}
	}

	if queryStr != "" {
		if strictHits, err := st.SearchEvidence(ctx, store.SearchOptions{
			PersonID: person.ID, Query: queryStr, AfterTS: opts.AfterTS, BeforeTS: opts.BeforeTS, MatchAny: false, Limit: limit,
		}); err == nil {
			addHits(strictHits)
		}
		if len(combined) < limit {
			if broadHits, err := st.SearchEvidence(ctx, store.SearchOptions{
				PersonID: person.ID, Query: queryStr, AfterTS: opts.AfterTS, BeforeTS: opts.BeforeTS, MatchAny: true, Limit: limit,
			}); err == nil {
				addHits(broadHits)
			}
		}
	}
	if len(combined) > limit {
		combined = combined[:limit]
	}

	// Attach +/-2 message context via indexed SQLite range scans (no full-table scan).
	for _, h := range combined {
		h.Snippet = store.RedactOTP(h.Snippet)
		h.FullText = store.RedactOTP(h.FullText)
		ev := ClaimEvidenceHit{
			Hit:  h,
			Time: time.Unix(h.Timestamp, 0).In(loc).Format("2006-01-02 15:04:05"),
		}
		if h.Channel == "whatsapp" {
			beforeMsgs, afterMsgs, ctxErr := st.MessageContext(ctx, person.ID, h.ItemID, h.Timestamp, 2, 2)
			if ctxErr == nil {
				for _, bm := range beforeMsgs {
					ev.ContextBefore = append(ev.ContextBefore, msgToTimelineItem(bm, person.DisplayName, loc))
				}
				for _, am := range afterMsgs {
					ev.ContextAfter = append(ev.ContextAfter, msgToTimelineItem(am, person.DisplayName, loc))
				}
			}
			res.WhatsAppEvidence = append(res.WhatsAppEvidence, ev)
		} else {
			res.CallEvidence = append(res.CallEvidence, ev)
		}
	}

	// Coverage warnings via lightweight count & pending-metadata queries (no transcript blob loading).
	msgCount, _ := st.CountMessages(ctx, person.ID)
	callCount, _ := st.CountCalls(ctx, person.ID, opts.AfterTS, opts.BeforeTS)
	pendingCalls, _ := st.ListPendingCallMeta(ctx, person.ID, opts.AfterTS, opts.BeforeTS)
	for _, c := range pendingCalls {
		res.PendingAudio = append(res.PendingAudio, PendingCallInfo{
			CallID:      c.ID,
			Filename:    c.Filename,
			StartedAt:   time.Unix(c.StartedAt, 0).In(loc).Format("2006-01-02 15:04:05"),
			DurationSec: round2(c.DurationSec),
			AudioPath:   c.LocalPath,
		})
	}
	if msgCount == 0 {
		res.CoverageWarnings = append(res.CoverageWarnings, "No WhatsApp messages are indexed for this person yet.")
	}
	if callCount == 0 {
		res.CoverageWarnings = append(res.CoverageWarnings, "No Samsung call recordings are indexed for this person yet.")
	} else if len(res.PendingAudio) > 0 {
		res.CoverageWarnings = append(res.CoverageWarnings, fmt.Sprintf("%d of %d call recordings are still untranscribed; transcribe them via save_call_transcript or CLI before treating absence of call evidence as conclusive.", len(res.PendingAudio), callCount))
	}
	if len(res.WhatsAppEvidence) == 0 && len(res.CallEvidence) == 0 {
		res.CoverageWarnings = append(res.CoverageWarnings, "No direct FTS5 keyword matches found; try broader synonyms or inspect the chronological timeline directly.")
	}

	return res, nil
}

// ExportOptions configures ExportReport.
type ExportOptions struct {
	Format     string // "md" or "json"
	OutputDir  string
	OutputPath string
	AfterTS    int64
	BeforeTS   int64
	Location   *time.Location
}

// ExportResult summarizes a generated dossier report.
type ExportResult struct {
	Path   string `json:"path"`
	Format string `json:"format"`
	Bytes  int64  `json:"bytes"`
}

// ExportReport writes an evidence-backed Markdown or JSON dossier report for one opted-in person.
func ExportReport(ctx context.Context, st *store.Store, person store.Person, opts ExportOptions) (ExportResult, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" || format == "markdown" {
		format = "md"
	}
	if format != "md" && format != "json" {
		return ExportResult{}, fmt.Errorf("unsupported report format %q (expected md or json)", opts.Format)
	}

	stats, err := ComputePersonStats(ctx, st, person, opts.AfterTS, opts.BeforeTS, loc)
	if err != nil {
		return ExportResult{}, err
	}
	diff, err := BuildCallVsTextDiff(ctx, st, person, DiffOptions{AfterTS: opts.AfterTS, BeforeTS: opts.BeforeTS, WindowHours: 24, LimitCalls: 25, Location: loc})
	if err != nil {
		return ExportResult{}, err
	}
	timeline, err := BuildTimeline(ctx, st, person, TimelineOptions{AfterTS: opts.AfterTS, BeforeTS: opts.BeforeTS, Limit: 100, NewestFirst: true, Location: loc})
	if err != nil {
		return ExportResult{}, err
	}
	claims, err := st.ListClaims(ctx, person.ID)
	if err != nil {
		return ExportResult{}, err
	}

	outPath := strings.TrimSpace(opts.OutputPath)
	if outPath == "" {
		dir := strings.TrimSpace(opts.OutputDir)
		if dir == "" {
			return ExportResult{}, fmt.Errorf("OutputDir or OutputPath is required")
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return ExportResult{}, err
		}
		outPath = filepath.Join(dir, fmt.Sprintf("%s_%s.%s", person.Slug, time.Now().In(loc).Format("20060102_150405"), format))
	} else {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
			return ExportResult{}, err
		}
	}

	var payload []byte
	if format == "json" {
		doc := map[string]any{
			"generated_at": time.Now().In(loc).Format(time.RFC3339),
			"person":       person,
			"stats":        stats,
			"claims":       claims,
			"call_vs_text": diff,
			"recent_items": timeline.Items,
		}
		payload, err = json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return ExportResult{}, err
		}
		payload = append(payload, '\n')
	} else {
		payload = []byte(renderMarkdownReport(person, stats, claims, diff, timeline, loc))
	}

	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return ExportResult{}, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return ExportResult{}, err
	}
	return ExportResult{
		Path:   outPath,
		Format: format,
		Bytes:  int64(len(payload)),
	}, nil
}

func renderMarkdownReport(p store.Person, st PersonStats, claims []store.Claim, diff CallVsTextDiffResult, tl TimelineResult, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Aletheia Evidence Dossier — %s\n\n", p.DisplayName)
	fmt.Fprintf(&b, "_Generated %s · 100%% local-first · Non-diagnostic evidence summary_\n\n", time.Now().In(loc).Format(time.RFC3339))

	b.WriteString("## 1. Person Context\n\n")
	fmt.Fprintf(&b, "- **Slug:** `%s`\n", p.Slug)
	if p.Role != "" {
		fmt.Fprintf(&b, "- **Role:** %s\n", p.Role)
	}
	if p.Relationship != "" {
		fmt.Fprintf(&b, "- **Relationship:** %s\n", p.Relationship)
	}
	if p.Phone != "" {
		fmt.Fprintf(&b, "- **Phone:** %s\n", p.Phone)
	}
	if p.ContextNotes != "" {
		fmt.Fprintf(&b, "- **Context Notes:** %s\n", p.ContextNotes)
	}
	b.WriteString("\n## 2. Communication Stats\n\n")
	b.WriteString("| Metric | Value |\n|---|---|\n")
	fmt.Fprintf(&b, "| Date Span | %s → %s (%d active days) |\n", fallbackDash(st.FirstInteractionAt), fallbackDash(st.LastInteractionAt), st.ActiveDays)
	fmt.Fprintf(&b, "| WhatsApp Messages | %d total (%d Me / %d %s) |\n", st.TotalMessages, st.MessagesFromMe, st.MessagesFromThem, p.DisplayName)
	fmt.Fprintf(&b, "| Avg Message Length | %.1f chars (Me) / %.1f chars (%s) |\n", st.AvgCharsMe, st.AvgCharsThem, p.DisplayName)
	fmt.Fprintf(&b, "| Session Initiations | %d Me / %d %s (%d sessions) |\n", st.InitiatedByMe, st.InitiatedByThem, p.DisplayName, st.ConversationBlocks)
	fmt.Fprintf(&b, "| Reply Latency (Median / P90) | Me: %.1fm / %.1fm · %s: %.1fm / %.1fm |\n", st.MyReplyMedianMin, st.MyReplyP90Min, p.DisplayName, st.TheirReplyMedianMin, st.TheirReplyP90Min)
	fmt.Fprintf(&b, "| Longest Quiet Gap | %.1f hours |\n", st.LongestSilenceHours)
	fmt.Fprintf(&b, "| Samsung Call Recordings | %d total (%d transcribed, %d pending) |\n", st.TotalCalls, st.TranscribedCalls, st.PendingCalls)
	fmt.Fprintf(&b, "| Call Talk Time | %.1f min total (avg %.1f min, longest %.1f min) |\n", st.TotalCallMinutes, st.AvgCallMinutes, st.LongestCallMinutes)

	if len(st.TopKeywords) > 0 {
		var kws []string
		for _, k := range st.TopKeywords {
			kws = append(kws, fmt.Sprintf("`%s` (%d)", k.Term, k.Count))
		}
		fmt.Fprintf(&b, "\n**Top Recurring Keywords:** %s\n", strings.Join(kws, ", "))
	}

	if len(claims) > 0 {
		b.WriteString("\n## 3. Tracked Claims & Hypotheses\n\n")
		for _, cl := range claims {
			fmt.Fprintf(&b, "- **[%s]** %s", cl.Status, cl.ClaimText)
			if cl.Notes != "" {
				fmt.Fprintf(&b, " — _%s_", cl.Notes)
			}
			b.WriteByte('\n')
		}
	}

	b.WriteString("\n## 4. Call-vs-Text Alignment Windows\n\n")
	if len(diff.Windows) == 0 {
		b.WriteString("_No call recordings indexed in this window._\n")
	} else {
		for _, w := range diff.Windows {
			fmt.Fprintf(&b, "### Call #%d — %s (`%s`, %.1fs, status: `%s`)\n\n", w.CallID, w.StartedAt, w.Filename, w.DurationSec, w.TranscriptStatus)
			if w.Summary != "" {
				fmt.Fprintf(&b, "**Summary:** %s\n\n", w.Summary)
			}
			if w.TranscriptText != "" {
				fmt.Fprintf(&b, "**Transcript:**\n> %s\n\n", strings.ReplaceAll(strings.TrimSpace(w.TranscriptText), "\n", "\n> "))
			} else if w.AudioPath != "" {
				fmt.Fprintf(&b, "_Pending transcription — local audio:_ `%s`\n\n", w.AudioPath)
			}
			if len(w.TextsBefore) > 0 {
				fmt.Fprintf(&b, "**WhatsApp Before Call (%dh window):**\n", diff.WindowHours)
				for _, m := range w.TextsBefore {
					fmt.Fprintf(&b, "- `[%s]` **%s:** %s\n", m.Time, m.Speaker, sanitizeOneLine(m.Text))
				}
				b.WriteByte('\n')
			}
			if len(w.TextsAfter) > 0 {
				fmt.Fprintf(&b, "**WhatsApp After Call (%dh window):**\n", diff.WindowHours)
				for _, m := range w.TextsAfter {
					fmt.Fprintf(&b, "- `[%s]` **%s:** %s\n", m.Time, m.Speaker, sanitizeOneLine(m.Text))
				}
				b.WriteByte('\n')
			}
		}
	}

	b.WriteString("\n## 5. Recent Unified Timeline\n\n")
	if len(tl.Items) == 0 {
		b.WriteString("_No events indexed yet._\n")
	} else {
		for _, it := range tl.Items {
			if it.Channel == "call" {
				snippet := it.Summary
				if snippet == "" {
					snippet = truncateRunes(it.Text, 180)
				}
				if snippet == "" {
					snippet = fmt.Sprintf("[pending transcript: %s]", it.Filename)
				}
				fmt.Fprintf(&b, "- `[%s]` **CALL** (%.1fs, id:%d): %s\n", it.Time, it.DurationSec, it.ItemID, sanitizeOneLine(snippet))
			} else {
				fmt.Fprintf(&b, "- `[%s]` **WA · %s** (id:%d): %s\n", it.Time, it.Speaker, it.ItemID, sanitizeOneLine(truncateRunes(it.Text, 240)))
			}
		}
	}
	return b.String()
}

func msgToTimelineItem(m store.Message, personName string, loc *time.Location) TimelineItem {
	speaker := m.SenderName
	if m.FromMe {
		speaker = "Me"
	} else if speaker == "" {
		speaker = personName
	}
	return TimelineItem{
		Channel:   "whatsapp",
		ItemID:    m.ID,
		Timestamp: m.Timestamp,
		Time:      time.Unix(m.Timestamp, 0).In(loc).Format("2006-01-02 15:04:05"),
		Speaker:   speaker,
		FromMe:    m.FromMe,
		Text:      store.RedactOTP(m.EffectiveText()),
		MsgType:   m.MsgType,
	}
}

// ParseTimeFilter parses flexible start date/duration filters like "2026-11-01", RFC3339, "30d", "24h", "today".
func ParseTimeFilter(raw string, now time.Time) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	lower := strings.ToLower(s)
	if lower == "today" {
		y, m, d := now.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix(), nil
	}
	if strings.HasSuffix(lower, "d") {
		if n, err := parsePositiveInt(strings.TrimSuffix(lower, "d")); err == nil {
			return now.Add(-time.Duration(n) * 24 * time.Hour).Unix(), nil
		}
	}
	if dur, err := time.ParseDuration(lower); err == nil && dur > 0 {
		return now.Add(-dur).Unix(), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("invalid time filter %q (use YYYY-MM-DD, RFC3339, 7d, 24h, or today)", raw)
}

// ParseTimeFilterEnd parses end ("before") date filters so bare dates like "2026-11-15"
// are inclusive through 23:59:59 of that local calendar day.
func ParseTimeFilterEnd(raw string, now time.Time) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t.Add(24*time.Hour - time.Second).Unix(), nil
	}
	return ParseTimeFilter(s, now)
}

func parsePositiveInt(s string) (int, error) {
	var v int
	_, err := fmt.Sscanf(s, "%d", &v)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("not positive int")
	}
	return v, nil
}

func extractSalientKeywords(claim string, extra []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(tok string) {
		tok = strings.ToLower(strings.TrimSpace(tok))
		if len([]rune(tok)) < 2 || stopwords[tok] || seen[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	for _, kw := range extra {
		for _, tok := range store.TokenizeQuery(kw) {
			add(tok)
		}
	}
	for _, tok := range store.TokenizeQuery(claim) {
		add(tok)
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

var (
	hourKeys = [24]string{
		"00", "01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11",
		"12", "13", "14", "15", "16", "17", "18", "19", "20", "21", "22", "23",
	}
	weekdayKeys = [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
)

func countTerms(dst map[string]int, text string) {
	var buf [64]byte
	n := 0
	runes := 0
	flush := func() {
		if runes >= 3 {
			tok := string(buf[:n])
			if !stopwords[tok] {
				dst[tok]++
			}
		}
		n = 0
		runes = 0
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			lr := unicode.ToLower(r)
			if l := utf8.RuneLen(lr); l > 0 && n+l <= len(buf) {
				utf8.EncodeRune(buf[n:], lr)
				n += l
				runes++
			}
		} else if runes > 0 {
			flush()
		}
	}
	if runes > 0 {
		flush()
	}
}

func topTerms(counts map[string]int, n int) []TermFreq {
	if len(counts) == 0 {
		return nil
	}
	all := make([]TermFreq, 0, len(counts))
	for k, v := range counts {
		if v < 2 {
			continue
		}
		all = append(all, TermFreq{Term: k, Count: v})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Count != all[j].Count {
			return all[i].Count > all[j].Count
		}
		return all[i].Term < all[j].Term
	})
	if len(all) > n {
		all = all[:n]
	}
	return all
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	idx := (p / 100.0) * float64(len(cp)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return cp[lo]
	}
	frac := idx - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}

func argMax(s []int) int {
	bestIdx := -1
	bestVal := 0
	for i, v := range s {
		if v > bestVal {
			bestVal = v
			bestIdx = i
		}
	}
	return bestIdx
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func sanitizeOneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

var stopwords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "this": true, "with": true, "you": true, "your": true,
	"are": true, "was": true, "were": true, "have": true, "has": true, "had": true, "not": true, "but": true,
	"from": true, "they": true, "them": true, "their": true, "she": true, "her": true, "him": true, "his": true,
	"will": true, "would": true, "could": true, "should": true, "about": true, "into": true, "there": true,
	"here": true, "when": true, "what": true, "which": true, "where": true, "who": true, "why": true, "how": true,
	"just": true, "like": true, "then": true, "than": true, "also": true, "very": true, "been": true, "being": true,
	"can": true, "did": true, "does": true, "doing": true, "done": true, "said": true, "says": true, "say": true,
	"telling": true, "told": true, "claimed": true, "claims": true, "claim": true, "never": true, "always": true,
	"only": true, "some": true, "more": true, "most": true, "other": true, "over": true, "such": true, "our": true,
	"out": true, "all": true, "any": true, "each": true, "few": true, "own": true, "same": true, "too": true,
	"media": true, "omitted": true, "okay": true, "yeah": true, "yes": true, "hey": true, "hello": true,
}
