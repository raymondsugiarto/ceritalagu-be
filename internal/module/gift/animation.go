package gift

import (
	"context"
	"errors"
	"time"
)

// ErrAnimationNotFound is returned for an unknown animation code or id.
var ErrAnimationNotFound = errors.New("gift animation not found")

// Animation is one way a gift opens for the recipient. Buyers pick one with the pass code; admins
// manage the list (name, order, active). A gift keeps its animation even after it is deactivated.
type Animation struct {
	ID        string
	Code      string
	Name      string
	SortOrder int
	IsActive  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DefaultAnimations is the starter list loaded by `server gift import-animations`.
func DefaultAnimations() []Animation {
	return []Animation{
		{Code: "envelope", Name: "Amplop Kado", SortOrder: 10, IsActive: true},
		{Code: "gift_box", Name: "Kotak Kado", SortOrder: 20, IsActive: true},
		{Code: "greeting_card", Name: "Kartu Ucapan", SortOrder: 30, IsActive: true},
	}
}

// Animations is the master list of gift animations.
type Animations interface {
	ListAnimations(ctx context.Context, activeOnly bool) ([]Animation, error)
	// AnimationByCode returns inactive animations too: a gift keeps the one its buyer chose.
	AnimationByCode(ctx context.Context, code string) (Animation, error)
	AnimationByID(ctx context.Context, id string) (Animation, error)
	CreateAnimation(ctx context.Context, a Animation) error
	UpdateAnimation(ctx context.Context, a Animation) error
}
