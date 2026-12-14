package webauthn

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/tierklinik-dobersberg/cis-idm/internal/app"
	"github.com/tierklinik-dobersberg/cis-idm/internal/services/auth"
)

const (
	// loginTimeout is the time a user has to complete a WebAuthn login. It's
	// sent to the browser and enforced by the server.
	loginTimeout = 5 * time.Minute

	// registrationTimeout is the time a user has to complete a WebAuthn
	// registration. It's sent to the browser and enforced by the server.
	registrationTimeout = 10 * time.Minute
)

type Service struct {
	*app.Providers

	authService *auth.AuthService

	web *webauthn.WebAuthn
}

func New(providers *app.Providers, authService *auth.AuthService) (http.Handler, error) {
	mux := http.NewServeMux()

	wconfig := &webauthn.Config{
		RPDisplayName: providers.Config.UserInterface.SiteName,
		RPID:          providers.Config.Server.Domain,
		RPOrigins: []string{
			// TODO(ppacher): allow the user to specify more rp-origins here.
			providers.Config.UserInterface.PublicURL,
		},
		// Enforce the timeouts so sessions have an expiry time and are removed
		// from the cache.
		Timeouts: webauthn.TimeoutsConfig{
			Login: webauthn.TimeoutConfig{
				Enforce:    true,
				Timeout:    loginTimeout,
				TimeoutUVD: loginTimeout,
			},
			Registration: webauthn.TimeoutConfig{
				Enforce:    true,
				Timeout:    registrationTimeout,
				TimeoutUVD: registrationTimeout,
			},
		},
	}

	w, err := webauthn.New(wconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create webauthn instance: %w", err)
	}

	instance := &Service{
		authService: authService,
		Providers:   providers,
		web:         w,
	}

	mux.Handle("/registration/begin", http.HandlerFunc(instance.BeginRegistrationHandler))
	mux.Handle("/registration/finish", http.HandlerFunc(instance.FinishRegistrationHandler))
	mux.Handle("/login/begin/", http.HandlerFunc(instance.BeginLoginHandler))
	mux.Handle("/login/finish", http.HandlerFunc(instance.FinishLoginHandler))

	return mux, nil
}

// sessionTTL returns how long a WebAuthn session must be kept in the cache.
// Since timeouts are enforced, session.Expires is always set. The fallback
// makes sure a session is never stored without expiry.
func sessionTTL(session *webauthn.SessionData) time.Duration {
	if ttl := time.Until(session.Expires); ttl > 0 {
		return ttl
	}

	return loginTimeout
}

func jsonResponse(w http.ResponseWriter, body any, code int) {
	w.Header().Add("Content-Type", "application/json")
	w.WriteHeader(code)

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	enc.Encode(body)
}
