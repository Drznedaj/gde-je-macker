package push

import (
	"encoding/json"
	"net/http"
)

// MountKey registers GET /push/vapid-key on the versioned mux. The public key
// is what the browser needs as applicationServerKey when it subscribes.
func MountKey(v1 *http.ServeMux, publicKey string) {
	if publicKey == "" {
		return
	}
	body, _ := json.Marshal(map[string]string{"public_key": publicKey})
	v1.HandleFunc("GET /push/vapid-key", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_, _ = w.Write(body)
	})
}
