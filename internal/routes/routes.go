package routes

import (
	"net/http"

	authhandler "apis.iuqt/internal/modules/auth/handler"
	chathandler "apis.iuqt/internal/modules/chat/handler"
	countrieshandler "apis.iuqt/internal/modules/countries/handler"
	deviceshandler "apis.iuqt/internal/modules/devices/handler"
	friendshandler "apis.iuqt/internal/modules/friends/handler"
	livehandler "apis.iuqt/internal/modules/live/handler"
	mediahandler "apis.iuqt/internal/modules/media/handler"
	opshandler "apis.iuqt/internal/modules/ops"
	usershandler "apis.iuqt/internal/modules/users/handler"
	"apis.iuqt/pkg/utils"
)

// Register mounts top-level HTTP routes.
func Register(
	mux *http.ServeMux,
	auth *authhandler.Handler,
	users *usershandler.Handler,
	friends *friendshandler.Handler,
	chat *chathandler.Handler,
	media *mediahandler.Handler,
	live *livehandler.Handler,
	devices *deviceshandler.Handler,
	countries *countrieshandler.Handler,
	ops *opshandler.Handler,
) {
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		utils.JSON(w, http.StatusOK, map[string]string{
			"message": "server is running",
		})
	})

	if countries != nil {
		countries.RegisterRoutes(mux)
	}
	if auth != nil {
		auth.RegisterRoutes(mux)
	}
	if users != nil {
		users.RegisterRoutes(mux)
	}
	if friends != nil {
		friends.RegisterRoutes(mux)
	}
	if chat != nil {
		chat.RegisterRoutes(mux)
	}
	if media != nil {
		media.RegisterRoutes(mux)
	}
	if live != nil {
		live.RegisterRoutes(mux)
	}
	if devices != nil {
		devices.RegisterRoutes(mux)
	}
	if ops != nil {
		ops.RegisterRoutes(mux)
	}
}
