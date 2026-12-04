package generation

import (
	"context"
	"fmt"

	"github.com/yourorg/music-api/internal/module/aiprovider"
	"github.com/yourorg/music-api/internal/module/prompt"
	"github.com/yourorg/music-api/internal/module/questionnaire"
)

// LyricsTester runs one lyrics & style (or music) call for the admin prompt playground, on the same
// provider and with the same voice fix-up and output checks as the pipeline, but without retries or a job.
type LyricsTester struct {
	provs    Providers
	registry *aiprovider.Registry
}

// NewLyricsTester builds the tester.
func NewLyricsTester(provs Providers, registry *aiprovider.Registry) *LyricsTester {
	return &LyricsTester{provs: provs, registry: registry}
}

// pick returns the provider the admin chose by id (active or not), or the active one when id is empty.
func (t *LyricsTester) pick(ctx context.Context, c aiprovider.Category, id string) (ResolvedProvider, error) {
	if id == "" {
		return t.provs.Active(ctx, c)
	}
	return t.provs.ByID(ctx, c, id)
}

// TestLyrics implements prompt.LyricsTester.
func (t *LyricsTester) TestLyrics(ctx context.Context, providerID string, req aiprovider.LyricsStyleRequest, voice questionnaire.Voice) (aiprovider.LyricsStyleResult, prompt.TesterInfo, error) {
	prov, err := t.pick(ctx, aiprovider.CategoryLyricsStyle, providerID)
	if err != nil {
		return aiprovider.LyricsStyleResult{}, prompt.TesterInfo{}, fmt.Errorf("%w: %w", prompt.ErrNoProvider, err)
	}
	info := prompt.TesterInfo{Provider: prov.Name, Model: prov.Config.Model}
	adapter, err := t.registry.LyricsStyle(prov.AdapterType)
	if err != nil {
		return aiprovider.LyricsStyleResult{}, info, fmt.Errorf("%w: %w", prompt.ErrNoProvider, err)
	}
	res, err := adapter.GenerateLyricsStyle(ctx, req, prov.Config)
	if err != nil {
		return res, info, err
	}
	// Same gate as the pipeline, so a reply production would reject (and retry) shows up as a failure
	// here, with the raw reply kept for the admin, instead of looking like a good result.
	if err := checkLyricsOutput(string(prov.AdapterType), res, req.Language); err != nil {
		return res, info, err
	}
	return applyVoice(res, voice), info, nil
}

// TestMusic implements prompt.LyricsTester: one music call, no retries, no storage.
func (t *LyricsTester) TestMusic(ctx context.Context, providerID string, req aiprovider.MusicRequest) (aiprovider.MusicResult, prompt.TesterInfo, error) {
	prov, err := t.pick(ctx, aiprovider.CategoryMusic, providerID)
	if err != nil {
		return aiprovider.MusicResult{}, prompt.TesterInfo{}, fmt.Errorf("%w: %w", prompt.ErrNoMusicProvider, err)
	}
	info := prompt.TesterInfo{Provider: prov.Name, Model: prov.Config.Model}
	adapter, err := t.registry.Music(prov.AdapterType)
	if err != nil {
		return aiprovider.MusicResult{}, info, fmt.Errorf("%w: %w", prompt.ErrNoMusicProvider, err)
	}
	res, err := adapter.GenerateMusic(ctx, req, prov.Config)
	return res, info, err
}

var _ prompt.LyricsTester = (*LyricsTester)(nil)
