package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const apiURL = "https://api.inexogy.com/public/v1"
const tokenURL = "https://idp.inexogy.com/realms/inexogy-general/protocol/openid-connect/token"

type endpointConfig struct {
	meter, usage, user, password string
	interval, timeout            time.Duration
	session                      *session
}
type session struct {
	mu           sync.Mutex
	token        string
	expires      time.Time
	scale        int64
	blockedUntil time.Time
}
type sample struct {
	remoteID string
	observed time.Time
	values   map[string]any
}

var meterPat = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)
var apiGate = make(chan struct{}, 1)

func parseConfig(m map[string]any) (endpointConfig, error) {
	c := endpointConfig{meter: value(m, "meter_id"), usage: value(m, "usage"), user: value(m, "user"), session: &session{}}
	c.password, _ = m["password"].(string)
	if !meterPat.MatchString(c.meter) || (c.usage != "grid" && c.usage != "pv") || !strings.Contains(c.user, "@") || len(c.user) > 256 || len(c.password) == 0 || len(c.password) > 1024 || strings.ContainsAny(c.user+c.password, "\x00\r\n") {
		return c, errors.New("invalid meter ID, usage or account credentials")
	}
	i, e := numeric(m, "interval_seconds", 60, 30, 3600)
	if e != nil {
		return c, e
	}
	t, e := numeric(m, "timeout_seconds", 15, 1, 60)
	if e != nil {
		return c, e
	}
	c.interval = time.Duration(i) * time.Second
	c.timeout = time.Duration(t) * time.Second
	return c, nil
}
func remoteID(c endpointConfig) string {
	x := sha256.Sum256([]byte(c.meter + "\x00" + c.usage))
	return "inexogy-" + hex.EncodeToString(x[:16])
}
func clientFor(c endpointConfig, allow []*net.IPNet) (*http.Client, func()) {
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: func(ctx context.Context, n, a string) (net.Conn, error) { return dialAllowed(ctx, n, a, allow) }}
	return &http.Client{Transport: tr, Timeout: c.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, tr.CloseIdleConnections
}
func collect(ctx context.Context, c endpointConfig, allow []*net.IPNet) (sample, error) {
	cl, done := clientFor(c, allow)
	defer done()
	return collectWithClient(ctx, c, cl)
}
func discover(ctx context.Context, c endpointConfig, allow []*net.IPNet) (sample, error) {
	return collect(ctx, c, allow)
}
func request(ctx context.Context, cl *http.Client, method, target, body, token string) (int, []byte, error) {
	req, e := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if e != nil {
		return 0, nil, errors.New("request setup failed")
	}
	req.Header.Set("Accept", "application/json, text/plain")
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, e := cl.Do(req)
	if e != nil {
		return 0, nil, errors.New("inexogy request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return resp.StatusCode, nil, errors.New("inexogy request refused")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 262145))
	if e != nil || len(b) > 262144 {
		return 0, nil, errors.New("invalid response size")
	}
	return 200, b, nil
}
func authorize(ctx context.Context, c endpointConfig, cl *http.Client) error {
	sess := c.session
	form := url.Values{"grant_type": {"password"}, "client_id": {"public-api-direct"}, "username": {c.user}, "password": {c.password}}
	status, b, e := request(ctx, cl, "POST", tokenURL, form.Encode(), "")
	if e != nil {
		if status == 400 || status == 401 || status == 403 {
			sess.blockedUntil = time.Now().Add(15 * time.Minute)
		}
		return e
	}
	var tok struct {
		Access  string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	if json.Unmarshal(b, &tok) != nil || len(tok.Access) < 1 || len(tok.Access) > 8192 || strings.ContainsAny(tok.Access, "\x00\r\n ") || tok.Expires < 10 || tok.Expires > 86400 {
		return errors.New("invalid token response")
	}
	sess.token = tok.Access
	sess.expires = time.Now().Add(time.Duration(tok.Expires-5) * time.Second)
	sess.scale = 0
	return nil
}
func collectWithClient(ctx context.Context, c endpointConfig, cl *http.Client) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	select {
	case apiGate <- struct{}{}:
		defer func() { <-apiGate }()
	case <-ctx.Done():
		return sample{}, ctx.Err()
	}
	sess := c.session
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if time.Now().Before(sess.blockedUntil) {
		return sample{}, errors.New("credential/rate backoff active")
	}
	for tries := 0; tries < 2; tries++ {
		if sess.token == "" || time.Now().After(sess.expires) {
			if e := authorize(ctx, c, cl); e != nil {
				return sample{}, e
			}
		}
		if sess.scale == 0 {
			status, b, e := request(ctx, cl, "GET", apiURL+"/meters", "", sess.token)
			if status == 401 {
				sess.token = ""
				continue
			}
			if status == 429 {
				sess.blockedUntil = time.Now().Add(time.Minute)
			}
			if e != nil {
				return sample{}, e
			}
			var meters []struct {
				ID    string `json:"meterId"`
				Scale int64  `json:"kWhScalingFactor"`
			}
			if json.Unmarshal(b, &meters) != nil {
				return sample{}, errors.New("invalid meter list")
			}
			found := 0
			var scale int64
			for _, m := range meters {
				if m.ID == c.meter {
					found++
					scale = m.Scale
				}
			}
			if found != 1 || scale <= 0 || scale > 1000000000000000 {
				return sample{}, errors.New("meter not uniquely authorized or scaling factor unavailable")
			}
			sess.scale = scale
		}
		params := url.Values{"meterId": {c.meter}, "fields": {"power,energy,energyOut"}}
		status, b, e := request(ctx, cl, "GET", apiURL+"/last_reading?"+params.Encode(), "", sess.token)
		if status == 401 {
			sess.token = ""
			sess.scale = 0
			continue
		}
		if status == 429 {
			sess.blockedUntil = time.Now().Add(time.Minute)
		}
		if e != nil {
			return sample{}, e
		}
		return parseReading(c, b, sess.scale, time.Now())
	}
	sess.blockedUntil = time.Now().Add(15 * time.Minute)
	return sample{}, errors.New("credentials rejected after documented reauthentication")
}
func parseReading(c endpointConfig, b []byte, scale int64, now time.Time) (sample, error) {
	bad := errors.New("missing, stale or invalid meter data")
	var d struct {
		Time   int64
		Values map[string]json.RawMessage
	}
	if json.Unmarshal(b, &d) != nil || scale <= 0 {
		return sample{}, bad
	}
	ts := time.UnixMilli(d.Time)
	if ts.After(now.Add(time.Minute)) || now.Sub(ts) > 5*time.Minute {
		return sample{}, bad
	}
	num := func(k string) (float64, bool) {
		var p *float64
		if json.Unmarshal(d.Values[k], &p) != nil || p == nil || math.IsNaN(*p) || math.IsInf(*p, 0) {
			return 0, false
		}
		return *p, true
	}
	p, ok := num("power")
	if !ok || math.Abs(p) > 1e12 {
		return sample{}, bad
	}
	v := map[string]any{}
	// Factual upstream power unit mW, PV sign explicitly selected by operator.
	if c.usage == "pv" {
		v["pv_power_w"] = -p / 1000
	} else {
		v["grid_power_w"] = p / 1000
	}
	for _, pair := range [][2]string{{"energy", "import_energy_kwh"}, {"energyOut", "export_energy_kwh"}} {
		if x, ok := num(pair[0]); ok && x >= 0 {
			v[pair[1]] = x / float64(scale)
		}
	}
	return sample{remoteID(c), ts, v}, nil
}
