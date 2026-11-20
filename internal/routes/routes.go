package routes

import (
	"net/http"

	authhandler "apis.iuqt/internal/modules/auth/handler"
	friendshandler "apis.iuqt/internal/modules/friends/handler"
	usershandler "apis.iuqt/internal/modules/users/handler"
)

// Register mounts top-level HTTP routes.
func Register(mux *http.ServeMux, auth *authhandler.Handler, users *usershandler.Handler, friends *friendshandler.Handler) {
	if auth != nil {
		auth.RegisterRoutes(mux)
	}
	if users != nil {
		users.RegisterRoutes(mux)
	}
	if friends != nil {
		friends.RegisterRoutes(mux)
	}
}
