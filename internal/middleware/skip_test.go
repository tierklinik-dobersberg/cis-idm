package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSkipTokenVerification(t *testing.T) {
	cases := map[string]bool{
		"/validate":                                    true,
		"/webauthn/login/begin/":                       true,
		"/webauthn/login/begin/alice":                  true,
		"/webauthn/login/finish":                       true,
		"/webauthn/registration/begin":                 false,
		"/webauthn/registration/finish":                false,
		"/tkd.idm.v1.SelfServiceService/ListAPITokens": false,
		"/":           false,
		"/validate/x": false,
	}

	for path, expected := range cases {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		require.Equal(t, expected, SkipTokenVerification(req), path)
	}
}
