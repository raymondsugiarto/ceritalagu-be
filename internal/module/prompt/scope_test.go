package prompt

import (
	"context"
	"strings"
	"testing"

	"github.com/yourorg/music-api/internal/module/aiprovider"
	"github.com/yourorg/music-api/internal/module/questionnaire"
)

func TestResolve(t *testing.T) {
	t.Parallel()
	general := &Template{Name: "general-v3"}
	own := &Template{Name: "own-v4"}
	lyria, minimax := string(aiprovider.AdapterLyriaSong), string(aiprovider.AdapterMiniMaxText)
	cases := []struct {
		name, adapter string
		own, general  *Template
		want          string
	}{
		{"text adapter uses its own version", minimax, own, general, "own-v4"},
		{"text adapter falls back to general", minimax, nil, general, "general-v3"},
		{"text adapter falls back to built-in default", minimax, nil, nil, Default.Name},
		{"lyria uses its own version", lyria, own, general, "own-v4"},
		{"lyria never uses the general JSON prompt", lyria, nil, general, LyriaDefault.Name},
		{"unknown adapter follows the general rules", "other_text", nil, general, "general-v3"},
		{"general scope", GeneralScope, nil, general, "general-v3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := Resolve(c.adapter, c.own, c.general).Name; got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestLyriaDefaultRender(t *testing.T) {
	t.Parallel()
	if bad := UnknownPlaceholders(LyriaDefault.SystemPrompt + "\n" + LyriaDefault.UserPrompt); len(bad) > 0 {
		t.Fatalf("Lyria default uses unknown placeholders: %v", bad)
	}
	a := questionnaire.Answers{RecipientName: "Siti", RecipientNickname: "Mama", Voice: questionnaire.VoiceMale,
		Language: questionnaire.LanguageID, Message: "terima kasih"}
	h := Hints{Genre: "emotional ballad, piano and strings, slow tempo", Mood: "Mid tempo, soft and intimate.", GenreName: "Pop Balada"}
	sys, user := Render(LyriaDefault, a, h)

	for _, want := range []string{
		"Lagu Pop Balada yang utuh dan dinyanyikan penuh", // genre first, as the Lyria guide asks
		"Nuansa dari pilihan pelanggan: emotional ballad, piano and strings, slow tempo, Mid tempo, soft and intimate, male vocal",
		"Vokal utama pria", "heartfelt pop, 112 BPM", "[0:52 - 1:26] Chorus", "Bahasa lirik: Bahasa Indonesia",
		"Batasan:", // safety block in the song language
	} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
	if strings.Contains(sys, "Safety rules") || strings.Contains(sys, "{{") {
		t.Errorf("system prompt has the English safety block or a raw placeholder:\n%s", sys)
	}
	// Lyria sings words from its prompt: no technical terms, and nothing that asks for dragged syllables.
	for _, banned := range []string{"AI", "prompt", "server", "model", "dipanjangkan", "Jika "} {
		if strings.Contains(sys, banned) {
			t.Errorf("Lyria prompt contains %q:\n%s", banned, sys)
		}
	}
	if !strings.Contains(user, "Nama: Siti, panggilan: Mama") || !strings.Contains(user, "Pesan dari hati: terima kasih") {
		t.Errorf("user prompt missing answers:\n%s", user)
	}
}

func TestRenderGeneralKeepsEnglishRules(t *testing.T) {
	t.Parallel()
	sys, _ := Render(Default, questionnaire.Answers{Voice: questionnaire.VoiceMale}, Hints{})
	if !strings.Contains(sys, "Safety rules") || !strings.Contains(sys, "vocal type (male)") {
		t.Fatalf("general prompt changed:\n%s", sys)
	}
}

func TestActivateIsPerScope(t *testing.T) {
	t.Parallel()
	svc, m, _ := newSvc()
	ctx := context.Background()
	in := validInput()
	in.Activate = true
	general, err := svc.Create(ctx, "a", in)
	if err != nil {
		t.Fatal(err)
	}
	in.AdapterType = string(aiprovider.AdapterLyriaSong)
	lyria, err := svc.Create(ctx, "a", in)
	if err != nil {
		t.Fatal(err)
	}
	if !m.rows[general.ID].IsActive || !m.rows[lyria.ID].IsActive {
		t.Fatal("activating a Lyria version must not turn the general version off")
	}

	list, _ := svc.List(ctx)
	byScope := map[string]ScopeOutput{}
	for _, s := range list.Scopes {
		byScope[s.AdapterType] = s
	}
	if len(list.Scopes) != len(Scopes) || byScope[lyria.AdapterType].DefaultInUse || byScope[GeneralScope].DefaultInUse {
		t.Fatalf("scopes: %+v", list.Scopes)
	}
	mm := byScope[string(aiprovider.AdapterMiniMaxText)]
	if !mm.DefaultInUse || mm.Default.IsActive {
		t.Fatalf("MiniMax without a version of its own uses the general version, not its default: %+v", mm)
	}

	if err := svc.UseDefault(ctx, "a", lyria.AdapterType); err != nil {
		t.Fatal(err)
	}
	if m.rows[lyria.ID].IsActive || !m.rows[general.ID].IsActive {
		t.Fatal("use-default must only touch its own scope")
	}
	if list, _ = svc.List(ctx); !list.Scopes[len(list.Scopes)-1].Default.IsActive {
		t.Fatal("the Lyria built-in default should now be in use")
	}
}

func TestCreateRejectsUnknownAdapter(t *testing.T) {
	t.Parallel()
	svc, _, _ := newSvc()
	in := validInput()
	in.AdapterType = "minimax_music"
	if _, err := svc.Create(context.Background(), "a", in); err == nil {
		t.Fatal("a music-only adapter has no prompt scope")
	}
	if err := svc.UseDefault(context.Background(), "a", "nope"); err == nil {
		t.Fatal("use-default with an unknown adapter must fail")
	}
}
