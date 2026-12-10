package gift

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/yourorg/music-api/internal/apperror"
)

const testCustomerCookie = "user_session"

// testApp mounts the gift routes with a customer guard that accepts the cookie value "good" as the
// fixture's buyer, and maps apperror to its HTTP status like the real server does.
func testApp(t *testing.T, f *fixture) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		var ae *apperror.Error
		if errors.As(err, &ae) {
			return c.Status(ae.Status).JSON(fiber.Map{"message": ae.Message})
		}
		return c.Status(http.StatusInternalServerError).SendString("internal")
	}})
	guard := CustomerGuard(testCustomerCookie, func(_ context.Context, cookie string) (string, error) {
		if cookie == "good" {
			return f.buyer, nil
		}
		return "", apperror.Unauthorized("no session")
	})
	NewHandler(f.svc, guard, false).RegisterRoutes(app.Group("/api/v1"))
	return app
}

func do(t *testing.T, app *fiber.App, method, path, body string, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func bodyOf(t *testing.T, r *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

func customer() *http.Cookie { return &http.Cookie{Name: testCustomerCookie, Value: "good"} }

func TestRoutes_CustomerRoutesRequireSession(t *testing.T) {
	f := newFixture(t)
	app := testApp(t, f)
	if r := do(t, app, http.MethodGet, "/api/v1/gifts", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /gifts without session: %d", r.StatusCode)
	}
}

func TestRoutes_CreateThenSetPassCodeNeverEchoesCode(t *testing.T) {
	f := newFixture(t)
	app := testApp(t, f)

	r := do(t, app, http.MethodPost, "/api/v1/songs/"+f.song+"/gift", "", customer())
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("POST /songs/:id/gift: %d %s", r.StatusCode, bodyOf(t, r))
	}
	var created struct {
		Data GiftOutput `json:"data"`
	}
	if err := json.Unmarshal([]byte(bodyOf(t, r)), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("create body: %v", err)
	}

	r = do(t, app, http.MethodPut, "/api/v1/gifts/"+created.Data.ID+"/pass-code", `{"pass_code":"ab2c3","animation_code":"gift_box"}`, customer())
	body := bodyOf(t, r)
	if r.StatusCode != http.StatusOK || strings.Contains(body, "AB2C3") || strings.Contains(body, "$2a$") {
		t.Fatalf("PUT pass-code: %d leaked or failed: %s", r.StatusCode, body)
	}
	if !strings.Contains(body, `"has_pass_code":true`) {
		t.Fatalf("PUT pass-code missing has_pass_code: %s", body)
	}
}

func TestRoutes_OpenWrongCode_401WithAttemptsLeft(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	app := testApp(t, f)

	r := do(t, app, http.MethodPost, "/api/v1/gifts/"+out.Token+"/open", `{"pass_code":"ZZ9ZZ"}`)
	body := bodyOf(t, r)
	if r.StatusCode != http.StatusUnauthorized || !strings.Contains(body, "Sisa percobaan: 4") {
		t.Fatalf("wrong code: %d %s", r.StatusCode, body)
	}
}

func TestRoutes_OpenSetsCookieScopedToThisGift(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	app := testApp(t, f)

	r := do(t, app, http.MethodPost, "/api/v1/gifts/"+out.Token+"/open", `{"pass_code":"ab2c3"}`)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("right code: %d %s", r.StatusCode, bodyOf(t, r))
	}
	var set *http.Cookie
	for _, ck := range r.Cookies() {
		if ck.Name == CookieName {
			set = ck
		}
	}
	if set == nil {
		t.Fatal("no gift_access cookie set")
	}
	if set.Path != "/api/v1/gifts/"+out.Token || !set.HttpOnly {
		t.Fatalf("cookie path=%q httponly=%v", set.Path, set.HttpOnly)
	}
}

func TestRoutes_RecipientAudioWithoutCookie_401(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	app := testApp(t, f)
	if r := do(t, app, http.MethodGet, "/api/v1/gifts/"+out.Token+"/audio", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("audio without cookie: %d", r.StatusCode)
	}
}

func TestRoutes_RecipientAudioAndLyricsWithCookie(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	app := testApp(t, f)

	open := do(t, app, http.MethodPost, "/api/v1/gifts/"+out.Token+"/open", `{"pass_code":"AB2C3"}`)
	var access *http.Cookie
	for _, ck := range open.Cookies() {
		if ck.Name == CookieName {
			access = &http.Cookie{Name: ck.Name, Value: ck.Value}
		}
	}
	if access == nil {
		t.Fatal("no access cookie")
	}

	audio := do(t, app, http.MethodGet, "/api/v1/gifts/"+out.Token+"/audio?download=1", "", access)
	if audio.StatusCode != http.StatusOK || audio.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("audio: %d type=%q", audio.StatusCode, audio.Header.Get("Content-Type"))
	}
	if cd := audio.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="Untuk Nadia.mp3"`) {
		t.Fatalf("download name = %q", cd)
	}

	lyrics := do(t, app, http.MethodGet, "/api/v1/gifts/"+out.Token, "", access)
	if lyrics.StatusCode != http.StatusOK || !strings.Contains(bodyOf(t, lyrics), "[Bridge]") {
		t.Fatalf("lyrics: %d", lyrics.StatusCode)
	}
}

func TestRoutes_RevokeMakesRecipientRoutes404(t *testing.T) {
	f := newFixture(t)
	out := f.makeGift(t, "AB2C3")
	app := testApp(t, f)
	if r := do(t, app, http.MethodPost, "/api/v1/gifts/"+out.ID+"/revoke", "", customer()); r.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d", r.StatusCode)
	}
	if r := do(t, app, http.MethodPost, "/api/v1/gifts/"+out.Token+"/open", `{"pass_code":"AB2C3"}`); r.StatusCode != http.StatusNotFound {
		t.Fatalf("open after revoke: %d", r.StatusCode)
	}
}
