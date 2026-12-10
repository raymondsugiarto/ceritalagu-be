//go:build integration

// Runs the assignment against the local PostgreSQL inside a transaction that is always rolled back:
// go test -tags integration ./internal/module/sampleassign/
package sampleassign

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/yourorg/music-api/config"
	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/database"
	"github.com/yourorg/music-api/internal/module/payment"
	"github.com/yourorg/music-api/internal/module/playground"
	"github.com/yourorg/music-api/internal/module/song"
)

var errRollback = errors.New("rollback")

func withTx(t *testing.T, fn func(ctx context.Context, tx *gorm.DB)) {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Skip("no config:", err)
	}
	ctx := context.Background()
	gdb, err := database.Open(ctx, cfg.Database.Main, "")
	if err != nil {
		t.Skip("no database:", err)
	}
	err = gdb.Transaction(func(tx *gorm.DB) error {
		fn(ctx, tx)
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
}

func seedUser(t *testing.T, ctx context.Context, tx *gorm.DB, email string) string {
	t.Helper()
	id := uuid.NewString()
	if err := tx.WithContext(ctx).Exec(`INSERT INTO "user" (id, email) VALUES (?, ?)`, id, email).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func seedSample(t *testing.T, ctx context.Context, tx *gorm.DB) string {
	t.Helper()
	id := uuid.NewString()
	now := time.Now().UTC()
	if err := playground.NewGormRepository(tx).Create(ctx, playground.Song{
		ID: id, Title: "Sampel", Lyrics: "[Verse]\nla", AudioKey: "playground/" + id + ".mp3", Format: "mp3",
		DurationSec: 120, CreatedByAdminID: "admin-1", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAssignGivesSampleOnceAsPaidFreeSong(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		email := "penerima-" + uuid.NewString()[:8] + "@example.test"
		userID := seedUser(t, ctx, tx, email)
		sampleID := seedSample(t, ctx, tx)
		svc := NewService(tx)

		out, err := svc.Assign(ctx, "admin-1", sampleID, "  "+email+" ")
		if err != nil {
			t.Fatalf("assign: %v", err)
		}
		if out.UserID != userID || out.UserEmail != email {
			t.Fatalf("output = %+v", out)
		}

		sg, err := song.NewGormRepository(tx).GetSong(ctx, out.SongID)
		if err != nil {
			t.Fatal(err)
		}
		if sg.OwnerUserID != userID || !sg.IsUnlocked || sg.FullAudioKey == "" || sg.Title != "Sampel" {
			t.Fatalf("song = %+v", sg)
		}

		o, err := payment.NewGormRepository(tx).Get(ctx, out.OrderID)
		if err != nil {
			t.Fatal(err)
		}
		if o.Status != payment.StatusPaid || o.Amount != 0 || o.UserID != userID || o.SongID != out.SongID {
			t.Fatalf("order = %+v", o)
		}

		got, err := playground.NewGormRepository(tx).Get(ctx, sampleID)
		if err != nil {
			t.Fatal(err)
		}
		if got.AssignedUserID != userID || got.AssignedSongID != out.SongID {
			t.Fatalf("sample not marked as assigned: %+v", got)
		}

		listed, _, err := playground.NewGormRepository(tx).List(ctx, playground.ListParams{Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, l := range listed {
			if l.ID == sampleID {
				found = l.AssignedUserEmail == email
			}
		}
		if !found {
			t.Fatal("admin list should show the assigned customer's email")
		}

		_, err = svc.Assign(ctx, "admin-1", sampleID, email)
		var ae *apperror.Error
		if !errors.As(err, &ae) || ae.Code != apperror.CodeConflict {
			t.Fatalf("second assign should conflict, got %v", err)
		}
	})
}

func TestAssignUnknownEmailOrSampleChangesNothing(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		sampleID := seedSample(t, ctx, tx)
		svc := NewService(tx)

		if _, err := svc.Assign(ctx, "admin-1", sampleID, "tidak-ada-"+uuid.NewString()[:8]+"@example.test"); err == nil {
			t.Fatal("unknown email should fail")
		}
		if _, err := svc.Assign(ctx, "admin-1", uuid.NewString(), "x@example.test"); err == nil {
			t.Fatal("unknown sample should fail")
		}
		got, err := playground.NewGormRepository(tx).Get(ctx, sampleID)
		if err != nil {
			t.Fatal(err)
		}
		if got.AssignedUserID != "" {
			t.Fatalf("failed assignment must not claim the sample: %+v", got)
		}
	})
}
