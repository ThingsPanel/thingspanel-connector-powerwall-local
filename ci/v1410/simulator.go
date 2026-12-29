// This synthetic HTTPS fixture executes only inside a disposable CI runner.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

func mode() string { b, _ := os.ReadFile("/fixture/mode"); return strings.TrimSpace(string(b)) }
func fixture(mode func() string) http.Handler {
	m := http.NewServeMux()
	var mu sync.Mutex
	type identity struct{ account, mode string }
	issued := map[string]identity{}
	m.HandleFunc("/api/login/Basic", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		var b struct {
			Username string `json:"username"`
			Email    string `json:"email"`
			Password string `json:"password"`
			Force    *bool  `json:"force_sm_off"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b) != nil || b.Username != "customer" || b.Force == nil || *b.Force {
			w.WriteHeader(403)
			return
		}
		if b.Email == "a@example.invalid" {
			fmt.Println("LOGIN_A")
		} else if b.Email == "b@example.invalid" {
			fmt.Println("LOGIN_B")
		}
		var account string
		switch {
		case b.Email == "a@example.invalid" && ((mode() == "normal" && b.Password == "fixture-approved-a") || (mode() == "recovered-a" && b.Password == "fixture-approved-a2")):
			account = "A"
		case b.Email == "b@example.invalid" && b.Password == "fixture-approved-b":
			account = "B"
		default:
			w.WriteHeader(403)
			return
		}
		var opaque [24]byte
		if _, err := rand.Read(opaque[:]); err != nil {
			w.WriteHeader(500)
			return
		}
		token := hex.EncodeToString(opaque[:])
		mu.Lock()
		issued[token] = identity{account, mode()}
		mu.Unlock()
		fmt.Fprintf(w, `{"token":"%s"}`, token)
	})
	handler := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			w.WriteHeader(405)
			return
		}
		c, e := r.Cookie("AuthCookie")
		if e != nil {
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		id, known := issued[c.Value]
		mu.Unlock()
		if !known {
			w.WriteHeader(403)
			return
		}
		a := id.account
		if a == "A" && (mode() == "deny-a" || id.mode != mode()) {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/api/system_status/soe" {
			fmt.Fprint(w, `{"percentage":67.5}`)
			return
		}
		if a == "A" {
			fmt.Fprint(w, `{"site":{"instant_power":-500},"solar":{"instant_power":2500,"energy_exported":12345},"battery":{"instant_power":-900}}`)
		} else {
			fmt.Fprint(w, `{"site":{"instant_power":0},"solar":{"instant_power":1200},"battery":{"instant_power":20}}`)
		}
	}
	m.HandleFunc("/api/meters/aggregates", handler)
	m.HandleFunc("/api/system_status/soe", handler)
	return m
}
func main() {
	s := &http.Server{Addr: ":8443", Handler: fixture(mode), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(s.ListenAndServeTLS("/fixture/cert.pem", "/fixture/key.pem"))
}
