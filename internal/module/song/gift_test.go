package song_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/yourorg/music-api/internal/module/song"
)

func TestGiftAudio_ForbiddenWhenLocked(t *testing.T) {
	t.Parallel()
	f := newFixture()
	job, _ := f.svc.CreateJob(context.Background(), f.v, song.CreateSongJobInput{QuestionnaireID: f.qID})
	s := f.repo.finish(job.ID, false)
	if _, _, err := f.svc.GiftAudio(context.Background(), s.ID); status(err) != http.StatusForbidden {
		t.Fatalf("locked song: want 403, got %v", err)
	}
}

func TestGiftAudio_ReturnsBytesWhenUnlocked(t *testing.T) {
	t.Parallel()
	f := newFixture()
	job, _ := f.svc.CreateJob(context.Background(), f.v, song.CreateSongJobInput{QuestionnaireID: f.qID})
	s := f.repo.finish(job.ID, true)
	data, sg, err := f.svc.GiftAudio(context.Background(), s.ID)
	if err != nil || !strings.HasPrefix(string(data), "MP3:") || sg.ID != s.ID {
		t.Fatalf("GiftAudio = (%q, %+v, %v)", data, sg, err)
	}
}

func TestGiftAudio_NotFound(t *testing.T) {
	t.Parallel()
	f := newFixture()
	if _, _, err := f.svc.GiftAudio(context.Background(), uuid.NewString()); status(err) != http.StatusNotFound {
		t.Fatalf("unknown song: want 404, got %v", err)
	}
}

func TestGiftSong_ReturnsFullLyricsForAnyVisitor(t *testing.T) {
	t.Parallel()
	f := newFixture()
	job, _ := f.svc.CreateJob(context.Background(), f.v, song.CreateSongJobInput{QuestionnaireID: f.qID})
	s := f.repo.finish(job.ID, true)
	got, err := f.svc.GiftSong(context.Background(), s.ID)
	if err != nil || got.Title != "Untuk Nadia" || !strings.Contains(got.Lyrics, "[Bridge]") {
		t.Fatalf("GiftSong = %+v, %v", got, err)
	}
	if _, err := f.svc.GiftSong(context.Background(), uuid.NewString()); status(err) != http.StatusNotFound {
		t.Fatalf("unknown song: want 404, got %v", err)
	}
}
