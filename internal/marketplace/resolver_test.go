package marketplace

import (
	"net/http"
)

func serveWellKnown(mux *http.ServeMux, instanceID string) {
	mux.HandleFunc("/.well-known/agent-marketplace.json", func(w http.ResponseWriter, r *http.Request) {
		writeTestWellKnown(w, instanceID)
	})
}
