package middleware

import (
	"net/http"
	"strings"
)

// SkipTokenVerification reports whether the JWT middleware should not
// authenticate r, i.e. no claims are associated with the request.
//
//   - /validate: the forward auth handler authenticates the request on its own
//     due to special handling of rejected or expired tokens.
//   - /webauthn/login/: logging in does not depend on an existing session.
//
// Note that WebAuthn registration must NOT be skipped: a logged-in user
// registering a new passkey is identified by the claims of the request.
// Without them, the request is treated as a new user sign-up.
func SkipTokenVerification(r *http.Request) bool {
	return r.URL.Path == "/validate" || strings.HasPrefix(r.URL.Path, "/webauthn/login/")
}
