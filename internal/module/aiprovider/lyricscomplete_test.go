package aiprovider_test

import (
	"strings"
	"testing"

	"github.com/yourorg/music-api/internal/module/aiprovider"
)

// song builds lyrics with the given tags, each followed by n sung lines.
func song(n int, tags ...string) string {
	var b strings.Builder
	for _, tag := range tags {
		b.WriteString(tag + "\n")
		for i := range n {
			b.WriteString("Mama kau cahaya di setiap langkahku " + string(rune('a'+i)) + "\n")
		}
	}
	return b.String()
}

func TestCheckLyricsStructure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, lyrics string
		ok           bool
	}{
		{"whole song", song(4, "[Intro]", "[Verse]", "[Pre Chorus]", "[Chorus]", "[Bridge]", "[Outro]"), true},
		{"numbered verse and lower case", song(6, "[verse 1]", "[chorus]"), true},
		{"intro only (the reported bug)", "[Intro]\nMama, suaramu lembut seperti selimut\nulaegninap-negen.", false},
		{"no chorus", song(6, "[Intro]", "[Verse]", "[Verse 2]"), false},
		{"pre chorus is not a chorus", song(6, "[Verse]", "[Pre Chorus]"), false},
		{"no verse", song(6, "[Intro]", "[Chorus]"), false},
		{"tags but too few lines", song(2, "[Verse]", "[Chorus]"), false},
		{"exactly the minimum", song(aiprovider.MinLyricLines/2, "[Verse]", "[Chorus]"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := aiprovider.CheckLyricsStructure("minimax", c.lyrics)
			if c.ok && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !c.ok && (err == nil || !aiprovider.IsRetryable(err)) {
				t.Fatalf("want a retryable error, got %v", err)
			}
		})
	}
}

func TestCheckLyricsComplete(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, lyrics string
		ok           bool
	}{
		{"finished lines", "[Verse]\nMama, kau cahayaku.\n[Chorus]\nTerima kasih, Mama", true},
		{"trailing dash", "[Verse]\nbiarkan aku menjadi --", false},
		{"trailing colon", "[Verse]\nyatakanlah menjadi:", false},
		{"template braces", "[Chorus]\nSelamat ulang tahun {{name}}", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := aiprovider.CheckLyricsComplete("minimax", c.lyrics)
			if c.ok != (err == nil) {
				t.Fatalf("ok=%t, got err %v", c.ok, err)
			}
		})
	}
}

func TestCheckTitleAndStyleScript(t *testing.T) {
	t.Parallel()
	if err := aiprovider.CheckTitleLanguage("minimax", "Lagu untuk 妈妈"); err == nil {
		t.Fatal("title with Han characters must fail")
	}
	if err := aiprovider.CheckStylePromptLanguage("minimax", "mandopop ballad, 钢琴, 72 BPM"); err == nil {
		t.Fatal("style prompt with Han characters must fail")
	}
	if err := aiprovider.CheckStylePromptLanguage("minimax", "pop ballad, acoustic guitar, warm female vocal, 72 BPM"); err != nil {
		t.Fatalf("clean style prompt must pass: %v", err)
	}
}
