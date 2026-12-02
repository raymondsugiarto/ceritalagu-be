package affiliate

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// SessionCookieName is the affiliate session cookie. It is scoped to /api/v1/affiliate, so it is
// never sent to the customer or admin API, and the customer cookie never opens an affiliate route.
const SessionCookieName = "affiliate_session"

// SessionCookiePath limits the session cookie to the affiliate API.
const SessionCookiePath = "/api/v1/affiliate"

// SessionTTL is how long an affiliate session lasts.
const SessionTTL = 30 * 24 * time.Hour

// errInvalidSession covers a missing, forged, expired or outdated session token.
var errInvalidSession = errors.New("invalid affiliate session")

// Signer issues and checks affiliate session tokens: base64url(id|expiry|stamp) + "." + HMAC-SHA256
// (the admin/session.go scheme with its own key label). The stamp is derived from the password hash,
// so changing the password ends every session. Tokens are stateless; Service.Authenticate still loads
// the affiliate on each request.
type Signer struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewSigner derives the signing key from the master key with a fixed label, so neither the master key
// nor the admin session key is used directly.
func NewSigner(masterKey string, ttl time.Duration) *Signer {
	mac := hmac.New(sha256.New, []byte(masterKey))
	mac.Write([]byte("affiliate-session-v1"))
	return &Signer{key: mac.Sum(nil), ttl: ttl, now: time.Now}
}

// TTL is how long a session lasts.
func (s *Signer) TTL() time.Duration { return s.ttl }

// Issue returns a token for a.
func (s *Signer) Issue(a Affiliate) string {
	exp := s.now().Add(s.ttl).Unix()
	payload := a.ID + "|" + strconv.FormatInt(exp, 10) + "|" + stamp(a.PasswordHash)
	enc := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return enc + "." + s.sign(enc)
}

// sessionClaims is what a valid token says.
type sessionClaims struct {
	AffiliateID string
	Stamp       string
}

// parse checks the signature and expiry.
func (s *Signer) parse(token string) (sessionClaims, error) {
	enc, sig, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(enc))) {
		return sessionClaims{}, errInvalidSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return sessionClaims{}, errInvalidSession
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 || parts[0] == "" {
		return sessionClaims{}, errInvalidSession
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || s.now().Unix() >= exp {
		return sessionClaims{}, errInvalidSession
	}
	return sessionClaims{AffiliateID: parts[0], Stamp: parts[2]}, nil
}

func (s *Signer) sign(enc string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(enc))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func stamp(passwordHash string) string {
	sum := sha256.Sum256([]byte(passwordHash))
	return hex.EncodeToString(sum[:6])
}

// matches reports whether c still belongs to a (same password).
func (c sessionClaims) matches(a Affiliate) bool {
	return a.PasswordHash != "" && hmac.Equal([]byte(c.Stamp), []byte(stamp(a.PasswordHash)))
}

// sessionCookie builds the affiliate_session cookie; a negative ttl clears it.
func sessionCookie(value string, ttl time.Duration, secure bool) *fiber.Cookie {
	return &fiber.Cookie{
		Name:     SessionCookieName,
		Value:    value,
		Path:     SessionCookiePath,
		MaxAge:   int(ttl.Seconds()),
		HTTPOnly: true,
		Secure:   secure,
		SameSite: fiber.CookieSameSiteLaxMode,
	}
}
