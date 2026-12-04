package prompt

import (
	"strings"

	"github.com/yourorg/music-api/internal/module/questionnaire"
)

// SongTitle is the title for a song rendered without the title in the AI reply (Lyria writes no
// title): "Untuk <nama>", using the nickname when there is one.
func SongTitle(a questionnaire.Answers) string {
	name := strings.TrimSpace(a.RecipientNickname)
	if name == "" {
		name = strings.TrimSpace(a.RecipientName)
	}
	if name == "" {
		if a.Language == questionnaire.LanguageEN {
			return "A Special Song"
		}
		return "Lagu Spesial"
	}
	title := "Untuk " + name
	if a.Language == questionnaire.LanguageEN {
		title = "For " + name
	}
	if r := []rune(title); len(r) > 255 {
		title = string(r[:255])
	}
	return title
}

// SongStyle builds the style prompt from the answers: the genre and mood hints from master data
// plus the customer's vocal choice. Used when the AI reply has no style (Lyria).
func SongStyle(a questionnaire.Answers, h Hints) string {
	var parts []string
	for _, s := range []string{h.Genre, h.Mood} {
		// Hints are written as sentences ("... soft and intimate."): drop the closing period so the
		// parts join into one clean comma-separated list.
		if s = strings.TrimRight(strings.TrimSpace(s), ". "); s != "" {
			parts = append(parts, s)
		}
	}
	switch a.Voice {
	case questionnaire.VoiceMale:
		parts = append(parts, "male vocal")
	case questionnaire.VoiceFemale:
		parts = append(parts, "female vocal")
	}
	if len(parts) == 0 {
		return "warm pop ballad, heartfelt"
	}
	return strings.Join(parts, ", ")
}
