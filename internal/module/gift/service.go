package gift

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/yourorg/music-api/internal/apperror"
	"github.com/yourorg/music-api/internal/module/song"
)

// passCodeCost is the bcrypt cost for pass codes. Tests lower it.
var passCodeCost = bcrypt.DefaultCost

// SongReader gives the gift module the gifted song. The song module does the unlock check.
type SongReader interface {
	GiftSong(ctx context.Context, id string) (song.Song, error)
	GiftAudio(ctx context.Context, id string) ([]byte, song.Song, error)
}

// Service runs the buyer's gift management and the recipient's open, access and playback.
type Service struct {
	repo       Repository
	animations Animations
	songs      SongReader
	signer     *CookieSigner
	now        func() time.Time
	newID      func() string
	newToken   func() string
}

// NewService builds the service. signer issues and checks recipient cookies.
func NewService(repo Repository, songs SongReader, signer *CookieSigner) *Service {
	return &Service{repo: repo, songs: songs, signer: signer,
		now:      func() time.Time { return time.Now().UTC() },
		newID:    uuid.NewString,
		newToken: randomToken,
	}
}

// WithAnimations sets the animation master list. SetPassCode, ListAnimations and the admin methods need it.
func (s *Service) WithAnimations(a Animations) *Service {
	s.animations = a
	return s
}

// randomToken returns 32 random bytes, URL-safe (43 characters).
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand failing means the system is unusable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Create returns the buyer's gift for a song they paid for, creating it if needed. A gift starts without
// a pass code and cannot be opened until SetPassCode runs.
func (s *Service) Create(ctx context.Context, userID, songID string) (GiftOutput, error) {
	paid, err := s.repo.PaidSongsForUser(ctx, userID)
	if err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	purchase, ok := findPurchase(paid, songID)
	if !ok {
		return GiftOutput{}, apperror.Forbidden("Gift hanya bisa dikirim untuk lagu yang sudah dibeli.")
	}
	existing, found, err := s.repo.FindByUserSong(ctx, userID, songID)
	if err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	if found && existing.Status == StatusActive {
		return toOutput(existing), nil
	}
	now := s.now()
	g := Gift{ID: s.newID(), UserID: userID, SongID: songID, PaymentOrderID: purchase.PaymentOrderID,
		Token: s.newToken(), Status: StatusActive, PassCodeVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := s.repo.Create(ctx, g); err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	return toOutput(g), nil
}

// SetPassCode sets or changes the pass code of one of the buyer's active gifts. It bumps the pass code
// version, so recipients who opened it under the old code must enter the new one.
// SetPassCode sets the pass code and the opening animation of one of the buyer's active gifts. The
// animation must be one the master list has as active.
func (s *Service) SetPassCode(ctx context.Context, userID, giftID, raw, animationCode string) (GiftOutput, error) {
	g, err := s.ownedGift(ctx, userID, giftID)
	if err != nil {
		return GiftOutput{}, err
	}
	if g.Status != StatusActive {
		return GiftOutput{}, apperror.Conflict("Gift sudah dicabut.")
	}
	code := NormalizePassCode(raw)
	if !ValidPassCode(code) {
		return GiftOutput{}, apperror.BadRequest("Kode harus 5 karakter huruf atau angka (tanpa 0, O, 1, I).")
	}
	anim, err := s.activeAnimation(ctx, animationCode)
	if err != nil {
		return GiftOutput{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(code), passCodeCost)
	if err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	now := s.now()
	g.PassCodeHash = string(hash)
	g.AnimationCode = anim.Code
	g.PassCodeVersion++
	g.FailedAttempts = 0
	g.LockedUntil = nil
	g.UpdatedAt = now
	if err := s.repo.Update(ctx, g); err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	return toOutput(g), nil
}

// Revoke ends the gift: its link stops opening and recipients' access stops on their next request.
func (s *Service) Revoke(ctx context.Context, userID, giftID string) (GiftOutput, error) {
	g, err := s.ownedGift(ctx, userID, giftID)
	if err != nil {
		return GiftOutput{}, err
	}
	if g.Status == StatusRevoked {
		return toOutput(g), nil
	}
	now := s.now()
	g.Status = StatusRevoked
	g.RevokedAt = &now
	g.UpdatedAt = now
	if err := s.repo.Update(ctx, g); err != nil {
		return GiftOutput{}, apperror.Internal(err)
	}
	return toOutput(g), nil
}

// List returns every song the buyer paid for, each with its latest gift if it has one.
func (s *Service) List(ctx context.Context, userID string) (ListOutput, error) {
	paid, err := s.repo.PaidSongsForUser(ctx, userID)
	if err != nil {
		return ListOutput{}, apperror.Internal(err)
	}
	gifts, err := s.repo.ListByUser(ctx, userID)
	if err != nil {
		return ListOutput{}, apperror.Internal(err)
	}
	latest := map[string]Gift{}
	for _, g := range gifts {
		if cur, ok := latest[g.SongID]; !ok || g.CreatedAt.After(cur.CreatedAt) {
			latest[g.SongID] = g
		}
	}
	out := ListOutput{Songs: make([]PurchasedSongOutput, 0, len(paid))}
	for _, p := range paid {
		item := PurchasedSongOutput{SongID: p.SongID, Title: p.Title, PaidAt: p.PaidAt}
		if g, ok := latest[p.SongID]; ok {
			o := toOutput(g)
			item.Gift = &o
		}
		out.Songs = append(out.Songs, item)
	}
	return out, nil
}

// Open checks the pass code for the gift at token. On success it returns the recipient access token
// (put in the gift_access cookie). A wrong code counts toward the lockout.
func (s *Service) Open(ctx context.Context, token, raw string) (string, error) {
	g, err := s.activeByToken(ctx, token)
	if err != nil {
		return "", err
	}
	now := s.now()
	if g.LockedUntil != nil && now.Before(*g.LockedUntil) {
		return "", tooManyAttempts(g.LockedUntil.Sub(now))
	}
	code := NormalizePassCode(raw)
	if bcrypt.CompareHashAndPassword([]byte(g.PassCodeHash), []byte(code)) != nil {
		// Count atomically in the repository, so parallel guesses cannot bypass the lockout.
		counted, err := s.repo.RecordWrongAttempt(ctx, g.ID, now, maxWrongAttempts, lockDuration)
		if err != nil {
			return "", apperror.Internal(err)
		}
		if counted.LockedUntil != nil && now.Before(*counted.LockedUntil) {
			return "", tooManyAttempts(counted.LockedUntil.Sub(now))
		}
		left := maxWrongAttempts - counted.FailedAttempts
		if left < 0 {
			left = 0
		}
		return "", apperror.Unauthorized(fmt.Sprintf("Kode salah. Sisa percobaan: %d.", left))
	}
	g.FailedAttempts = 0
	g.LockedUntil = nil
	g.OpenedCount++
	opened := now
	g.LastOpenedAt = &opened
	g.UpdatedAt = now
	if err := s.repo.Update(ctx, g); err != nil {
		return "", apperror.Internal(err)
	}
	return s.signer.Issue(g.ID, g.PassCodeVersion), nil
}

// Authenticate checks a recipient's access cookie against the gift at token. Every recipient request
// calls it, so a revoked gift or a changed pass code stops access at once.
func (s *Service) Authenticate(ctx context.Context, token, cookie string) (Gift, error) {
	g, err := s.activeByToken(ctx, token)
	if err != nil {
		return Gift{}, err
	}
	id, version, err := s.signer.Verify(cookie)
	if err != nil || id != g.ID || version != g.PassCodeVersion {
		return Gift{}, apperror.Unauthorized("Masukkan kode gift untuk membuka lagu.")
	}
	return g, nil
}

// Song returns the gifted song's title and full lyrics. Call only after Authenticate.
func (s *Service) Song(ctx context.Context, g Gift) (SongOutput, error) {
	sg, err := s.songs.GiftSong(ctx, g.SongID)
	if err != nil {
		return SongOutput{}, err
	}
	return SongOutput{Title: sg.Title, Lyrics: sg.Lyrics, DurationSec: sg.DurationSec, AnimationCode: g.AnimationCode}, nil
}

// Audio returns the gifted song's full audio and its title. Call only after Authenticate.
func (s *Service) Audio(ctx context.Context, g Gift) ([]byte, string, error) {
	data, sg, err := s.songs.GiftAudio(ctx, g.SongID)
	if err != nil {
		return nil, "", err
	}
	return data, sg.Title, nil
}

// activeByToken loads the gift at token. Missing, revoked and code-less gifts all look the same to the
// caller: not found.
func (s *Service) activeByToken(ctx context.Context, token string) (Gift, error) {
	g, err := s.repo.GetByToken(ctx, token)
	if errors.Is(err, ErrNotFound) {
		return Gift{}, apperror.NotFound("Gift tidak ditemukan.")
	}
	if err != nil {
		return Gift{}, apperror.Internal(err)
	}
	if g.Status != StatusActive || g.PassCodeHash == "" {
		return Gift{}, apperror.NotFound("Gift tidak ditemukan.")
	}
	return g, nil
}

// ownedGift loads a gift the user owns. Another user's gift looks like a missing one.
func (s *Service) ownedGift(ctx context.Context, userID, giftID string) (Gift, error) {
	g, err := s.repo.GetByID(ctx, giftID)
	if errors.Is(err, ErrNotFound) || (err == nil && g.UserID != userID) {
		return Gift{}, apperror.NotFound("Gift tidak ditemukan.")
	}
	if err != nil {
		return Gift{}, apperror.Internal(err)
	}
	return g, nil
}

func tooManyAttempts(left time.Duration) *apperror.Error {
	minutes := int(math.Ceil(left.Minutes()))
	return apperror.TooMany(fmt.Sprintf("Terlalu banyak percobaan. Coba lagi dalam %d menit.", minutes))
}

func findPurchase(paid []PurchasedSong, songID string) (PurchasedSong, bool) {
	for _, p := range paid {
		if p.SongID == songID {
			return p, true
		}
	}
	return PurchasedSong{}, false
}

func toOutput(g Gift) GiftOutput {
	return GiftOutput{ID: g.ID, SongID: g.SongID, Token: g.Token, LinkPath: "/gift/" + g.Token,
		Status: g.Status, HasPassCode: g.PassCodeHash != "", AnimationCode: g.AnimationCode,
		OpenedCount: g.OpenedCount, LastOpenedAt: g.LastOpenedAt}
}

// activeAnimation resolves the animation a buyer chose. Inactive or unknown codes are rejected.
func (s *Service) activeAnimation(ctx context.Context, code string) (Animation, error) {
	a, err := s.animations.AnimationByCode(ctx, code)
	if errors.Is(err, ErrAnimationNotFound) || (err == nil && !a.IsActive) {
		return Animation{}, apperror.BadRequest("Pilih animasi kado yang tersedia.")
	}
	if err != nil {
		return Animation{}, apperror.Internal(err)
	}
	return a, nil
}

// ListAnimations returns the animations a buyer can choose, in display order.
func (s *Service) ListAnimations(ctx context.Context) ([]AnimationOutput, error) {
	rows, err := s.animations.ListAnimations(ctx, true)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	return toAnimationOutputs(rows), nil
}

// AdminListAnimations returns every animation, including inactive ones.
func (s *Service) AdminListAnimations(ctx context.Context) ([]AnimationOutput, error) {
	rows, err := s.animations.ListAnimations(ctx, false)
	if err != nil {
		return nil, apperror.Internal(err)
	}
	return toAnimationOutputs(rows), nil
}

// AdminUpdateAnimation changes the name, order or active flag of one animation.
func (s *Service) AdminUpdateAnimation(ctx context.Context, id string, in AnimationUpdateInput) (AnimationOutput, error) {
	a, err := s.animations.AnimationByID(ctx, id)
	if errors.Is(err, ErrAnimationNotFound) {
		return AnimationOutput{}, apperror.NotFound("Animasi kado tidak ditemukan.")
	}
	if err != nil {
		return AnimationOutput{}, apperror.Internal(err)
	}
	if in.Name != nil {
		if n := strings.TrimSpace(*in.Name); n != "" {
			a.Name = n
		}
	}
	if in.SortOrder != nil {
		a.SortOrder = *in.SortOrder
	}
	if in.IsActive != nil {
		a.IsActive = *in.IsActive
	}
	if err := s.animations.UpdateAnimation(ctx, a); err != nil {
		return AnimationOutput{}, apperror.Internal(err)
	}
	return toAnimationOutput(a), nil
}

// ImportDefaultAnimations adds the starter animations whose code does not exist yet. It never
// overwrites a row, so admin edits and archived codes are kept.
func (s *Service) ImportDefaultAnimations(ctx context.Context) (int, error) {
	added := 0
	for _, d := range DefaultAnimations() {
		_, err := s.animations.AnimationByCode(ctx, d.Code)
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrAnimationNotFound) {
			return added, err
		}
		if err := s.animations.CreateAnimation(ctx, d); err != nil {
			return added, err
		}
		added++
	}
	return added, nil
}

func toAnimationOutput(a Animation) AnimationOutput {
	return AnimationOutput{ID: a.ID, Code: a.Code, Name: a.Name, SortOrder: a.SortOrder, IsActive: a.IsActive}
}

func toAnimationOutputs(rows []Animation) []AnimationOutput {
	out := make([]AnimationOutput, 0, len(rows))
	for _, a := range rows {
		out = append(out, toAnimationOutput(a))
	}
	return out
}
