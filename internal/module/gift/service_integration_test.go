//go:build integration

// The whole gift flow on the real SQL repository, inside a rolled-back transaction:
// go test -tags integration ./internal/module/gift/
package gift

import (
	"context"
	"net/http"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/yourorg/music-api/internal/module/song"
)

func TestService_FullFlowOnSQL(t *testing.T) {
	withTx(t, func(ctx context.Context, tx *gorm.DB) {
		now := time.Now().UTC()
		const songID, buyer, other = "sql-song-1", "sql-buyer", "sql-other"
		if err := tx.Exec("INSERT INTO song (id, title, is_unlocked, created_at, updated_at) VALUES (?, ?, ?, ?, ?)",
			songID, "Untuk Nadia", true, now, now).Error; err != nil {
			t.Fatal(err)
		}
		if err := tx.Exec("INSERT INTO payment_order (id, user_id, song_id, status, paid_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			"sql-order-1", buyer, songID, "paid", now, now, now).Error; err != nil {
			t.Fatal(err)
		}
		songs := fakeSongs{songs: map[string]song.Song{songID: {ID: songID, Title: "Untuk Nadia", Lyrics: "[Bridge]\ntiga", IsUnlocked: true}}}
		svc := NewService(NewGormRepository(tx), songs, NewCookieSigner("sql-master", AccessTTL)).WithAnimations(NewGormRepository(tx))

		out, err := svc.Create(ctx, buyer, songID)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if _, err := svc.ImportDefaultAnimations(ctx); err != nil {
			t.Fatalf("ImportDefaultAnimations: %v", err)
		}
		if _, err := svc.SetPassCode(ctx, buyer, out.ID, "ab2c3", "gift_box"); err != nil {
			t.Fatalf("SetPassCode: %v", err)
		}
		access, err := svc.Open(ctx, out.Token, "AB2C3")
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		g, err := svc.Authenticate(ctx, out.Token, access)
		if err != nil {
			t.Fatalf("Authenticate: %v", err)
		}
		if s, err := svc.Song(ctx, g); err != nil || s.Title != "Untuk Nadia" {
			t.Fatalf("Song = %+v, %v", s, err)
		}
		list, err := svc.List(ctx, buyer)
		if err != nil || len(list.Songs) != 1 || list.Songs[0].Gift == nil || list.Songs[0].Gift.OpenedCount != 1 {
			t.Fatalf("List = %+v, %v", list, err)
		}
		if _, err := svc.Create(ctx, other, songID); status(err) != http.StatusForbidden {
			t.Fatalf("another buyer on a song they did not buy: want 403, got %v", err)
		}
		if _, err := svc.Revoke(ctx, buyer, out.ID); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
		if _, err := svc.Authenticate(ctx, out.Token, access); status(err) != http.StatusNotFound {
			t.Fatalf("revoked gift on SQL: want 404, got %v", err)
		}
	})
}
