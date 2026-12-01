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
