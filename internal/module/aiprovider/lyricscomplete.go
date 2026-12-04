package aiprovider

import (
	"fmt"
	"regexp"
	"strings"
)

// unfinishedLine matches a lyric line that stops on a placeholder: a trailing colon or dash
// ("yatakanlah menjadi:--", "biarkan kami menjadi/version?-version?"). The model ran out of
// ideas or copied a fill-in-the-blank from the customer's answer instead of writing a finished
// line. Such a line cannot be sung, so the reply is rejected and retried.
var unfinishedLine = regexp.MustCompile(`(?m)[^\n]*[:\-–—]\s*$`)

// trailingPlaceholder matches a line that ends with an unresolved placeholder marker.
var trailingPlaceholder = regexp.MustCompile(`(?m)[^\n]*(\{\{|\}\}|\?\?|/[^/\n]*\?)\s*$`)

// MinLyricLines is the fewest sung lines (section tags not counted) a written song may have. A 2-3
// minute song has 20+ lines; fewer than this means the model stopped after the intro or one verse.
const MinLyricLines = 12

// CheckLyricsStructure rejects lyrics that are not a whole song: they need at least one [Verse], one
// [Chorus] (a [Pre Chorus] does not count; the free preview ends after the first chorus) and
// MinLyricLines sung lines. It is meant for providers that only write text: a provider that also
// sang the song (Lyria) derives the tags from the audio, so a missing chorus there is not a fault.
func CheckLyricsStructure(provider, lyrics string) error {
	fail := func(msg string) error {
		return &Error{Kind: KindInvalidOutput, Provider: provider, Message: msg}
	}
	hasVerse, hasChorus, lines := false, false, 0
	for _, raw := range strings.Split(lyrics, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if tag := strings.ToLower(line); strings.HasPrefix(tag, "[") && strings.HasSuffix(tag, "]") {
			hasVerse = hasVerse || strings.Contains(tag, "verse")
			hasChorus = hasChorus || strings.Contains(tag, "chorus") && !strings.Contains(tag, "pre")
			continue
		}
		lines++
	}
	var missing []string
	if !hasVerse {
		missing = append(missing, "[Verse]")
	}
	if !hasChorus {
		missing = append(missing, "[Chorus]")
	}
	if len(missing) > 0 {
		return fail("lyrics are not a whole song: no " + strings.Join(missing, " or ") + " section")
	}
	if lines < MinLyricLines {
		return fail(fmt.Sprintf("lyrics are too short: %d sung lines, want at least %d", lines, MinLyricLines))
	}
	return nil
}

// CheckLyricsComplete rejects lyrics that contain unfinished lines. It is language-independent.
func CheckLyricsComplete(provider, lyrics string) error {
	fail := func(msg string) error {
		return &Error{Kind: KindInvalidOutput, Provider: provider, Message: msg}
	}
	if m := trailingPlaceholder.FindString(lyrics); m != "" {
		return fail(fmt.Sprintf("lyrics contain an unresolved placeholder near %q", strings.TrimSpace(m)))
	}
	if m := unfinishedLine.FindString(lyrics); m != "" {
		return fail(fmt.Sprintf("lyrics contain an unfinished line near %q", strings.TrimSpace(m)))
	}
	return nil
}
