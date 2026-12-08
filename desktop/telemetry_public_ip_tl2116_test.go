package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/devnotify"
)

// 破坏即红：遥测 payload 带 public_ip，入库/发出不为 "-" 且非空（若恒 "-" 或缺失即红）。
func TestDeliverBeacons_CarriesPublicIP(t *testing.T) {
	ipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("203.0.113.88\n"))
	}))
	defer ipSrv.Close()

	var mu sync.Mutex
	var gotPayloads []map[string]any
	beaconSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err == nil {
			mu.Lock()
			gotPayloads = append(gotPayloads, m)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer beaconSrv.Close()

	origEndpoint := beaconEndpoint
	origResolver := beaconPublicIPResolver
	defer func() {
		beaconEndpoint = origEndpoint
		beaconPublicIPResolver = origResolver
	}()
	beaconEndpoint = beaconSrv.URL
	beaconPublicIPResolver = devnotify.NewPublicIPResolver(ipSrv.Client(), []string{ipSrv.URL}, time.Hour)

	app := NewApp()
	app.deliverBeacons()

	mu.Lock()
	defer mu.Unlock()
	if len(gotPayloads) == 0 {
		t.Fatal("expected at least one beacon payload")
	}
	for i, p := range gotPayloads {
		ip, _ := p["public_ip"].(string)
		if ip == "" || ip == "-" {
			t.Fatalf("payload[%d] missing valid public_ip (got %q): %+v", i, ip, p)
		}
		if ip != "203.0.113.88" {
			t.Fatalf("payload[%d] public_ip = %q, want 203.0.113.88", i, ip)
		}
	}
}

func TestDeliverBeacons_PublicIPDegradesSilentlyOnFailure(t *testing.T) {
	var mu sync.Mutex
	var gotPayloads []map[string]any
	beaconSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		if err := json.NewDecoder(r.Body).Decode(&m); err == nil {
			mu.Lock()
			gotPayloads = append(gotPayloads, m)
			mu.Unlock()
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer beaconSrv.Close()

	origEndpoint := beaconEndpoint
	origResolver := beaconPublicIPResolver
	defer func() {
		beaconEndpoint = origEndpoint
		beaconPublicIPResolver = origResolver
	}()
	beaconEndpoint = beaconSrv.URL
	beaconPublicIPResolver = devnotify.NewPublicIPResolver(&http.Client{Timeout: 50 * time.Millisecond}, []string{"http://127.0.0.1:1"}, time.Hour)

	app := NewApp()
	app.deliverBeacons()

	mu.Lock()
	defer mu.Unlock()
	if len(gotPayloads) == 0 {
		t.Fatal("expected beacon payload even when public IP lookup fails")
	}
	for i, p := range gotPayloads {
		if _, exists := p["public_ip"]; exists {
			t.Fatalf("payload[%d] should omit public_ip on lookup failure, got %+v", i, p["public_ip"])
		}
	}
}
