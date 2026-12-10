package gift

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/song"
)

func init() { passCodeCost = bcrypt.MinCost } // keep tests fast; production uses DefaultCost

// fakeRepo is an in-memory Repository.
type fakeRepo struct {
	gifts map[string]Gift
	paid  map[string][]PurchasedSong // by user ID
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{gifts: map[string]Gift{}, paid: map[string][]PurchasedSong{}}
}

func (r *fakeRepo) Create(_ context.Context, g Gift) error { r.gifts[g.ID] = g; return nil }
func (r *fakeRepo) GetByID(_ context.Context, id string) (Gift, error) {
	g, ok := r.gifts[id]
	if !ok {
		return Gift{}, ErrNotFound
	}
	return g, nil
}
func (r *fakeRepo) GetByToken(_ context.Context, token string) (Gift, error) {
	for _, g := range r.gifts {
		if g.Token == token {
			return g, nil
		}
	}
	return Gift{}, ErrNotFound
}
func (r *fakeRepo) FindByUserSong(_ context.Context, userID, songID string) (Gift, bool, error) {
	var found Gift
	ok := false
	for _, g := range r.gifts {
		if g.UserID == userID && g.SongID == songID && (!ok || g.CreatedAt.After(found.CreatedAt)) {
			found, ok = g, true
		}
	}
	return found, ok, nil
}
func (r *fakeRepo) ListByUser(_ context.Context, userID string) ([]Gift, error) {
	var out []Gift
	for _, g := range r.gifts {
		if g.UserID == userID {
			out = append(out, g)
		}
	}
	return out, nil
}
func (r *fakeRepo) Update(_ context.Context, g Gift) error { r.gifts[g.ID] = g; return nil }
func (r *fakeRepo) RecordWrongAttempt(_ context.Context, id string, now time.Time, max int, lockFor time.Duration) (Gift, error) {
	g, ok := r.gifts[id]
	if !ok {
		return Gift{}, ErrNotFound
	}
	g.FailedAttempts++
	g.UpdatedAt = now
	if g.FailedAttempts >= max {
		until := now.Add(lockFor)
		g.LockedUntil = &until
	}
	r.gifts[id] = g
	return g, nil
}
func (r *fakeRepo) PaidSongsForUser(_ context.Context, userID string) ([]PurchasedSong, error) {
	return r.paid[userID], nil
}

// fakeSongs is an in-memory SongReader.
type fakeSongs struct{ songs map[string]song.Song }

func (f fakeSongs) GiftSong(_ context.Context, id string) (song.Song, error) {
	s, ok := f.songs[id]
	if !ok {
		return song.Song{}, apperror.NotFound("song not found")
	}
	return s, nil
}
func (f fakeSongs) GiftAudio(ctx context.Context, id string) ([]byte, song.Song, error) {
	s, err := f.GiftSong(ctx, id)
	if err != nil {
		return nil, song.Song{}, err
	}
	if !s.IsUnlocked {
		return nil, song.Song{}, apperror.Forbidden("locked")
	}
	return []byte("MP3"), s, nil
}

type fixture struct {
	repo       *fakeRepo
	animations *fakeAnimations
	svc        *Service
	now        time.Time
	buyer      string
	song       string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{repo: newFakeRepo(), now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), buyer: "buyer-1", song: "song-1"}
	f.repo.paid[f.buyer] = []PurchasedSong{{SongID: f.song, Title: "Untuk Nadia", PaymentOrderID: "order-1", PaidAt: f.now}}
	songs := fakeSongs{songs: map[string]song.Song{f.song: {ID: f.song, Title: "Untuk Nadia", Lyrics: "[Bridge]\ntiga", IsUnlocked: true}}}
	signer := NewCookieSigner("master", AccessTTL)
	f.animations = newFakeAnimations()
	f.svc = NewService(f.repo, songs, signer).WithAnimations(f.animations)
	f.svc.now = func() time.Time { return f.now }
	return f
}

// fakeAnimations is an in-memory animation master list with the three starter animations.
type fakeAnimations struct{ rows map[string]Animation }

func newFakeAnimations() *fakeAnimations {
	f := &fakeAnimations{rows: map[string]Animation{}}
	for _, a := range DefaultAnimations() {
		a.ID = "anim-" + a.Code
		f.rows[a.Code] = a
	}
	return f
}

func (f *fakeAnimations) ListAnimations(_ context.Context, activeOnly bool) ([]Animation, error) {
	var out []Animation
	for _, a := range f.rows {
		if !activeOnly || a.IsActive {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeAnimations) AnimationByCode(_ context.Context, code string) (Animation, error) {
	a, ok := f.rows[code]
	if !ok {
		return Animation{}, ErrAnimationNotFound
	}
	return a, nil
}

func (f *fakeAnimations) AnimationByID(_ context.Context, id string) (Animation, error) {
	for _, a := range f.rows {
		if a.ID == id {
			return a, nil
		}
	}
	return Animation{}, ErrAnimationNotFound
}

func (f *fakeAnimations) CreateAnimation(_ context.Context, a Animation) error {
	f.rows[a.Code] = a
	return nil
}

func (f *fakeAnimations) UpdateAnimation(_ context.Context, a Animation) error {
	if _, ok := f.rows[a.Code]; !ok {
		return ErrAnimationNotFound
	}
	f.rows[a.Code] = a
	return nil
}

// makeGift creates a gift for the fixture's buyer and song with the given pass code.
func (f *fixture) makeGift(t *testing.T, code string) GiftOutput {
	t.Helper()
	ctx := context.Background()
	out, err := f.svc.Create(ctx, f.buyer, f.song)
	if err != nil {
		t.Fatal(err)
	}
	out, err = f.svc.SetPassCode(ctx, f.buyer, out.ID, code, "envelope")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func status(err error) int {
	var ae *apperror.Error
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

func TestCreate_RejectsUnpaidAndOtherUsersSong(t *testing.T) {
	f := newFixture(t)
	if _, err := f.svc.Create(context.Background(), f.buyer, "song-not-bought"); status(err) != http.StatusForbidden {
		t.Fatalf("unpaid song: want 403, got %v", err)
	}
	if len(f.repo.gifts) != 0 {
		t.Fatal("gift row created for an unpaid song")
	}
	if _, err := f.svc.Create(context.Background(), "someone-else", f.song); status(err) != http.StatusForbidden {
		t.Fatalf("other user's song: want 403, got %v", err)
	}
}

func TestCreate_IdempotentReturnsExisting(t *testing.T) {
	f := newFixture(t)
	a, err := f.svc.Create(context.Background(), f.buyer, f.song)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.svc.Create(context.Background(), f.buyer, f.song)
	if err != nil || a.ID != b.ID {
		t.Fatalf("second Create gave %q (%v), want %q", b.ID, err, a.ID)
	}
}

func TestSetPassCode_RejectsInvalid(t *testing.T) {
	f := newFixture(t)
	out, _ := f.svc.Create(context.Background(), f.buyer, f.song)
	for _, bad := range []string{"AB0C3", "ABCD", "ABCDEF", "AB C3"} {
		if _, err := f.svc.SetPassCode(context.Background(), f.buyer, out.ID, bad, "envelope"); status(err) != http.StatusBadRequest {
			t.Errorf("SetPassCode(%q): want 400, got %v", bad, err)
		}
	}
}

func TestSetPassCode_NormalizesAndBumpsVersion(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "ab2c3")
	g, _ := f.repo.GetByID(context.Background(), out.ID)
	if g.PassCodeVersion != 2 { // Create sets 1, the first SetPassCode bumps it to 2
		t.Fatalf("PassCodeVersion = %d, want 2", g.PassCodeVersion)
	}
	if !out.HasPassCode {
		t.Fatal("HasPassCode false after SetPassCode")
	}
}

func TestOpen_CorrectCodeIssuesAccess(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	tok, err := f.svc.Open(context.Background(), out.Token, " ab2c3 ")
	if err != nil || tok == "" {
		t.Fatalf("Open with correct code: %v", err)
	}
	g, _ := f.repo.GetByID(context.Background(), out.ID)
	if g.OpenedCount != 1 || g.LastOpenedAt == nil {
		t.Fatalf("open not recorded: %+v", g)
	}
}

func TestOpen_LocksAfterFiveWrongCodes(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	ctx := context.Background()
	for i := 1; i <= 4; i++ {
		_, err := f.svc.Open(ctx, out.Token, "ZZ9ZZ")
		if status(err) != http.StatusUnauthorized {
			t.Fatalf("wrong attempt %d: want 401, got %v", i, err)
		}
	}
	if _, err := f.svc.Open(ctx, out.Token, "ZZ9ZZ"); status(err) != http.StatusTooManyRequests {
		t.Fatalf("5th wrong attempt: want 429 lock, got %v", err)
	}
	if _, err := f.svc.Open(ctx, out.Token, "AB2C3"); status(err) != http.StatusTooManyRequests {
		t.Fatalf("correct code while locked: want 429, got %v", err)
	}
	// After the lock expires, the right code works again.
	f.now = f.now.Add(lockDuration + time.Second)
	if _, err := f.svc.Open(ctx, out.Token, "AB2C3"); err != nil {
		t.Fatalf("correct code after lock expiry: %v", err)
	}
}

func TestAuthenticate_RejectsOldPassCodeVersion(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	ctx := context.Background()
	tok, err := f.svc.Open(ctx, out.Token, "AB2C3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, out.Token, tok); err != nil {
		t.Fatalf("valid cookie rejected: %v", err)
	}
	if _, err := f.svc.SetPassCode(ctx, f.buyer, out.ID, "QW7ER", "envelope"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, out.Token, tok); status(err) != http.StatusUnauthorized {
		t.Fatalf("old-version cookie after code change: want 401, got %v", err)
	}
}

func TestRecipientRoutes_RevokedReturns404(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	ctx := context.Background()
	tok, _ := f.svc.Open(ctx, out.Token, "AB2C3")
	if _, err := f.svc.Revoke(ctx, f.buyer, out.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Authenticate(ctx, out.Token, tok); status(err) != http.StatusNotFound {
		t.Fatalf("revoked gift with valid cookie: want 404, got %v", err)
	}
	if _, err := f.svc.Open(ctx, out.Token, "AB2C3"); status(err) != http.StatusNotFound {
		t.Fatalf("revoked gift open: want 404, got %v", err)
	}
}

func TestCreate_AfterRevokeMakesNewLink(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	ctx := context.Background()
	if _, err := f.svc.Revoke(ctx, f.buyer, out.ID); err != nil {
		t.Fatal(err)
	}
	again, err := f.svc.Create(ctx, f.buyer, f.song)
	if err != nil || again.ID == out.ID || again.Status != StatusActive {
		t.Fatalf("Create after revoke = %+v, %v", again, err)
	}
}

func TestOutput_NeverContainsCodeOrHash(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	list, err := f.svc.List(context.Background(), f.buyer)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{out, list} {
		b, _ := json.Marshal(v)
		s := string(b)
		if strings.Contains(s, "AB2C3") || strings.Contains(s, "$2a$") || strings.Contains(s, "pass_code_hash") {
			t.Fatalf("output leaks pass code or hash: %s", s)
		}
	}
}

func TestList_PairsEachPurchasedSongWithItsGift(t *testing.T) {
	f := newFixture(t)
	f.makeGift(t, "AB2C3")
	list, err := f.svc.List(context.Background(), f.buyer)
	if err != nil || len(list.Songs) != 1 || list.Songs[0].Gift == nil || !list.Songs[0].Gift.HasPassCode {
		t.Fatalf("List = %+v, %v", list, err)
	}
}

func TestRecipientSongAndAudio(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	ctx := context.Background()
	g, _ := f.repo.GetByToken(ctx, out.Token)
	s, err := f.svc.Song(ctx, g)
	if err != nil || s.Title != "Untuk Nadia" || !strings.Contains(s.Lyrics, "[Bridge]") {
		t.Fatalf("Song = %+v, %v", s, err)
	}
	data, title, err := f.svc.Audio(ctx, g)
	if err != nil || string(data) != "MP3" || title != "Untuk Nadia" {
		t.Fatalf("Audio = %q %q %v", data, title, err)
	}
}

func TestSetPassCode_RejectsUnknownOrInactiveAnimation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	out, err := f.svc.Create(ctx, f.buyer, f.song)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "dragon", "envelope-x"} {
		if _, err := f.svc.SetPassCode(ctx, f.buyer, out.ID, "ab2c3", bad); status(err) != http.StatusBadRequest {
			t.Errorf("animation %q: want 400, got %v", bad, err)
		}
	}
	f.animations.rows["gift_box"] = Animation{ID: "x", Code: "gift_box", Name: "Kotak Kado", IsActive: false}
	if _, err := f.svc.SetPassCode(ctx, f.buyer, out.ID, "ab2c3", "gift_box"); status(err) != http.StatusBadRequest {
		t.Fatalf("inactive animation should be rejected, got %v", err)
	}
}

// The recipient sees the animation the buyer chose, and keeps it when the master list later deactivates it.
func TestSong_CarriesChosenAnimationEvenAfterDeactivation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	out := f.makeGift(t, "ab2c3") // chooses "envelope"
	g, _ := f.repo.GetByID(ctx, out.ID)

	sg, err := f.svc.Song(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if sg.AnimationCode != "envelope" {
		t.Fatalf("AnimationCode = %q, want envelope", sg.AnimationCode)
	}

	a := f.animations.rows["envelope"]
	a.IsActive = false
	f.animations.rows["envelope"] = a
	sg, err = f.svc.Song(ctx, g)
	if err != nil || sg.AnimationCode != "envelope" {
		t.Fatalf("after deactivation: %+v, %v", sg, err)
	}
}

func TestAdminListAndImport_KeepsEditsAndAddsMissing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	list, err := f.svc.ListAnimations(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("buyer list = %d items, %v", len(list), err)
	}

	name := "Kado Spesial"
	if _, err := f.svc.AdminUpdateAnimation(ctx, "anim-envelope", AnimationUpdateInput{Name: &name}); status(err) != 0 {
		t.Fatalf("update: %v", err)
	}
	if _, err := f.svc.AdminUpdateAnimation(ctx, "missing", AnimationUpdateInput{Name: &name}); status(err) != http.StatusNotFound {
		t.Fatalf("update unknown: want 404, got %v", err)
	}

	added, err := f.svc.ImportDefaultAnimations(ctx)
	if err != nil || added != 0 {
		t.Fatalf("import over existing rows: added %d, %v", added, err)
	}
	if f.animations.rows["envelope"].Name != "Kado Spesial" {
		t.Fatal("import must not overwrite an admin edit")
	}
}
