package generation

import (
	"fmt"

	"github.com/yourorg/music-api/internal/inputguard"
	"github.com/yourorg/music-api/internal/module/aiprovider"
)

// checkLyricsOutput is the one gate every lyrics & style reply passes before anyone sees it: the
// pipeline (which retries on failure) and the admin playground (which shows the failure) both call
// it, so the playground judges a prompt the same way production does. lang is "id" or "en".
// Failures are KindInvalidOutput, so they are retryable.
func checkLyricsOutput(provider string, res aiprovider.LyricsStyleResult, lang string) error {
	// Never ship a title or lyrics that leak the technology behind the product or carry harmful
	// content (e.g. a prompt injection that slipped past inputguard).
	if viol, bad := inputguard.CheckOutput(res.Title + "\n" + res.Lyrics); bad {
		return &aiprovider.Error{Kind: aiprovider.KindInvalidOutput, Provider: provider,
			Message: fmt.Sprintf("lyrics failed safety check (%s near %q)", viol.Category, viol.Match)}
	}
	// The model sometimes drifts into another language or script mid-song.
	if err := aiprovider.CheckLyricsLanguage(provider, res.Lyrics, lang); err != nil {
		return err
	}
	if res.Music != nil {
		// The provider sang the song in the same call (Lyria): the audio is already paid for, the
		// title and style come from the answers, and the section tags are derived from the audio.
		return nil
	}
	if err := aiprovider.CheckTitleLanguage(provider, res.Title); err != nil {
		return err
	}
	if err := aiprovider.CheckStylePromptLanguage(provider, res.StylePrompt); err != nil {
		return err
	}
	if err := aiprovider.CheckLyricsComplete(provider, res.Lyrics); err != nil {
		return err
	}
	return aiprovider.CheckLyricsStructure(provider, res.Lyrics)
}
