package affiliate

import "github.com/gofiber/fiber/v3"

// RegisterRoutes mounts the module under /api/v1. It implements app.Module.
//
//	GET   /api/v1/affiliate/program                 public: enabled, default discount and percent
//	POST  /api/v1/affiliate/sign-up                 public sign-up → pending (5/min per IP)
//	POST  /api/v1/affiliate/sign-in                 username + password → affiliate_session (5/min per IP)
//	POST  /api/v1/affiliate/sign-out                clears affiliate_session
//	GET   /api/v1/affiliate/me                      the signed-in affiliate's dashboard (401 without a session)
//	PUT   /api/v1/affiliate/me/bank                 change the bank account (active or suspended)
//	GET   /api/v1/admin/affiliate-settings          program settings (super_admin)
//	PUT   /api/v1/admin/affiliate-settings          save them
//	GET   /api/v1/admin/affiliates                  list (?status=)
//	GET   /api/v1/admin/affiliates/:id              detail with commissions and payouts
//	POST  /api/v1/admin/affiliates/:id/approve      approve (optional code, percent, discount)
//	POST  /api/v1/admin/affiliates/:id/reject       reject (optional note)
//	POST  /api/v1/admin/affiliates/:id/suspend      suspend (optional note)
//	POST  /api/v1/admin/affiliates/:id/payouts      record a transfer
//	POST  /api/v1/admin/affiliates/:id/reveal-account   full bank number (audited)
//	POST  /api/v1/admin/affiliates/:id/password     set a new password (audited, ends sessions)
//	PATCH /api/v1/admin/affiliates/:id              change percent, discount, note
//	POST  /api/v1/admin/affiliate-commissions/:id/void   void an unpaid commission
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/affiliate/program", h.program)
	r.Post("/affiliate/sign-up", perIP("sign-up", 5), h.signUp)
	r.Post("/affiliate/sign-in", perIP("sign-in", 5), h.signIn)
	r.Post("/affiliate/sign-out", h.signOut)
	r.Get("/affiliate/me", h.session, h.me)
	r.Put("/affiliate/me/bank", h.session, h.updateBank)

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
	a.Post("/:id/password", h.setPassword)
	a.Patch("/:id", h.update)

	r.Post("/admin/affiliate-commissions/:id/void", h.admin, h.void)
}
