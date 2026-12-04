package generation

import (
	"strings"
	"testing"

	"github.com/yourorg/music-api/internal/module/prompt"
	"github.com/yourorg/music-api/internal/module/questionnaire"
)

func TestSongTitle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		a    questionnaire.Answers
		want string
	}{
		{"nickname wins", questionnaire.Answers{RecipientName: "Siti Aminah", RecipientNickname: "Bu Siti"}, "Untuk Bu Siti"},
		{"name when no nickname", questionnaire.Answers{RecipientName: "Siti"}, "Untuk Siti"},
		{"english", questionnaire.Answers{RecipientName: "Mom", Language: questionnaire.LanguageEN}, "For Mom"},
		{"no name", questionnaire.Answers{}, "Lagu Spesial"},
	}
	for _, tc := range cases {
		if got := prompt.SongTitle(tc.a); got != tc.want {
			t.Fatalf("%s: want %q, got %q", tc.name, tc.want, got)
		}
	}
}

func TestSongStyle(t *testing.T) {
	t.Parallel()
	h := prompt.Hints{Genre: "pop ballad, acoustic guitar, 80 BPM", Mood: "warm, nostalgic"}
	got := prompt.SongStyle(questionnaire.Answers{Voice: questionnaire.VoiceFemale}, h)
	if !strings.HasSuffix(got, "female vocal") || !strings.Contains(got, "warm, nostalgic") {
		t.Fatalf("style missing hints or vocal: %q", got)
	}
	if got := prompt.SongStyle(questionnaire.Answers{}, prompt.Hints{}); got == "" {
		t.Fatal("empty answers must still give a style")
	}
}
