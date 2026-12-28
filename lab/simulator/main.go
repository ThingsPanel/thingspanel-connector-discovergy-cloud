package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

func send(w http.ResponseWriter, obj any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(obj)
}
func main() {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "idp.inexogy.com" && r.Method == "POST" && r.URL.Path == "/realms/inexogy-general/protocol/openid-connect/token" {
			r.ParseForm()
			u := strings.Split(r.Form.Get("username"), "@")[0]
			if r.Form.Get("grant_type") != "password" || r.Form.Get("client_id") != "public-api-direct" || r.Form.Get("password") != "fixture-password" || (u != "grid" && u != "pv") {
				w.WriteHeader(401)
				return
			}
			send(w, map[string]any{"access_token": "fixture-" + u, "expires_in": 60})
			return
		}
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer fixture-")
		if r.Host != "api.inexogy.com" || r.Method != "GET" || (auth != "grid" && auth != "pv") {
			w.WriteHeader(401)
			return
		}
		id := "meter-" + auth
		switch r.URL.Path {
		case "/public/v1/meters":
			send(w, []map[string]any{{"meterId": id, "kWhScalingFactor": 10000000000}})
		case "/public/v1/last_reading":
			if r.URL.Query().Get("meterId") != id || r.URL.Query().Get("fields") != "power,energy,energyOut" {
				w.WriteHeader(403)
				return
			}
			var state struct{ Phase string }
			body, _ := os.ReadFile("/fixture/state.json")
			json.Unmarshal(body, &state)
			power := -123000
			if auth == "pv" {
				power = -200000
			}
			var energy int64 = 2000000000
			var out int64 = 1000000000
			if state.Phase == "recovery" {
				power = 0
				energy = 3000000000
				out = 1500000000
			}
			send(w, map[string]any{"time": time.Now().UnixMilli(), "values": map[string]any{"power": power, "energy": energy, "energyOut": out}})
		default:
			w.WriteHeader(404)
		}
	})
	if e := http.ListenAndServeTLS(":443", "/fixture/server.crt", "/fixture/server.key", h); e != nil {
		panic(e)
	}
}
