package lyria_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yourorg/music-api/internal/module/aiprovider"
	"github.com/yourorg/music-api/internal/module/aiprovider/lyria"
)

// spikeText is the text part of a real lyria-3.5 reply (spike 2026-12-04): section labels, [:] line
// prefixes, and a chorus that repeats word for word.
const spikeText = `[[A0]]
[:] Kaulah mentari di setiap gelapku
[:] Tangan lembutmu memeluk jiwaku
[[B1]]
[:] Ibu, kaulah segalanya bagiku
[:] Terima kasih untuk cinta tulusmu
[[A2]]
[:] Lelahmu tak pernah kau tunjukkan
[:] Hanya senyummu yang kau berikan
[[B3]]
[:] Ibu, kaulah segalanya bagiku
[:] Terima kasih untuk cinta tulusmu
[[C4]]
[:] Doamu adalah kekuatanku
[:] Surga ada di bawah telapak kakimu
[[B5]]
[:] Ibu, kaulah segalanya bagiku
[:] Terima kasih untuk cinta tulusmu
`

func TestParseSongText_TagsChorusAndVerses(t *testing.T) {
	t.Parallel()
	got, err := lyria.ParseSongText(spikeText)
	if err != nil {
		t.Fatal(err)
	}
	// The block that repeats word for word is the chorus; the rest are verses.
	if n := strings.Count(got, "[Chorus]"); n != 3 {
		t.Fatalf("want 3 chorus tags, got %d:\n%s", n, got)
	}
	if !strings.HasPrefix(got, "[Verse]\nKaulah mentari di setiap gelapku") {
		t.Fatalf("first block should be a verse without the [:] prefix:\n%s", got)
	}
	if strings.Contains(got, "[:]") || strings.Contains(got, "[[") {
		t.Fatalf("Lyria markers leaked into the lyrics:\n%s", got)
	}
}

func TestParseSongText_NoRepeat(t *testing.T) {
	t.Parallel()
	got, err := lyria.ParseSongText("[[A0]]\n[:] satu\n[:] dua\n[[B1]]\n[:] tiga\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "[Chorus]") {
		t.Fatalf("no block repeats, so there is no chorus:\n%s", got)
	}
}

func TestParseSongText_UnescapesApostrophe(t *testing.T) {
	t.Parallel()
	got, err := lyria.ParseSongText("[[A0]]\n[:] s\\'lalu ada untukku\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "s'lalu ada untukku") {
		t.Fatalf("escaped apostrophe not fixed: %q", got)
	}
}

func TestParseSongText_EmptyIsError(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "[[A0]]\n", "   \n\n"} {
		if _, err := lyria.ParseSongText(in); !errors.Is(err, lyria.ErrNoLyrics) {
			t.Fatalf("input %q: want ErrNoLyrics, got %v", in, err)
		}
	}
}

// TestGenerateLyricsStyle_OneCall checks that lyrics and audio come from the same reply and that
// the audio is returned as the song (Music), with no title or style from Lyria.
func TestGenerateLyricsStyle_OneCall(t *testing.T) {
	t.Parallel()
	audio := base64.StdEncoding.EncodeToString([]byte("ID3song"))
	textJSON, _ := json.Marshal(spikeText)
	api := &fakeAPI{status: 200, reply: `{"candidates":[{"content":{"parts":[` +
		`{"text":` + string(textJSON) + `},{"inlineData":{"mimeType":"audio/mpeg","data":"` + audio + `"}}]},"finishReason":"STOP"}]}`}
	cfg := api.start(t)

	req := aiprovider.LyricsStyleRequest{UserPrompt: "Untuk Ibu.", Language: "id", StylePrompt: "pop ballad, female vocal"}
	got, err := lyria.NewMusicAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), req, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Music == nil || string(got.Music.Audio) != "ID3song" || got.Music.Format != "mp3" {
		t.Fatalf("audio from the same call not returned: %+v", got.Music)
	}
	if !strings.Contains(got.Lyrics, "[Chorus]") || got.Title != "" || got.StylePrompt != "" {
		t.Fatalf("lyrics not tagged or title/style set by the adapter: %+v", got)
	}
	prompt := api.body["contents"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(prompt, "Indonesian") || !strings.Contains(prompt, "pop ballad, female vocal") {
		t.Fatalf("language or style missing from the prompt: %s", prompt)
	}
}

// TestGenerateLyricsStyle_UsesTemplate checks that a rendered Lyria template becomes the whole prompt:
// direction first, the provider's extra instructions next, the customer's answers last, and no extra
// English style line (the template carries the style through {{style}}).
func TestGenerateLyricsStyle_UsesTemplate(t *testing.T) {
	t.Parallel()
	audio := base64.StdEncoding.EncodeToString([]byte("ID3song"))
	textJSON, _ := json.Marshal(spikeText)
	api := &fakeAPI{status: 200, reply: `{"candidates":[{"content":{"parts":[` +
		`{"text":` + string(textJSON) + `},{"inlineData":{"mimeType":"audio/mpeg","data":"` + audio + `"}}]},"finishReason":"STOP"}]}`}
	cfg := api.start(t)
	cfg.Params = map[string]any{"extra_instructions": "Akhiri dengan outro piano."}

	req := aiprovider.LyricsStyleRequest{SystemPrompt: "Lagu Pop Balada yang dinyanyikan penuh. Arah musik: pop ballad, 76 BPM.",
		UserPrompt: "Detail lagu dari pelanggan:\nUntuk: Ibu", Language: "id", StylePrompt: "pop ballad"}
	if _, err := lyria.NewMusicAdapter(http.DefaultClient).GenerateLyricsStyle(context.Background(), req, cfg); err != nil {
		t.Fatal(err)
	}
	prompt := api.body["contents"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"].(string)
	want := "Lagu Pop Balada yang dinyanyikan penuh. Arah musik: pop ballad, 76 BPM.\n\nAkhiri dengan outro piano.\n\nDetail lagu dari pelanggan:\nUntuk: Ibu"
	if prompt != want {
		t.Fatalf("prompt = %q, want %q", prompt, want)
	}
}
