package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const telemetryFixture = `{"site":{"instant_power":-500},"solar":{"instant_power":2500,"energy_exported":12345},"battery":{"instant_power":-900}}`
const idleFixture = `{"site":{"instant_power":0},"solar":{"instant_power":0,"energy_exported":12345},"battery":{"instant_power":0}}`

func mockGateway(t *testing.T, body string, expired bool) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var loginCount, reads atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/Basic":
			if r.Method != "POST" {
				t.Error("invalid login method")
				w.WriteHeader(405)
				return
			}
			var v map[string]any
			if json.NewDecoder(r.Body).Decode(&v) != nil || v["username"] != "customer" || v["email"] != "fixture@example.invalid" || v["password"] != "fixture-pass" || v["force_sm_off"] != false {
				w.WriteHeader(403)
				return
			}
			n := loginCount.Add(1)
			fmt.Fprintf(w, `{"token":"synthetic-session-%d"}`, n)
		case "/api/meters/aggregates", "/api/system_status/soe":
			if r.Method != "GET" {
				t.Error("non-read API call")
				w.WriteHeader(405)
				return
			}
			c, e := r.Cookie("AuthCookie")
			if e != nil || c.Value != fmt.Sprintf("synthetic-session-%d", loginCount.Load()) {
				w.WriteHeader(403)
				return
			}
			if reads.Add(1) == 1 && expired {
				w.WriteHeader(401)
				return
			}
			if r.URL.Path == "/api/meters/aggregates" {
				fmt.Fprint(w, body)
			} else {
				fmt.Fprint(w, `{"percentage":67.5}`)
			}
		default:
			t.Error("unexpected endpoint")
			w.WriteHeader(404)
		}
	}))
	return s, &loginCount, &reads
}
func certPEM(s *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
}
func fixtureVoucher(s *httptest.Server) map[string]any {
	return map[string]any{"endpoint": s.URL, "site_id": "fixture-pw", "email": "fixture@example.invalid", "password": "fixture-pass", "interval_seconds": 15}
}
func TestTelemetryProfilesAndReauthentication(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		power      []float64
	}{{"signed", telemetryFixture, []float64{-500, 2500, -900}}, {"true-zero", idleFixture, []float64{0, 0, 0}}} {
		t.Run(tc.name, func(t *testing.T) {
			s, login, reads := mockGateway(t, tc.body, true)
			defer s.Close()
			c, e := parseConfig(fixtureVoucher(s), certPEM(s))
			if e != nil {
				t.Fatal(e)
			}
			h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
			st, _ := h.stateFor(c)
			out, _, e := st.samplesDue(context.Background(), c)
			if e != nil || len(out) != 3 || login.Load() != 2 || reads.Load() != 3 {
				t.Fatal("session refresh or profiles failed", e)
			}
			for i, v := range tc.power {
				if out[i].Err != nil || out[i].Values["power"] != v {
					t.Fatal("signed power", out[i])
				}
			}
			if out[1].Values["energy"] != 12.345 || out[2].Values["soc"] != 67.5 {
				t.Fatal("scaled energy/SOC")
			}
			_, _, _ = st.samplesDue(context.Background(), c)
			if reads.Load() != 3 {
				t.Fatal("interval ignored")
			}
		})
	}
}
func TestMissingAndInvalidData(t *testing.T) {
	c := pollConfig{SiteID: "fixture"}
	out, e := meterRoles(c, []byte(`{"solar":{"instant_power":0},"battery":{"instant_power":1}}`), []byte(`{"percentage":101}`), time.Now())
	if e != nil || out[0].Err == nil || out[2].Err == nil || len(out[0].Values) != 0 || len(out[2].Values) != 0 || out[1].Values["power"] != 0.0 {
		t.Fatal("fabricated invalid values")
	}
	if _, ok := out[1].Values["energy"]; ok {
		t.Fatal("missing energy fabricated")
	}
	if _, e = meterRoles(c, []byte("not-json"), nil, time.Now()); e == nil {
		t.Fatal("malformed accepted")
	}
}
func TestStrictTrustAndNoCredentialWorkaround(t *testing.T) {
	s, _, _ := mockGateway(t, idleFixture, false)
	defer s.Close()
	v := fixtureVoucher(s)
	v["password"] = ""
	if _, e := parseConfig(v, certPEM(s)); e == nil {
		t.Fatal("missing password accepted")
	}
	v = fixtureVoucher(s)
	v["ca_pem"] = "bad"
	if _, e := parseConfig(v, certPEM(s)); e == nil {
		t.Fatal("missing trusted cert accepted")
	}
	v = fixtureVoucher(s)
	v["endpoint"] = "http://127.0.0.1"
	if _, e := parseConfig(v, certPEM(s)); e == nil {
		t.Fatal("plaintext credentials allowed")
	}
	// The private test Gateway's cert is trusted, but a DNS name outside its
	// SAN set must still fail. No InsecureSkipVerify or custom TLS bypass.
	c, e := parseConfig(fixtureVoucher(s), certPEM(s))
	if e != nil {
		t.Fatal(e)
	}
	client := makeHTTPClient(c)
	tr := client.Transport.(*http.Transport)
	tr.TLSClientConfig.ServerName = "not-in-operator-certificate.invalid"
	if _, _, err := request(context.Background(), client, "GET", c.Endpoint+"/api/meters/aggregates", "", ""); err == nil {
		t.Fatal("hostname validation bypassed")
	}
	c.Password = "wrong-explicit"
	h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
	st, _ := h.stateFor(c)
	if _, _, e = st.samplesDue(context.Background(), c); e == nil {
		t.Fatal("unauthorized login accepted")
	}
	c2 := c
	c2.Password = "other"
	st2, _ := h.stateFor(c2)
	if st == st2 || st.client == st2.client {
		t.Fatal("credential cache reused")
	}
}
func TestSDKDiscoveryAndMockReconcile(t *testing.T) {
	s, _, upstreamReads := mockGateway(t, telemetryFixture, false)
	defer s.Close()
	v := fixtureVoucher(s)
	h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
	d, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 10})
	if e != nil || len(d.List) != 3 {
		t.Fatal("discovery", e)
	}
	var records []map[string]any
	for _, x := range d.List {
		var p map[string]any
		json.Unmarshal([]byte(x.ProtocolConfig), &p)
		if p["device_number"] != x.DeviceNumber || !strings.HasPrefix(p["remote_id"].(string), "fixture-pw/") || strings.Contains(x.ProtocolConfig, "fixture-pass") || strings.Contains(x.ProtocolConfig, "fixture@example.invalid") || strings.Contains(x.ProtocolConfig, "BEGIN CERTIFICATE") {
			t.Fatal("identity or private field leak")
		}
		records = append(records, map[string]any{"id": x.DeviceNumber, "device_number": "svc-namespaced", "is_enabled": "enabled", "activate_flag": "active", "protocol_config": p, "voucher": map[string]any{"username": "test-token"}})
	}
	var enabled atomic.Bool
	enabled.Store(true)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-runtime" {
			w.WriteHeader(403)
			return
		}
		rr := records
		if !enabled.Load() {
			rr = nil
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"voucher": v, "devices": rr}}})
	}))
	defer backend.Close()
	h.info = sdk.ConnectorInfo{BackendURL: backend.URL, RuntimeToken: "test-runtime", ServiceIdentifier: "powerwall-local"}
	client := sdk.NewPlatformClient(h.info, nil)
	if e := reconcileOnce(context.Background(), client, h); e != nil || len(h.jobs()) != 1 {
		t.Fatal("SDK reconcile", e)
	}
	count := 0
	h.publishOverride = func(id, token string, p map[string]any, online bool) error {
		if token != "test-token" || !online || p == nil {
			t.Fatal("publication wrong")
		}
		count++
		return nil
	}
	h.runJob(context.Background(), h.jobs()[0])
	if count != 3 {
		t.Fatal("missing publication")
	}
	stale := h.jobs()[0]
	for i, r := range records {
		if i == 0 {
			r["is_enabled"] = "disabled"
		} else if i == 1 {
			r["activate_flag"] = "inactive"
		} else {
			delete(r, "is_enabled")
		}
	}
	if e := reconcileOnce(context.Background(), client, h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("revoked/unknown binding accepted", e)
	}
	oldState, _ := h.stateFor(stale.cfg)
	oldState.next = time.Now().Add(-time.Minute)
	readCount := upstreamReads.Load()
	h.runJob(context.Background(), stale)
	if count != 3 || upstreamReads.Load() != readCount {
		t.Fatal("stale binding published")
	}
	enabled.Store(false)
	if e := reconcileOnce(context.Background(), client, h); e != nil || len(h.jobs()) != 0 {
		t.Fatal("unbind", e)
	}
	sv := httptest.NewServer(sdk.NewServer(h.info, h))
	defer sv.Close()
	rsp, e := http.Post(sv.URL+"/api/v1/device/command", "application/json", strings.NewReader("{\"device_id\":\"x\",\"command\":{\"set\":1}}"))
	if e != nil {
		t.Fatal(e)
	}
	rsp.Body.Close()
	if rsp.StatusCode < 300 {
		t.Fatal("power control accepted")
	}
}

func TestAuthorizationDenialIsTerminalForBindingConfig(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		loginCode, aggregateCode, wantLogins int
	}{
		{"login-denied", 403, 200, 1},
		{"role-denied", 200, 403, 1},
		{"expired-twice", 200, 401, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logins, reads atomic.Int32
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/login/Basic":
					logins.Add(1)
					if tc.loginCode != 200 {
						w.WriteHeader(tc.loginCode)
						return
					}
					fmt.Fprint(w, `{"token":"synthetic-session"}`)
				case "/api/meters/aggregates":
					reads.Add(1)
					w.WriteHeader(tc.aggregateCode)
				default:
					t.Error("unexpected API request", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			c, err := parseConfig(fixtureVoucher(s), certPEM(s))
			if err != nil {
				t.Fatal(err)
			}
			h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
			st, _ := h.stateFor(c)
			got, seq, err := st.samplesDue(context.Background(), c)
			if !errors.Is(err, errCustomerDenied) || len(got) != 0 || st.token != "" || int(logins.Load()) != tc.wantLogins {
				t.Fatalf("denial must fail closed: err=%v logins=%d", err, logins.Load())
			}
			readCount := reads.Load()
			st.next = time.Now().Add(-time.Minute)
			got, seq2, err := st.samplesDue(context.Background(), c)
			if !errors.Is(err, errCustomerDenied) || len(got) != 0 || seq2 != seq || int(logins.Load()) != tc.wantLogins || reads.Load() != readCount {
				t.Fatal("explicit rejection retried or published")
			}
			c.Password = "different-explicit-approved-password"
			fresh, _ := h.stateFor(c)
			if fresh == st || fresh.err != nil || fresh.token != "" {
				t.Fatal("replacement credential reused denied state")
			}
		})
	}
}

func TestUnavailableSOEDoesNotFabricateBatteryOrSuppressValidMeters(t *testing.T) {
	var logins atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/Basic":
			logins.Add(1)
			fmt.Fprint(w, `{"token":"synthetic-session"}`)
		case "/api/meters/aggregates":
			fmt.Fprint(w, telemetryFixture)
		case "/api/system_status/soe":
			w.WriteHeader(404)
		default:
			t.Error("unexpected API request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	v := fixtureVoucher(s)
	h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
	c, err := parseConfig(v, certPEM(s))
	if err != nil {
		t.Fatal(err)
	}
	state, _ := h.stateFor(c)
	samples, _, err := state.samplesDue(context.Background(), c)
	if err != nil || len(samples) != 3 || samples[0].Err != nil || samples[1].Err != nil || samples[2].Err == nil || len(samples[2].Values) != 0 {
		t.Fatalf("incomplete battery, valid aggregate roles: %+v err=%v", samples, err)
	}
	d, err := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v), Page: 1, PageSize: 10})
	if err != nil || len(d.List) != 2 || logins.Load() != 1 {
		t.Fatalf("unsupported role discovery: count=%d err=%v", len(d.List), err)
	}
	for _, x := range d.List {
		if strings.Contains(x.ProtocolConfig, "/battery") {
			t.Fatal("incomplete battery advertised")
		}
	}
}

func TestDeniedOfflineStatusCanRecoverMQTTWithoutRelogin(t *testing.T) {
	var logins atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/login/Basic" {
			t.Error("unexpected read after denial")
		}
		logins.Add(1)
		w.WriteHeader(403)
	}))
	defer s.Close()
	h := newHandler(sdk.ConnectorInfo{}, certPEM(s))
	v := fixtureVoucher(s)
	v["remote_id"] = "fixture-pw/grid"
	if err := h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: "fixture-device", AccessToken: "fixture-token", DeviceConfig: v}); err != nil {
		t.Fatal(err)
	}
	publishes := 0
	h.publishOverride = func(id, token string, payload map[string]any, online bool) error {
		publishes++
		if online || len(payload) != 0 {
			t.Fatal("denied state emitted telemetry")
		}
		if publishes == 1 {
			return errors.New("synthetic broker unavailable")
		}
		return nil
	}
	j := h.jobs()[0]
	h.runJob(context.Background(), j)
	h.runJob(context.Background(), j)
	if publishes != 1 || logins.Load() != 1 {
		t.Fatal("unbounded retry")
	}
	h.bound["fixture-device"].nextPublish = time.Now().Add(-time.Second)
	h.runJob(context.Background(), j)
	h.runJob(context.Background(), j)
	if publishes != 2 || logins.Load() != 1 || h.bound["fixture-device"].lastSeq == 0 {
		t.Fatal("offline status lost or upstream login retried")
	}
}

func TestStockCompactVoucherAndOperatorTrust(t *testing.T) {
	s, loginCount, _ := mockGateway(t, telemetryFixture, false)
	defer s.Close()
	cert := base64.StdEncoding.EncodeToString(s.Certificate().Raw)
	pem, err := operatorCAPEM(cert)
	if err != nil || pem != certPEM(s) || len(cert) > 8192 {
		t.Fatal("operator DER trust anchor did not roundtrip")
	}
	for _, invalid := range []string{"", cert + "\n", "bad", strings.Repeat("A", 8200), base64.StdEncoding.EncodeToString([]byte(certPEM(s)))} {
		if _, e := operatorCAPEM(invalid); e == nil {
			t.Fatal("invalid secret accepted")
		}
	}
	v := fixtureVoucher(s)
	old := clone(v)
	old["ca_pem"] = certPEM(s)
	if len(marshal(old)) <= 999 || len(marshal(v)) >= 999 {
		t.Fatal("expected stock unfit PEM and compact voucher", len(marshal(old)), len(marshal(v)))
	}
	h := newHandler(sdk.ConnectorInfo{}, pem)
	if _, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(old)}); e == nil {
		t.Fatal("oversize legacy voucher accepted")
	}
	v["ca_b64"] = cert
	if _, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v)}); e == nil {
		t.Fatal("override accepted")
	}
	if loginCount.Load() != 0 {
		t.Fatal("invalid voucher contacted fixture")
	}
	delete(v, "ca_b64")
	form, e := h.FormConfig(context.Background())
	if e != nil || strings.Contains(marshal(form), "ca_pem") || strings.Contains(marshal(form), "ca_b64") {
		t.Fatal("operator trust exposed in tenant form")
	}
	out, e := h.ListDevices(context.Background(), sdk.DeviceListRequest{Voucher: marshal(v)})
	if e != nil || len(out.List) != 3 {
		t.Fatal("compact voucher failed", e)
	}
}
