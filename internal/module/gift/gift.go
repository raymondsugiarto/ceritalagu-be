package gift

import (
	"context"
	"errors"
	"time"
)

// Gift statuses.
const (
	StatusActive  = "active"
	StatusRevoked = "revoked"
)

// Lockout and access limits.
const (
	maxWrongAttempts = 5
	lockDuration     = 15 * time.Minute
)

// ErrNotFound is returned by the repository when a gift does not exist or is soft-deleted.
var ErrNotFound = errors.New("gift not found")

// Gift is one link to a paid song, opened with a pass code.
type Gift struct {
	ID              string
	UserID          string
	SongID          string
	PaymentOrderID  string
	Token           string
	PassCodeHash    string
	PassCodeVersion int
	AnimationCode   string // the opening animation the buyer chose with the pass code
	Status          string
	FailedAttempts  int
	LockedUntil     *time.Time
	OpenedCount     int
	LastOpenedAt    *time.Time
	RevokedAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// PurchasedSong is a song the buyer has fully paid for, with the order that paid for it.
type PurchasedSong struct {
	SongID         string
	Title          string
	PaymentOrderID string
	PaidAt         time.Time
}

// Repository stores gifts and reads purchased songs. Soft-deleted rows are never returned.
type Repository interface {
	Create(ctx context.Context, g Gift) error
	GetByID(ctx context.Context, id string) (Gift, error)
	GetByToken(ctx context.Context, token string) (Gift, error)
	// FindByUserSong returns the buyer's most recent non-deleted gift for the song, if any.
	FindByUserSong(ctx context.Context, userID, songID string) (Gift, bool, error)
	ListByUser(ctx context.Context, userID string) ([]Gift, error)
	Update(ctx context.Context, g Gift) error
	// RecordWrongAttempt counts one wrong pass code in a single atomic UPDATE and returns the row. When the
	// count reaches max it sets locked_until to now+lockFor. Parallel guesses cannot race past the limit.
	RecordWrongAttempt(ctx context.Context, id string, now time.Time, max int, lockFor time.Duration) (Gift, error)
	// PaidSongsForUser returns one row per unlocked song the user paid for, newest purchase first.
	PaidSongsForUser(ctx context.Context, userID string) ([]PurchasedSong, error)
}
