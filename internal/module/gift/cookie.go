package gift

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// CookieName is the recipient access cookie. It is scoped to one gift's path, so it is never sent to
// other gifts or to the customer API.
const CookieName = "gift_access"

// AccessTTL is how long a recipient stays unlocked after entering the right pass code.
const AccessTTL = 24 * time.Hour

// cookiePathPrefix is the gift API prefix. CookiePath appends the gift token to it.
const cookiePathPrefix = "/api/v1/gifts/"

// CookiePath limits the recipient cookie to one gift.
func CookiePath(token string) string { return cookiePathPrefix + token }

// errInvalidAccess covers a missing, forged, expired or malformed access token.
var errInvalidAccess = errors.New("invalid gift access")

// CookieSigner issues and checks recipient access tokens: base64url(giftID|expiry|passCodeVersion) +
// "." + HMAC-SHA256. The key is derived from the master key with its own label, so the other signers
// (customer, affiliate, admin) cannot be forged with it. The version ties a token to the pass code that
// was current when it was issued.
type CookieSigner struct {
	key []byte
	ttl time.Duration
	now func() time.Time
}

// NewCookieSigner derives the signing key from masterKey with a fixed label.
func NewCookieSigner(masterKey string, ttl time.Duration) *CookieSigner {
	mac := hmac.New(sha256.New, []byte(masterKey))
	mac.Write([]byte("gift-access-v1"))
	return &CookieSigner{key: mac.Sum(nil), ttl: ttl, now: time.Now}
}

// Issue returns an access token for giftID under passCodeVersion, valid for the signer's TTL.
func (s *CookieSigner) Issue(giftID string, passCodeVersion int) string {
	exp := s.now().Add(s.ttl).Unix()
	payload := giftID + "|" + strconv.FormatInt(exp, 10) + "|" + strconv.Itoa(passCodeVersion)
	enc := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return enc + "." + s.sign(enc)
}

// Verify checks the signature and expiry, and returns the gift ID and pass code version it was issued
// for. The caller still checks the version against the gift's current one.
func (s *CookieSigner) Verify(token string) (string, int, error) {
	enc, sig, ok := strings.Cut(token, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(enc))) {
		return "", 0, errInvalidAccess
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", 0, errInvalidAccess
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", 0, errInvalidAccess
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || s.now().Unix() >= exp {
		return "", 0, errInvalidAccess
	}
	version, err := strconv.Atoi(parts[2])
	if err != nil {
		return "", 0, errInvalidAccess
	}
	return parts[0], version, nil
}

func (s *CookieSigner) sign(enc string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(enc))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
