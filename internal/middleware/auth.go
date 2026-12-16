package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/bufbuild/connect-go"
	commonv1 "github.com/tierklinik-dobersberg/apis/gen/go/tkd/common/v1"
	"github.com/tierklinik-dobersberg/apis/pkg/log"
	"github.com/tierklinik-dobersberg/cis-idm/internal/jwt"
	"golang.org/x/exp/slices"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

var (
	claimsContextKey    = struct{ s string }{s: "claims-context-key"}
	tokenContextKey     = struct{ s string }{s: "token-context-key"}
	authErrorContextKey = struct{ s string }{s: "auth-error-context-key"}
)

// ContextWithAuthError returns a new context.Context that carries the error
// returned by AuthenticateRequest for a request that provided a token.
func ContextWithAuthError(ctx context.Context, err error) context.Context {
	return context.WithValue(ctx, authErrorContextKey, err)
}

// AuthErrorFromContext returns the authentication error stored in ctx, or nil.
func AuthErrorFromContext(ctx context.Context) error {
	err, _ := ctx.Value(authErrorContextKey).(error)
	return err
}

// unauthenticatedError returns the error reported to clients of a method that
// requires authentication if the request has no valid token. Known token errors
// are reported as is, any other error is hidden to not leak internal details.
func unauthenticatedError(ctx context.Context) *connect.Error {
	err := AuthErrorFromContext(ctx)

	switch {
	case err == nil:
		err = errors.New("no access token provided")
	case errors.Is(err, ErrInvalidAPIToken), errors.Is(err, ErrTokenExpired), errors.Is(err, ErrTokenRejected):
		// safe to report
	default:
		err = errors.New("invalid access token")
	}

	return connect.NewError(connect.CodeUnauthenticated, err)
}

// ContextWithClaims returns a new context.Context with claims attached.
// Use ClaimsFromContext to retrieve the claims.
func ContextWithClaims(ctx context.Context, claims *jwt.Claims) context.Context {
	return context.WithValue(ctx, claimsContextKey, claims)
}

// ClaimsFromContext returns the JWT claims associated with ctx.
func ClaimsFromContext(ctx context.Context) *jwt.Claims {
	claims, _ := ctx.Value(claimsContextKey).(*jwt.Claims)
	return claims
}

func ContextWithToken(ctx context.Context, token string) context.Context {
	return context.WithValue(ctx, tokenContextKey, token)
}

func TokenFromContext(ctx context.Context) string {
	token, _ := ctx.Value(tokenContextKey).(string)
	return token
}

func NewAuthInterceptor(registry *protoregistry.Files) connect.UnaryInterceptorFunc {
	interceptor := func(next connect.UnaryFunc) connect.UnaryFunc {
		return connect.UnaryFunc(func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			parts := strings.Split(req.Spec().Procedure, "/")

			methodDesc := getMethodDesc(registry, parts[1], parts[2])
			if methodDesc == nil {
				return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to find method descriptor for %s", req.Spec().Procedure))
			}

			l := log.L(ctx).With("method", methodDesc.FullName())

			claims := ClaimsFromContext(ctx)

			opts, ok := proto.GetExtension(methodDesc.Options(), commonv1.E_Auth).(*commonv1.AuthDecorator)

			if ok && opts != nil {
				switch opts.Require {
				case commonv1.AuthRequirement_AUTH_REQ_REQUIRED:
					l.Debug("service method requires authentication")
					if claims == nil {
						return nil, unauthenticatedError(ctx)
					}

					// make sure the user has at least one of the required roles assigned
					if len(opts.AllowedRoles) > 0 {
						isAllowed := false

						for _, allowedRole := range opts.AllowedRoles {
							if slices.Contains(claims.AppMetadata.Authorization.Roles, allowedRole) {
								isAllowed = true
								break
							}
						}

						if !isAllowed {
							return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("access token does not include one of the required roles"))
						}
					}

				case commonv1.AuthRequirement_AUTH_REQ_UNSPECIFIED:
					// nothing to do
				default:
					l.With("requirement", opts.String()).Info("unhandeled authentication requirement")
				}
			} else {
				l.Debug("no authentication requirement specified for service method")
			}

			ctx = log.WithLogger(ctx, l)

			return next(ctx, req)
		})
	}

	return interceptor
}

func getMethodDesc(reg *protoregistry.Files, fqServiceName string, methodName string) protoreflect.MethodDescriptor {
	serviceNameParts := strings.Split(fqServiceName, ".")
	serviceName := serviceNameParts[len(serviceNameParts)-1]

	var methodDesc protoreflect.MethodDescriptor

	reg.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(fqServiceName, string(fd.FullName())) {
			serviceDesc := fd.Services().ByName(protoreflect.Name(serviceName))
			if serviceDesc != nil {

				methodDesc = serviceDesc.Methods().ByName(protoreflect.Name(methodName))
				if methodDesc != nil {
					return false
				}
			}
		}

		return true
	})

	return methodDesc
}

func FindCookie(cookieName string, headers http.Header) *http.Cookie {
	// we create a dummy http request so we can use the cookie parser
	// from the stdlib which is, unfortunately, not exported for direct
	// use.
	dummyReq := http.Request{Header: headers}

	cookies := dummyReq.Cookies()
	for _, cookie := range cookies {
		if cookie.Name == cookieName {
			return cookie
		}
	}

	return nil
}
