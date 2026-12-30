package middleware

import (
	"context"

	auth "github.com/nicklasjeppesen/going_internal/super/auth"
	constants "github.com/nicklasjeppesen/going_internal/super/constants"
	"github.com/nicklasjeppesen/going_internal/super/request"
	"github.com/nicklasjeppesen/going_internal/super/route"

	//. "github.com/nicklasjeppesen/going_internal/internal/super/inertiajs"
	"net/http"
	"strings"

	security "github.com/nicklasjeppesen/going_internal/super/security"
)

// JWTMiddleware lets only logged in users through, and puts the user's id in the
// request's context (r.Auth().ID()).
//
// Without a login cookie a browser is sent to the route named "login". Anything
// else gets 401: another caller than a browser showing a page, or an app without
// a route of that name. A token that is invalid, expired or logged out is 401.
func JWTMiddleware(next request.Handler) request.Handler {
	return func(req *request.Requestbase) {
		cookie, err := req.R.Cookie(constants.Auth_token)

		// Check if cookie for login token exists
		if err != nil || cookie.Value == "" {
			// Not back to the page the user came from: that one often needs a
			// login too, and the browser would go round between the two.
			login, err := route.URL("login")
			if err != nil || login == req.R.URL.Path || !strings.Contains(req.R.Header.Get("Accept"), "text/html") {
				http.Error(req.W, "Log in first", http.StatusUnauthorized)
				return
			}
			http.Redirect(req.W, req.R, login, http.StatusSeeOther)
			return
		}

		// Validate login token
		svc := security.NewJWTService()
		token, claim, err := svc.Verify(cookie.Value)

		// A token is only valid while its session is: logout revokes it.
		if err != nil || !token.Valid || !auth.SessionValid(req.R.Context(), claim.Subject, claim.SessionID) {
			http.Error(req.W, "Invalid token", http.StatusUnauthorized)
			return
		}

		authId := claim.Subject
		ctx := context.WithValue(req.R.Context(), constants.Auth_id, authId)
		next(req.Withcontext(ctx))
	}
}
