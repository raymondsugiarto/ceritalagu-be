package gift

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"gorm.io/gorm"
)

type model struct {
	ID              string         `gorm:"column:id;primaryKey"`
	UserID          string         `gorm:"column:user_id"`
	SongID          string         `gorm:"column:song_id"`
	PaymentOrderID  string         `gorm:"column:payment_order_id"`
	Token           string         `gorm:"column:token"`
	PassCodeHash    string         `gorm:"column:pass_code_hash"`
	PassCodeVersion int            `gorm:"column:pass_code_version"`
	AnimationCode   string         `gorm:"column:animation_code"`
	Status          string         `gorm:"column:status"`
	FailedAttempts  int            `gorm:"column:failed_attempts"`
	LockedUntil     *time.Time     `gorm:"column:locked_until"`
	OpenedCount     int            `gorm:"column:opened_count"`
	LastOpenedAt    *time.Time     `gorm:"column:last_opened_at"`
	RevokedAt       *time.Time     `gorm:"column:revoked_at"`
	CreatedAt       time.Time      `gorm:"column:created_at"`
	UpdatedAt       time.Time      `gorm:"column:updated_at"`
	DeletedAt       gorm.DeletedAt `gorm:"column:deleted_at"`
}

func (model) TableName() string { return "gift" }

// GormRepository stores gifts in PostgreSQL.
type GormRepository struct {
	db *gorm.DB
}

// NewGormRepository wraps db.
func NewGormRepository(db *gorm.DB) *GormRepository { return &GormRepository{db: db} }

// Create inserts g.
func (r *GormRepository) Create(ctx context.Context, g Gift) error {
	if err := r.db.WithContext(ctx).Create(fromGift(g)).Error; err != nil {
		return fmt.Errorf("insert gift: %w", err)
	}
	return nil
}

// GetByID returns the gift with id, or ErrNotFound.
func (r *GormRepository) GetByID(ctx context.Context, id string) (Gift, error) {
	return r.first(ctx, "id = ?", id)
}

// GetByToken returns the gift with the link token, or ErrNotFound.
func (r *GormRepository) GetByToken(ctx context.Context, token string) (Gift, error) {
	return r.first(ctx, "token = ?", token)
}

// FindByUserSong returns the buyer's newest gift for the song. The bool is false when there is none.
func (r *GormRepository) FindByUserSong(ctx context.Context, userID, songID string) (Gift, bool, error) {
	var m model
	err := r.db.WithContext(ctx).Where("user_id = ? AND song_id = ?", userID, songID).
		Order("created_at DESC").First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Gift{}, false, nil
	}
	if err != nil {
		return Gift{}, false, fmt.Errorf("select gift of song %s: %w", songID, err)
	}
	return m.toGift(), true, nil
}

// ListByUser returns the buyer's gifts, newest first.
func (r *GormRepository) ListByUser(ctx context.Context, userID string) ([]Gift, error) {
	var ms []model
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at DESC").Find(&ms).Error; err != nil {
		return nil, fmt.Errorf("list gifts of user: %w", err)
	}
	out := make([]Gift, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.toGift())
	}
	return out, nil
}

// Update saves every field of g.
func (r *GormRepository) Update(ctx context.Context, g Gift) error {
	m := fromGift(g)
	if err := r.db.WithContext(ctx).Save(m).Error; err != nil {
		return fmt.Errorf("update gift %s: %w", g.ID, err)
	}
	return nil
}

// RecordWrongAttempt increments failed_attempts and, once it reaches max, sets locked_until, all in one
// UPDATE. The counter is never read into Go first, so concurrent wrong guesses are each counted.
func (r *GormRepository) RecordWrongAttempt(ctx context.Context, id string, now time.Time, max int, lockFor time.Duration) (Gift, error) {
	var m model
	err := r.db.WithContext(ctx).Raw(`
		UPDATE gift SET
			failed_attempts = COALESCE(failed_attempts, 0) + 1,
			locked_until    = CASE WHEN COALESCE(failed_attempts, 0) + 1 >= ? THEN ? ELSE locked_until END,
			updated_at      = ?
		WHERE id = ? AND deleted_at IS NULL
		RETURNING *`, max, now.Add(lockFor), now, id).Scan(&m).Error
	if err != nil {
		return Gift{}, fmt.Errorf("record wrong attempt of gift %s: %w", id, err)
	}
	if m.ID == "" {
		return Gift{}, ErrNotFound
	}
	return m.toGift(), nil
}

// PaidSongsForUser returns the unlocked songs the user paid for, one row per song (the latest paid
// order), newest purchase first.
func (r *GormRepository) PaidSongsForUser(ctx context.Context, userID string) ([]PurchasedSong, error) {
	var rows []PurchasedSong
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT ON (o.song_id) o.song_id AS song_id, s.title AS title,
		       o.id AS payment_order_id, o.paid_at AS paid_at
		FROM payment_order o
		JOIN song s ON s.id = o.song_id AND s.deleted_at IS NULL AND s.is_unlocked = TRUE
		WHERE o.user_id = ? AND o.status = 'paid' AND o.deleted_at IS NULL
		ORDER BY o.song_id, o.paid_at DESC`, userID).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("select paid songs of user: %w", err)
	}
	sortNewestFirst(rows)
	return rows, nil
}

func (r *GormRepository) first(ctx context.Context, where string, arg any) (Gift, error) {
	var m model
	err := r.db.WithContext(ctx).Where(where, arg).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Gift{}, ErrNotFound
	}
	if err != nil {
		return Gift{}, fmt.Errorf("select gift: %w", err)
	}
	return m.toGift(), nil
}

func fromGift(g Gift) *model {
	return &model{ID: g.ID, UserID: g.UserID, SongID: g.SongID, PaymentOrderID: g.PaymentOrderID,
		Token: g.Token, PassCodeHash: g.PassCodeHash, PassCodeVersion: g.PassCodeVersion, AnimationCode: g.AnimationCode,
		Status: g.Status, FailedAttempts: g.FailedAttempts, LockedUntil: g.LockedUntil, OpenedCount: g.OpenedCount,
		LastOpenedAt: g.LastOpenedAt, RevokedAt: g.RevokedAt, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt}
}

func (m model) toGift() Gift {
	return Gift{ID: m.ID, UserID: m.UserID, SongID: m.SongID, PaymentOrderID: m.PaymentOrderID,
		Token: m.Token, PassCodeHash: m.PassCodeHash, PassCodeVersion: m.PassCodeVersion, AnimationCode: m.AnimationCode, Status: m.Status,
		FailedAttempts: m.FailedAttempts, LockedUntil: m.LockedUntil, OpenedCount: m.OpenedCount,
		LastOpenedAt: m.LastOpenedAt, RevokedAt: m.RevokedAt, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// sortNewestFirst orders purchases by PaidAt, newest first (the SQL orders by song, not by date).
func sortNewestFirst(rows []PurchasedSong) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].PaidAt.After(rows[j].PaidAt) })
}
