package gift

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// animationModel maps table gift_animation.
type animationModel struct {
	ID        string         `gorm:"column:id;primaryKey"`
	Code      string         `gorm:"column:code"`
	Name      string         `gorm:"column:name"`
	SortOrder int            `gorm:"column:sort_order"`
	IsActive  bool           `gorm:"column:is_active"`
	CreatedAt time.Time      `gorm:"column:created_at"`
	UpdatedAt time.Time      `gorm:"column:updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"column:deleted_at"`
}

func (animationModel) TableName() string { return "gift_animation" }

func (m animationModel) toAnimation() Animation {
	return Animation{ID: m.ID, Code: m.Code, Name: m.Name, SortOrder: m.SortOrder, IsActive: m.IsActive,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// ListAnimations returns the list in display order; activeOnly drops the archived-by-deactivation ones.
func (r *GormRepository) ListAnimations(ctx context.Context, activeOnly bool) ([]Animation, error) {
	q := r.db.WithContext(ctx).Model(&animationModel{})
	if activeOnly {
		q = q.Where("is_active = ?", true)
	}
	var rows []animationModel
	if err := q.Order("sort_order, code").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list gift_animation: %w", err)
	}
	out := make([]Animation, 0, len(rows))
	for _, m := range rows {
		out = append(out, m.toAnimation())
	}
	return out, nil
}

// AnimationByCode returns ErrAnimationNotFound for an unknown or archived code.
func (r *GormRepository) AnimationByCode(ctx context.Context, code string) (Animation, error) {
	var m animationModel
	err := r.db.WithContext(ctx).Where("code = ?", code).First(&m).Error
	return m.resolve(err, "code "+code)
}

// AnimationByID returns ErrAnimationNotFound for an unknown or archived id.
func (r *GormRepository) AnimationByID(ctx context.Context, id string) (Animation, error) {
	var m animationModel
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	return m.resolve(err, "id "+id)
}

func (m animationModel) resolve(err error, what string) (Animation, error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Animation{}, ErrAnimationNotFound
	}
	if err != nil {
		return Animation{}, fmt.Errorf("select gift_animation %s: %w", what, err)
	}
	return m.toAnimation(), nil
}

// CreateAnimation inserts one animation; an empty id is minted here.
func (r *GormRepository) CreateAnimation(ctx context.Context, a Animation) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	m := animationModel{ID: a.ID, Code: a.Code, Name: a.Name, SortOrder: a.SortOrder, IsActive: a.IsActive,
		CreatedAt: now, UpdatedAt: now}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return fmt.Errorf("insert gift_animation: %w", err)
	}
	return nil
}

// UpdateAnimation saves the editable fields. The code never changes: gifts store it.
func (r *GormRepository) UpdateAnimation(ctx context.Context, a Animation) error {
	res := r.db.WithContext(ctx).Model(&animationModel{}).Where("id = ?", a.ID).Updates(map[string]any{
		"name": a.Name, "sort_order": a.SortOrder, "is_active": a.IsActive, "updated_at": time.Now().UTC(),
	})
	if res.Error != nil {
		return fmt.Errorf("update gift_animation %s: %w", a.ID, res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrAnimationNotFound
	}
	return nil
}
