package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type pollConfig struct {
	Endpoint, SiteID, Email, Password, CAPEM string
	IntervalSeconds, TimeoutSeconds          int
}
type sample struct {
	ID, Name string
	Values   map[string]any
	Observed time.Time
	Err      error
}
type pollError struct {
	reason     string
	retryAfter time.Duration
}

func (e *pollError) Error() string { return e.reason }

// A rejected ordinary customer account must not trigger recurring logins.
var errCustomerDenied = errors.New("Gateway customer authorization rejected; update authorized connection configuration")

var sitePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$")

// The stock service_access voucher is constrained to 999 characters. The
// operator supplies one trust anchor through the signed catalog's env_user;
// no voucher can replace the installed trust root.
func operatorCAPEM(encoded string) (string, error) {
	if len(encoded) == 0 || len(encoded) > 8192 {
		return "", errors.New("operator Gateway certificate required")
	}
	der, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(der) != encoded {
		return "", errors.New("invalid operator Gateway certificate encoding")
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
		return "", errors.New("invalid or expired operator Gateway certificate")
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), nil
}
func parseConfig(v map[string]any, approvedCAPEM string) (pollConfig, error) {
	if _, supplied := v["ca_pem"]; supplied {
		return pollConfig{}, errors.New("voucher cannot override operator Gateway trust")
	}
	if _, supplied := v["ca_b64"]; supplied {
		return pollConfig{}, errors.New("voucher cannot override operator Gateway trust")
	}
	c := pollConfig{Endpoint: strings.TrimRight(value(v, "endpoint"), "/"), SiteID: value(v, "site_id"), Email: value(v, "email"), CAPEM: approvedCAPEM, IntervalSeconds: 30, TimeoutSeconds: 8}
	c.Password, _ = v["password"].(string)
	if n, p := v["interval_seconds"]; p {
		switch x := n.(type) {
		case float64:
			if x != math.Trunc(x) || x < 15 || x > 86400 {
				return c, errors.New("invalid poll interval")
			}
			c.IntervalSeconds = int(x)
		case int:
			c.IntervalSeconds = x
		case string:
			i, e := strconv.Atoi(x)
			if e != nil {
				return c, errors.New("invalid interval")
			}
			c.IntervalSeconds = i
		default:
			return c, errors.New("invalid interval")
		}
	}
	u, e := url.Parse(c.Endpoint)
	if e != nil || len(c.Endpoint) > 255 || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.Scheme != "https" {
		return c, errors.New("endpoint must be HTTPS origin only")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && blockedAddress(ip) {
		return c, errors.New("blocked endpoint")
	}
	if !sitePattern.MatchString(c.SiteID) || c.IntervalSeconds < 15 || c.IntervalSeconds > 86400 || c.Email == "" || len(c.Email) > 254 || c.Password == "" || len(c.Password) > 256 || strings.ContainsAny(c.Email+c.Password, "\r\n") {
		return c, errors.New("explicit credentials, site identity and interval required")
	}
	pool := x509.NewCertPool()
	if len(c.CAPEM) > 128<<10 || !pool.AppendCertsFromPEM([]byte(c.CAPEM)) {
		return c, errors.New("operator-approved trusted CA/certificate PEM required")
	}
	return c, nil
}
func groupKey(c pollConfig) string {
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func deviceNumber(c pollConfig, id string) string {
	h := sha256.Sum256([]byte(strings.ToLower(c.Endpoint) + "\x00" + id))
	return "pw-" + hex.EncodeToString(h[:12])
}
func validRoleID(c pollConfig, id string) bool {
	return id == c.SiteID+"/grid" || id == c.SiteID+"/pv" || id == c.SiteID+"/battery"
}

// The only POST is regular authorized customer login. All telemetry paths are
// fixed GETs, never caller-controlled URLs, settings, or power commands.
func request(ctx context.Context, h *http.Client, method, target, body, token string) ([]byte, int, error) {
	req, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		return nil, 0, errors.New("invalid local request")
	}
	req.Header.Set("Accept", "application/json")
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "AuthCookie", Value: token, Secure: true, HttpOnly: true})
	}
	rsp, e := h.Do(req)
	if e != nil {
		return nil, 0, errors.New("trusted Gateway HTTPS connection unavailable")
	}
	defer rsp.Body.Close()
	if rsp.StatusCode == 429 {
		return nil, 429, &pollError{"Gateway rate limited", time.Minute}
	}
	if rsp.StatusCode != 200 {
		return nil, rsp.StatusCode, nil
	}
	b, e := io.ReadAll(io.LimitReader(rsp.Body, 2<<20+1))
	if e != nil || len(b) > 2<<20 {
		return nil, 0, errors.New("oversized or unreadable reply")
	}
	return b, 200, nil
}

var tokenPattern = regexp.MustCompile("^[A-Za-z0-9._~+/-]+={0,2}$")

func login(ctx context.Context, c pollConfig, h *http.Client) (string, error) {
	payload, _ := json.Marshal(map[string]any{"username": "customer", "email": c.Email, "password": c.Password, "force_sm_off": false})
	b, code, e := request(ctx, h, "POST", c.Endpoint+"/api/login/Basic", string(payload), "")
	if e != nil {
		return "", e
	}
	if code == 401 || code == 403 {
		return "", errCustomerDenied
	}
	if code != 200 {
		return "", &pollError{"customer login unavailable", time.Minute}
	}
	var info struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &info) != nil || len(info.Token) > 4096 || !tokenPattern.MatchString(info.Token) {
		return "", errors.New("invalid customer session reply")
	}
	return info.Token, nil
}

type meter struct {
	Power    *float64 `json:"instant_power"`
	Exported *float64 `json:"energy_exported"`
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func meterRoles(c pollConfig, body []byte, soe []byte, now time.Time) ([]sample, error) {
	var m map[string]meter
	if json.Unmarshal(body, &m) != nil || m == nil {
		return nil, errors.New("invalid Gateway aggregates")
	}
	var battery struct {
		Percentage *float64 `json:"percentage"`
	}
	socErr := json.Unmarshal(soe, &battery) != nil
	out := []sample{}
	for _, role := range []struct{ logical, key string }{{"grid", "site"}, {"pv", "solar"}, {"battery", "battery"}} {
		s := sample{ID: c.SiteID + "/" + role.logical, Name: role.logical, Values: map[string]any{}, Observed: now}
		data, ok := m[role.key]
		if !ok || data.Power == nil || !finite(*data.Power) {
			s.Err = errors.New("missing or invalid aggregate power")
			out = append(out, s)
			continue
		}
		s.Values["power"] = *data.Power // preserve gateway's original sign
		if role.logical == "pv" && data.Exported != nil && finite(*data.Exported) && *data.Exported >= 0 {
			s.Values["energy"] = *data.Exported / 1000
		}
		if role.logical == "battery" {
			if socErr || battery.Percentage == nil || !finite(*battery.Percentage) || *battery.Percentage < 0 || *battery.Percentage > 100 {
				s.Err = errors.New("missing or invalid battery SOC")
				s.Values = map[string]any{}
			} else {
				s.Values["soc"] = *battery.Percentage
			}
		}
		out = append(out, s)
	}
	return out, nil
}
func poll(ctx context.Context, c pollConfig, h *http.Client, now time.Time, token *string) ([]sample, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if *token == "" {
			s, e := login(ctx, c, h)
			if e != nil {
				return nil, e
			}
			*token = s
		}
		b, code, e := request(ctx, h, "GET", c.Endpoint+"/api/meters/aggregates", "", *token)
		if e != nil {
			return nil, e
		}
		if code == 403 {
			*token = ""
			return nil, errCustomerDenied
		}
		if code == 401 {
			*token = ""
			continue
		}
		if code != 200 {
			return nil, errors.New("Gateway aggregates unavailable")
		}
		soc, code, e := request(ctx, h, "GET", c.Endpoint+"/api/system_status/soe", "", *token)
		if e != nil {
			return nil, e
		}
		if code == 403 {
			*token = ""
			return nil, errCustomerDenied
		}
		if code == 401 {
			*token = ""
			continue
		}
		if code == 404 || code == 501 {
			// The independently documented aggregate meter can still be read.
			// Never synthesize a battery SOC or declare an incomplete battery online.
			return meterRoles(c, b, nil, now)
		}
		if code != 200 {
			return nil, errors.New("Gateway SOC unavailable")
		}
		return meterRoles(c, b, soc, now)
	}
	return nil, errCustomerDenied
}
