package affiliate

import "github.com/gofiber/fiber/v3"

// RegisterRoutes mounts the module under /api/v1. It implements app.Module.
//
//	GET   /api/v1/affiliate/program                 public: enabled, default discount and percent
//	GET   /api/v1/affiliate/me                      the caller's dashboard (404: not registered)
//	POST  /api/v1/affiliate                         register
//	PUT   /api/v1/affiliate/me/bank                 change the bank account
//	GET   /api/v1/admin/affiliate-settings          program settings (super_admin)
//	PUT   /api/v1/admin/affiliate-settings          save them
//	GET   /api/v1/admin/affiliates                  list (?status=)
//	GET   /api/v1/admin/affiliates/:id              detail with commissions and payouts
//	POST  /api/v1/admin/affiliates/:id/approve      approve (optional code, percent, discount)
//	POST  /api/v1/admin/affiliates/:id/reject       reject (optional note)
//	POST  /api/v1/admin/affiliates/:id/suspend      suspend (optional note)
//	POST  /api/v1/admin/affiliates/:id/payouts      record a transfer
//	POST  /api/v1/admin/affiliates/:id/reveal-account   full bank number (audited)
//	PATCH /api/v1/admin/affiliates/:id              change percent, discount, note
//	POST  /api/v1/admin/affiliate-commissions/:id/void   void an unpaid commission
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/affiliate/program", h.program)
	r.Get("/affiliate/me", h.me)
	r.Post("/affiliate", h.register)
	r.Put("/affiliate/me/bank", h.updateBank)

	s := r.Group("/admin/affiliate-settings", h.admin)
	s.Get("", h.getSettings)
	s.Put("", h.putSettings)

	a := r.Group("/admin/affiliates", h.admin)
	a.Get("", h.list)
	a.Get("/:id", h.get)
	a.Post("/:id/approve", h.approve)
	a.Post("/:id/reject", h.reject)
	a.Post("/:id/suspend", h.suspend)
	a.Post("/:id/payouts", h.payout)
	a.Post("/:id/reveal-account", h.reveal)
	a.Patch("/:id", h.update)

	r.Post("/admin/affiliate-commissions/:id/void", h.admin, h.void)
}
