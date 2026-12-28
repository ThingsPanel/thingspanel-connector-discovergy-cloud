package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func cfg(t *testing.T, usage string) endpointConfig {
	c, e := parseConfig(map[string]any{"meter_id": "meter-1", "usage": usage, "user": "fixture@example.invalid", "password": "fixture+pass"})
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func fixture(now time.Time, power string) string {
	return fmt.Sprintf(`{"time":%d,"values":{"power":%s,"energy":2000000000,"energyOut":1000000000}}`, now.UnixMilli(), power)
}
func TestTokenMeterProfile(t *testing.T) {
	for _, profile := range []string{"grid", "pv"} {
		t.Run(profile, func(t *testing.T) {
			c := cfg(t, profile)
			n := 0
			cl := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				n++
				body := ""
				switch n {
				case 1:
					if req.Method != "POST" || req.URL.String() != tokenURL || req.Header.Get("Authorization") != "" {
						t.Fatal("token route")
					}
					raw, _ := io.ReadAll(req.Body)
					v, _ := url.ParseQuery(string(raw))
					if v.Get("client_id") != "public-api-direct" || v.Get("grant_type") != "password" || v.Get("password") != "fixture+pass" {
						t.Fatal("incorrect documented token form")
					}
					body = `{"access_token":"synthetic.token","expires_in":60}`
				case 2:
					if req.Method != "GET" || req.URL.String() != apiURL+"/meters" {
						t.Fatal("list route")
					}
					body = `[{"meterId":"meter-1","kWhScalingFactor":10000000000}]`
				case 3, 4:
					if req.Method != "GET" || req.URL.Path != "/public/v1/last_reading" || req.URL.Query().Get("meterId") != "meter-1" || req.URL.Query().Get("fields") != "power,energy,energyOut" {
						t.Fatal("read route")
					}
					body = fixture(time.Now(), "-123000")
				default:
					t.Fatal("unexpected request")
				}
				if n > 1 && req.Header.Get("Authorization") != "Bearer synthetic.token" {
					t.Fatal("wrong token")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			s, e := collectWithClient(context.Background(), c, cl)
			if e != nil {
				t.Fatal(e)
			}
			if profile == "grid" && s.values["grid_power_w"] != float64(-123) {
				t.Fatal(s)
			}
			if profile == "pv" && s.values["pv_power_w"] != float64(123) {
				t.Fatal(s)
			}
			if s.values["import_energy_kwh"] != .2 || s.values["export_energy_kwh"] != .1 {
				t.Fatal(s)
			}
			if _, e = collectWithClient(context.Background(), c, cl); e != nil || n != 4 {
				t.Fatal("cached token and scale not used", e, n)
			}
		})
	}
}
func TestRejectWrongMeterAndStale(t *testing.T) {
	c := cfg(t, "grid")
	now := time.Now()
	if _, e := parseReading(c, []byte(fixture(now.Add(-6*time.Minute), "0")), 10000000000, now); e == nil {
		t.Fatal("stale accepted")
	}
	for _, raw := range []string{"null", "\"0\"", "1e99"} {
		if _, e := parseReading(c, []byte(fixture(now, raw)), 10000000000, now); e == nil {
			t.Fatal("invalid value accepted")
		}
	}
	s, e := parseReading(c, []byte(fixture(now, "0")), 10000000000, now)
	if e != nil || s.values["grid_power_w"] != float64(0) {
		t.Fatal("real zero rejected")
	}
	n := 0
	cl := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		n++
		if n > 2 {
			t.Fatal("queried unauthorized meter")
		}
		b := `{"access_token":"tok","expires_in":60}`
		if n == 2 {
			b = `[{"meterId":"different","kWhScalingFactor":10000000000}]`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(b))}, nil
	})}
	if _, e := collectWithClient(context.Background(), c, cl); e == nil || n != 2 {
		t.Fatal("unauthorized meter accepted")
	}
}
func Test401BoundedReauth(t *testing.T) {
	c := cfg(t, "grid")
	n := 0
	cl := &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		n++
		status := 200
		b := ""
		switch n {
		case 1, 4:
			b = `{"access_token":"tok","expires_in":60}`
		case 2, 5:
			b = `[{"meterId":"meter-1","kWhScalingFactor":10000000000}]`
		case 3:
			status = 401
		case 6:
			b = fixture(time.Now(), "0")
		default:
			t.Fatal("too many requests")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(b))}, nil
	})}
	if _, e := collectWithClient(context.Background(), c, cl); e != nil || n != 6 {
		t.Fatal("401 recovery", e, n)
	}
}
