package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFixtureIndependentAuthentication(t *testing.T) {
	var mode atomic.Int32
	s := httptest.NewTLSServer(fixture(func() string {
		if mode.Load() == 1 {
			return "deny-a"
		}
		if mode.Load() == 2 {
			return "recovered-a"
		}
		return "normal"
	}))
	defer s.Close()
	client := s.Client()
	login := func(email, pw string) (string, int) {
		b, _ := json.Marshal(map[string]any{"username": "customer", "email": email, "password": pw, "force_sm_off": false})
		rsp, err := client.Post(s.URL+"/api/login/Basic", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer rsp.Body.Close()
		var v map[string]string
		_ = json.NewDecoder(rsp.Body).Decode(&v)
		return v["token"], rsp.StatusCode
	}
	read := func(token string) (int, string) {
		req, _ := http.NewRequest("GET", s.URL+"/api/meters/aggregates", nil)
		req.AddCookie(&http.Cookie{Name: "AuthCookie", Value: token})
		rsp, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer rsp.Body.Close()
		b, _ := io.ReadAll(rsp.Body)
		return rsp.StatusCode, string(b)
	}
	a, c := login("a@example.invalid", "fixture-approved-a")
	if c != 200 || a == "" {
		t.Fatal("A login")
	}
	b, c := login("b@example.invalid", "fixture-approved-b")
	if c != 200 || b == "" || b == a {
		t.Fatal("B login")
	}
	if _, c = login("a@example.invalid", "incorrect"); c != 403 {
		t.Fatal("wrong creds")
	}
	if c, _ := read("made-up"); c != 403 {
		t.Fatal("forged token")
	}
	if c, got := read(a); c != 200 || !strings.Contains(got, `"instant_power":-500`) {
		t.Fatal("A wrong read")
	}
	if c, got := read(b); c != 200 || !strings.Contains(got, `"instant_power":0`) {
		t.Fatal("B wrong read")
	}
	mode.Store(1)
	if c, _ := read(a); c != 403 {
		t.Fatal("revoked A")
	}
	if _, c = login("a@example.invalid", "fixture-approved-a"); c != 403 {
		t.Fatal("revoked A login")
	}
	if c, _ := read(b); c != 200 {
		t.Fatal("B incorrectly denied")
	}
	mode.Store(2)
	if c, _ := read(a); c != 403 {
		t.Fatal("old token reauthorized")
	}
	if _, c = login("a@example.invalid", "fixture-approved-a"); c != 403 {
		t.Fatal("old credential reauthorized")
	}
	a2, c := login("a@example.invalid", "fixture-approved-a2")
	if c != 200 || a2 == a {
		t.Fatal("new explicit auth")
	}
	if c, _ := read(a2); c != 200 {
		t.Fatal("new session denied")
	}
}
