package lyria

import (
	"errors"
	"regexp"
	"strings"
)

// Lyria writes the lyrics as plain text with its own section labels (verified 2026-12-04 with
// lyria-3.5), for example:
//
//	[[A0]]
//	[:] first line
//	[:] second line
//	[[B1]]
//	[:] chorus line
//
// There are no [Verse]/[Chorus] names, so the chorus is the block that repeats word for word.
// Lines without the [:] prefix are kept as they are.

var (
	// sectionLabel matches a section start: [[A0]], [[B1]], or a plain [Verse] / [Chorus] tag.
	sectionLabel = regexp.MustCompile(`^\[\[?[^\[\]\n]*\]?\]$`)
	lyricPrefix  = regexp.MustCompile(`^\[:\]\s*`)
)

// ErrNoLyrics is returned when the text holds no lyric line.
var ErrNoLyrics = errors.New("no lyric lines in the text")

type section struct {
	lines []string
}

// ParseSongText turns Lyria's text into lyrics with [Verse] and [Chorus] tags. The block that
// repeats identically (at least twice) is the chorus; every other block is a verse.
func ParseSongText(text string) (string, error) {
	var secs []*section
	var cur *section
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if sectionLabel.MatchString(line) && !strings.HasPrefix(line, "[:]") {
			cur = &section{}
			secs = append(secs, cur)
			continue
		}
		lyric := strings.TrimSpace(lyricPrefix.ReplaceAllString(line, ""))
		if lyric == "" {
			continue
		}
		if cur == nil {
			cur = &section{}
			secs = append(secs, cur)
		}
		cur.lines = append(cur.lines, strings.ReplaceAll(lyric, `\'`, "'"))
	}

	// Drop empty sections (a label with no lines under it).
	kept := secs[:0]
	for _, s := range secs {
		if len(s.lines) > 0 {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		return "", ErrNoLyrics
	}

	chorus := repeatedBlock(kept)
	blocks := make([]string, 0, len(kept))
	for _, s := range kept {
		tag := "[Verse]"
		body := strings.Join(s.lines, "\n")
		if chorus != "" && body == chorus {
			tag = "[Chorus]"
		}
		blocks = append(blocks, tag+"\n"+body)
	}
	return strings.Join(blocks, "\n\n"), nil
}

// repeatedBlock returns the body of the section that appears most often with the same lines, if
// any section repeats at least twice. Ties go to the one that appears first.
func repeatedBlock(secs []*section) string {
	count := map[string]int{}
	var order []string
	for _, s := range secs {
		body := strings.Join(s.lines, "\n")
		if count[body] == 0 {
			order = append(order, body)
		}
		count[body]++
	}
	best, bestN := "", 1
	for _, body := range order {
		if count[body] > bestN {
			best, bestN = body, count[body]
		}
	}
	return best
}
