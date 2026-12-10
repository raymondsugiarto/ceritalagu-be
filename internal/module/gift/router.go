package gift

import "github.com/gofiber/fiber/v3"

// RegisterRoutes mounts the module under /api/v1. It implements app.Module.
//
//	GET  /api/v1/gifts                      customer: Gift Menu (purchased songs with their gifts)
//	POST /api/v1/songs/:id/gift             customer: create the gift for a paid song (idempotent, 201)
//	PUT  /api/v1/gifts/:id/pass-code        customer: set or change the 5-character pass code
//	POST /api/v1/gifts/:id/revoke           customer: revoke the gift
//	POST /api/v1/gifts/:token/open          recipient: pass code check, sets gift_access (10/min per IP)
//	GET  /api/v1/gifts/:token               recipient: song title and lyrics (gift_access cookie)
//	GET  /api/v1/gifts/:token/audio         recipient: full audio, ?download=1 saves it (gift_access cookie)
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/gifts", h.customer, h.list)
	r.Post("/songs/:id/gift", h.customer, h.create)
	r.Put("/gifts/:id/pass-code", h.customer, h.setPassCode)
	r.Post("/gifts/:id/revoke", h.customer, h.revoke)

	r.Post("/gifts/:token/open", perIP("open", 10), h.open)
	r.Get("/gifts/:token", h.song)
	r.Get("/gifts/:token/audio", h.audio)

	r.Get("/gift-animations", h.animations)
}
