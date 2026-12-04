package generation

import (
	"strings"
	"testing"

	"github.com/yourorg/music-api/internal/module/aiprovider"
)

func TestCheckLyricsOutput(t *testing.T) {
	t.Parallel()
	verse := strings.Repeat("Mama kau cahaya di setiap langkahku\n", 6)
	whole := "[Intro]\nMama, suaramu lembut\n[Verse]\n" + verse + "[Chorus]\n" + verse
	good := aiprovider.LyricsStyleResult{Title: "Untuk Mama", Lyrics: whole, StylePrompt: "pop ballad, piano, 72 BPM"}
	with := func(f func(*aiprovider.LyricsStyleResult)) aiprovider.LyricsStyleResult {
		r := good
		f(&r)
		return r
	}
	sang := &aiprovider.MusicResult{Audio: []byte("ID3")}

	cases := []struct {
		name string
		res  aiprovider.LyricsStyleResult
		ok   bool
	}{
		{"whole clean song", good, true},
		{"intro only", with(func(r *aiprovider.LyricsStyleResult) {
			r.Lyrics = "[Intro]\nMama, suaramu lembut seperti selimut\nulaegninap-negen."
		}), false},
		{"han characters in lyrics", with(func(r *aiprovider.LyricsStyleResult) { r.Lyrics = whole + "妈妈" }), false},
		{"chinese punctuation in lyrics", with(func(r *aiprovider.LyricsStyleResult) { r.Lyrics = whole + "Mama，sayang。" }), false},
		{"han characters in title", with(func(r *aiprovider.LyricsStyleResult) { r.Title = "Untuk 妈妈" }), false},
		{"han characters in style", with(func(r *aiprovider.LyricsStyleResult) { r.StylePrompt = "mandopop, 钢琴" }), false},
		{"unfinished line", with(func(r *aiprovider.LyricsStyleResult) { r.Lyrics = whole + "biarkan aku menjadi --" }), false},
		// Lyria sang the song already: its lyrics have no title, style or [Chorus] of their own, so only
		// the safety and language checks apply.
		{"sung song without chorus", aiprovider.LyricsStyleResult{Lyrics: "[Verse]\nMama kau cahayaku", Music: sang}, true},
		{"sung song in chinese", aiprovider.LyricsStyleResult{Lyrics: "[Verse]\n妈妈", Music: sang}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := checkLyricsOutput("minimax", c.res, "id")
			if c.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !c.ok && (err == nil || aiprovider.KindOf(err) != aiprovider.KindInvalidOutput) {
				t.Fatalf("want an invalid_output error, got %v", err)
			}
		})
	}
}
