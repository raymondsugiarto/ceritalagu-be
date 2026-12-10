package gift

import "time"

// GiftOutput is a buyer's gift. It never carries the pass code or its hash: HasPassCode says whether one
// is set.
type GiftOutput struct {
	ID           string     `json:"id"`
	SongID       string     `json:"song_id"`
	Token        string     `json:"token"`
	LinkPath     string     `json:"link_path"`
	Status       string     `json:"status"`
	HasPassCode  bool       `json:"has_pass_code"`
	OpenedCount  int        `json:"opened_count"`
	LastOpenedAt *time.Time `json:"last_opened_at,omitempty"`
}

// PurchasedSongOutput is a song the buyer paid for, with its gift if there is one.
type PurchasedSongOutput struct {
	SongID string      `json:"song_id"`
	Title  string      `json:"title"`
	PaidAt time.Time   `json:"paid_at"`
	Gift   *GiftOutput `json:"gift,omitempty"`
}

// ListOutput is the Gift Menu: every purchased song with its gift.
type ListOutput struct {
	Songs []PurchasedSongOutput `json:"songs"`
}

// SongOutput is the gifted song shown to the recipient after the code check.
type SongOutput struct {
	Title       string `json:"title"`
	Lyrics      string `json:"lyrics"`
	DurationSec int    `json:"duration_sec"`
}

// CreateInput is the buyer's request body for setting a gift's pass code.
type PassCodeInput struct {
	PassCode string `json:"pass_code"`
}
