package aiprovider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var (
	sectionTag = regexp.MustCompile(`\[[^\]\n]*\]`)
	// codeToken catches model glitches such as "Tawanya_mock_shared?" or "foo.bar": letters joined by
	// an underscore or a dot, which never appear in sung lyrics.
	codeToken = regexp.MustCompile(`\p{L}[_]\p{L}|\p{L}\.\p{L}`)
	wordRe    = regexp.MustCompile(`[\p{L}']+`)
)

// englishMarkers are common English words that are never Indonesian words, so finding them in
// Indonesian lyrics means the model switched language mid-song ("thank you for everything").
var englishMarkers = map[string]bool{
	"the": true, "you": true, "your": true, "you're": true, "my": true, "me": true, "and": true,
	"for": true, "with": true, "thank": true, "thanks": true, "everything": true, "forever": true,
	"always": true, "never": true, "heart": true, "i'm": true, "don't": true, "is": true, "are": true,
	"will": true, "of": true, "to": true, "love": true, "baby": true, "miss": true, "this": true,
	"that": true, "we": true, "our": true, "be": true, "it": true, "all": true,
}

// maxEnglishMarkers is how many distinct English marker words Indonesian lyrics may contain.
const maxEnglishMarkers = 1

// CheckLyricsLanguage verifies the lyrics are written only in the requested language ("id" or "en"):
// Latin script only, no code-like glitch tokens, and for Indonesian no English phrases. Failures are
// KindInvalidOutput so the pipeline retries the call.
func CheckLyricsLanguage(provider, lyrics, lang string) error {
	fail := func(msg string) error {
		return &Error{Kind: KindInvalidOutput, Provider: provider, Message: msg}
	}
	// The script check runs on the raw lyrics: section tags are stripped only for the word check,
	// so a foreign script hidden inside a tag ("[Verse 1 副歌]") is still caught.
	if err := checkScript(provider, lyrics); err != nil {
		return err
	}
	body := sectionTag.ReplaceAllString(lyrics, " ")
	if lang != "id" {
		return nil
	}

	found := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(body), -1) {
		if englishMarkers[w] {
			found[w] = true
		}
	}
	if len(found) > maxEnglishMarkers {
		words := make([]string, 0, len(found))
		for w := range found {
			words = append(words, w)
		}
		sort.Strings(words)
		return fail("Indonesian lyrics contain English words: " + strings.Join(words, ", "))
	}
	return nil
}

// checkScript rejects text that is not written in Latin script and text with code-like glitch
// tokens. It is language-independent: both Indonesian and English songs must be Latin, so a stray
// Chinese, Japanese or Korean character is always a model slip worth retrying.
func checkScript(provider, text string) error {
	fail := func(msg string) error {
		return &Error{Kind: KindInvalidOutput, Provider: provider, Message: msg}
	}
	var foreign []rune
	seen := map[rune]bool{}
	for _, r := range text {
		if (isCJKMark(r) || unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r)) && !seen[r] {
			seen[r] = true
			foreign = append(foreign, r)
		}
	}
	if len(foreign) > 0 {
		return fail(fmt.Sprintf("text contains non-Latin characters or CJK punctuation %q (Latin script only)", string(foreign[:min(len(foreign), 10)])))
	}
	if m := codeToken.FindString(text); m != "" {
		return fail(fmt.Sprintf("text contains a code-like token near %q", m))
	}
	return nil
}

// isCJKMark reports CJK punctuation and full-width forms ("，", "。", "！", "Ｍ", the ideographic
// space). They are not letters, so the letter check alone lets them through, but they only appear
// when the model slips into Chinese, Japanese or Korean.
func isCJKMark(r rune) bool {
	return (r >= 0x3000 && r <= 0x303F) || // CJK symbols and punctuation
		(r >= 0xFE30 && r <= 0xFE4F) || // CJK compatibility forms
		(r >= 0xFF00 && r <= 0xFFEF) // half-width and full-width forms
}

// CheckTitleLanguage verifies the title is Latin script and free of code-like tokens. The title is
// shown next to the song everywhere, so it needs the same script check as the lyrics.
func CheckTitleLanguage(provider, title string) error {
	return checkScript(provider, title)
}

// CheckStylePromptLanguage verifies the style prompt is Latin script and free of code-like tokens.
// The music model reads it as an instruction, so a stray Chinese word can make it sing in Chinese.
func CheckStylePromptLanguage(provider, style string) error {
	return checkScript(provider, style)
}
