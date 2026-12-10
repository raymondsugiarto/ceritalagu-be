//go:build integration

// Runs the gift SQL against the local PostgreSQL from config/resources inside a transaction that is
// always rolled back: go test -tags integration ./internal/module/gift/
package gift

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/yourorg/music-api/config"
	"github.com/yourorg/music-api/internal/database"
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
	defer database.Close(gdb)
	err = gdb.Transaction(func(tx *gorm.DB) error {
		fn(ctx, tx)
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatal(err)
	}
}

func newGift(id, userID, songID, token string, now time.Time) Gift {
	return Gift{ID: id, UserID: userID, SongID: songID, PaymentOrderID: "po-" + id, Token: token,
		PassCodeHash: "hash", PassCodeVersion: 1, Status: StatusActive, CreatedAt: now, UpdatedAt: now}
}

func TestRepo_CreateAndGetByToken(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		repo := NewGormRepository(tx)
		now := time.Now().UTC()
		if err := repo.Create(ctx, newGift("g1", "u1", "s1", "tok-1", now)); err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetByToken(ctx, "tok-1")
		if err != nil || got.ID != "g1" || got.SongID != "s1" || got.PassCodeVersion != 1 {
			t.Fatalf("GetByToken = %+v, %v", got, err)
		}
		if _, err := repo.GetByToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing token err = %v, want ErrNotFound", err)
		}
	})
}

func TestRepo_FindByUserSong_IgnoresDeleted(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		repo := NewGormRepository(tx)
		now := time.Now().UTC()
		if err := repo.Create(ctx, newGift("g1", "u1", "s1", "tok-1", now)); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := repo.FindByUserSong(ctx, "u1", "s1"); err != nil || !ok {
			t.Fatalf("FindByUserSong before delete ok=%v err=%v", ok, err)
		}
		if err := tx.Exec("UPDATE gift SET deleted_at = now() WHERE id = ?", "g1").Error; err != nil {
			t.Fatal(err)
		}
		if _, ok, err := repo.FindByUserSong(ctx, "u1", "s1"); err != nil || ok {
			t.Fatalf("FindByUserSong after delete ok=%v err=%v, want false", ok, err)
		}
	})
}

func TestRepo_PaidSongsForUser_OnlyPaidAndUnlocked(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		repo := NewGormRepository(tx)
		now := time.Now().UTC()
		// Two unlocked songs, one locked song.
		for _, s := range []struct {
			id, title string
			unlocked  bool
		}{{"s-paid", "Lagu A", true}, {"s-other", "Lagu B", true}, {"s-locked", "Lagu C", false}} {
			if err := tx.Exec("INSERT INTO song (id, title, is_unlocked, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
				s.id, s.title, s.unlocked, now, now).Error; err != nil {
				t.Fatal(err)
			}
		}
		// Paid order for s-paid, pending order for s-other, paid order for the locked song, and a paid
		// order owned by someone else.
		orders := []struct{ id, user, song, status string }{
			{"o1", "u1", "s-paid", "paid"},
			{"o2", "u1", "s-other", "pending"},
			{"o3", "u1", "s-locked", "paid"},
			{"o4", "u2", "s-other", "paid"},
		}
		for _, o := range orders {
			if err := tx.Exec("INSERT INTO payment_order (id, user_id, song_id, status, paid_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
				o.id, o.user, o.song, o.status, now, now, now).Error; err != nil {
				t.Fatal(err)
			}
		}
		got, err := repo.PaidSongsForUser(ctx, "u1")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].SongID != "s-paid" || got[0].Title != "Lagu A" || got[0].PaymentOrderID != "o1" {
			t.Fatalf("PaidSongsForUser = %+v, want only s-paid", got)
		}
	})
}

func TestRepo_RecordWrongAttemptIsAtomicAndLocksAtFive(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		repo := NewGormRepository(tx)
		now := time.Now().UTC()
		if err := repo.Create(ctx, newGift("g1", "u1", "s1", "tok-w", now)); err != nil {
			t.Fatal(err)
		}
		var g Gift
		for i := 1; i <= 4; i++ {
			var err error
			g, err = repo.RecordWrongAttempt(ctx, "g1", now, 5, lockDuration)
			if err != nil || g.FailedAttempts != i || g.LockedUntil != nil {
				t.Fatalf("attempt %d: failed=%d locked=%v err=%v", i, g.FailedAttempts, g.LockedUntil, err)
			}
		}
		g, err := repo.RecordWrongAttempt(ctx, "g1", now, 5, lockDuration)
		if err != nil || g.FailedAttempts != 5 || g.LockedUntil == nil || !g.LockedUntil.After(now) {
			t.Fatalf("5th attempt should lock: failed=%d locked=%v err=%v", g.FailedAttempts, g.LockedUntil, err)
		}
		// The counter keeps counting while locked; a sixth wrong guess is still recorded.
		g, _ = repo.RecordWrongAttempt(ctx, "g1", now, 5, lockDuration)
		if g.FailedAttempts != 6 {
			t.Fatalf("counter reset while locked: %d", g.FailedAttempts)
		}
	})
}
