// Package sampleassign gives a playground sample to one customer. The customer gets a song they own,
// already unlocked, with a paid order of Rp0, so it shows in their songs and can be sent as a gift.
// Everything is written in one transaction, and a sample can be given only once.
package sampleassign

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/audit"
	"github.com/yourorg/music-api/internal/module/payment"
	"github.com/yourorg/music-api/internal/module/playground"
	"github.com/yourorg/music-api/internal/module/song"
	"github.com/yourorg/music-api/internal/module/user"
)

// Service assigns samples. It opens its own transaction and builds each repository on it, so the
// claim, song, order and audit row either all land or none does.
type Service struct {
	db    *gorm.DB
	now   func() time.Time
	newID func() string
}

// NewService wraps db.
func NewService(db *gorm.DB) *Service {
	return &Service{db: db, now: func() time.Time { return time.Now().UTC() }, newID: uuid.NewString}
}

// Output is the result of one assignment.
type Output struct {
	SampleID  string `json:"sample_id"`
	SongID    string `json:"song_id"`
	OrderID   string `json:"order_id"`
	UserID    string `json:"user_id"`
	UserEmail string `json:"user_email"`
}

// Assign gives sampleID to the customer with email. adminID is recorded in the audit log.
func (s *Service) Assign(ctx context.Context, adminID, sampleID, email string) (Output, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var out Output
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		u, err := user.NewGormRepository(tx).GetByEmail(ctx, email)
		if errors.Is(err, user.ErrNotFound) {
			return apperror.NotFound("Pengguna dengan email itu tidak ditemukan.")
		}
		if err != nil {
			return apperror.Internal(err)
		}

		samples := playground.NewGormRepository(tx)
		sample, err := samples.Get(ctx, sampleID)
		if errors.Is(err, playground.ErrNotFound) {
			return apperror.NotFound("Sampel tidak ditemukan.")
		}
		if err != nil {
			return apperror.Internal(err)
		}
		if sample.AssignedUserID != "" {
			return apperror.Conflict("Sampel ini sudah diberikan ke pengguna lain.")
		}

		now := s.now()
		songID := s.newID()
		claimed, err := samples.ClaimForUser(ctx, sampleID, u.ID, songID, now)
		if err != nil {
			return apperror.Internal(err)
		}
		if !claimed {
			return apperror.Conflict("Sampel ini sudah diberikan ke pengguna lain.")
		}

		songs := song.NewGormRepository(tx)
		job, err := songs.CreateJob(ctx, song.Job{
			UserID: u.ID, Status: song.JobCompleted, Attempt: 1, StartedAt: &now, FinishedAt: &now,
		})
		if err != nil {
			return apperror.Internal(err)
		}
		if err := songs.CreateSong(ctx, song.Song{
			ID: songID, JobID: job.ID, OwnerUserID: u.ID,
			Title: sample.Title, Lyrics: sample.Lyrics, StylePrompt: sample.StylePrompt,
			FullAudioKey: sample.AudioKey, PreviewAudioKey: sample.AudioKey,
			DurationSec: sample.DurationSec, PreviewDurationSec: sample.DurationSec,
			IsUnlocked: true, UnlockedAt: &now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return apperror.Internal(err)
		}

		orderID := s.newID()
		if err := payment.NewGormRepository(tx).Create(ctx, payment.Order{
			ID: orderID, InvoiceNumber: "ADM-" + strings.ToUpper(orderID[:8]),
			UserID: u.ID, SongID: songID, Gateway: "ADMIN", Amount: 0, NormalPrice: 0, SalePrice: 0,
			Currency: "IDR", Status: payment.StatusPaid, PaymentMethod: "ADMIN", PaidAt: &now,
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return apperror.Internal(err)
		}

		if err := audit.NewGormRecorder(tx).Record(ctx, audit.Entry{
			ActorType: "admin", ActorID: adminID, Action: "playground_song.assign",
			EntityType: "playground_song", EntityID: sampleID,
			Diff: map[string]any{"user_id": u.ID, "song_id": songID, "order_id": orderID},
		}); err != nil {
			return apperror.Internal(err)
		}

		out = Output{SampleID: sampleID, SongID: songID, OrderID: orderID, UserID: u.ID, UserEmail: u.Email}
		return nil
	})
	if err != nil {
		return Output{}, err
	}
	return out, nil
}
