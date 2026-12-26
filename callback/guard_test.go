package callback

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
)

func TestPublicAddress(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8":              true,
		"2606:4700::1111":      true,
		"127.0.0.1":            false,
		"::1":                  false,
		"10.1.2.3":             false,
		"172.16.0.1":           false,
		"192.168.1.1":          false,
		"169.254.169.254":      false,
		"100.64.0.1":           false,
		"0.0.0.0":              false,
		"::":                   false,
		"fd00::1":              false,
		"fe80::1":              false,
		"::ffff:127.0.0.1":     false,
		"::ffff:10.0.0.1":      false,
		"224.0.0.1":            false,
		"255.255.255.255":      false,
		"203.0.113.7":          false,
		"::ffff:93.184.216.34": true,
	} {
		if got := publicAddress(netip.MustParseAddr(addr)); got != want {
			t.Errorf("publicAddress(%s) = %v, want %v", addr, got, want)
		}
	}
}

// With BlockPrivate, a receiver on the gateway's own network is never
// reached, and the failure is permanent: asking again reaches the same place.
func TestBlockPrivateRefusesALoopbackReceiver(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	err := newNotifier(t, Options{BlockPrivate: true}).Notify(context.Background(), terminalJob(srv.URL))
	if !errors.Is(err, ErrPermanent) {
		t.Fatalf("err = %v, want a permanent failure", err)
	}
	if hits.Load() != 0 {
		t.Errorf("the loopback receiver was reached %d times", hits.Load())
	}

	// Off, the default, it is delivered as before.
	if err := newNotifier(t, Options{}).Notify(context.Background(), terminalJob(srv.URL)); err != nil {
		t.Fatalf("without BlockPrivate: %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1", hits.Load())
	}
}
