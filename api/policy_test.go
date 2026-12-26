package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/KGMA74/relaix-server/policy"
	"github.com/KGMA74/relaix-server/store"
)

func TestPutPolicyStoresVersionsAndPushes(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	dev := h.store.SeedDevice(&store.Device{Label: "p", Enabled: true})

	body := map[string]any{
		"availability": map[string]any{"timeZone": "Africa/Ouagadougou", "windows": []any{map[string]any{"days": []int{1, 2, 3, 4, 5}, "start": 480, "end": 1200}}},
		"accept":       map[string]any{"countries": []string{"bf"}, "pattern": `^\+2267`},
		"sims":         []any{map[string]any{"subscriptionId": 2, "disabled": true}},
	}
	rec := h.do(t, http.MethodPut, "/devices/"+dev.ID.String()+"/policy", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	got := decode[policy.Policy](t, rec)
	if got.Version != 1 || len(got.Accept.Countries) != 1 || got.Accept.Countries[0] != "BF" {
		t.Errorf("stored = %+v (want version 1, country normalised to BF)", got)
	}

	// The phone was sent the stored copy.
	if len(h.hub.sent) != 1 || h.hub.sent[0].msg.GetPolicy().GetVersion() != 1 {
		t.Errorf("pushed %d messages, want the stored policy once", len(h.hub.sent))
	}

	// And the device listing carries it.
	list := decode[struct {
		Devices []deviceResponse `json:"devices"`
	}](t, h.do(t, http.MethodGet, "/devices", nil))
	if len(list.Devices) != 1 || list.Devices[0].Policy.Version != 1 {
		t.Errorf("listing policy = %+v", list.Devices)
	}
}

func TestPutPolicyRejectsInvalidRules(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	dev := h.store.SeedDevice(&store.Device{Label: "p", Enabled: true})

	for name, body := range map[string]any{
		"unknown country": map[string]any{"accept": map[string]any{"countries": []string{"ZZ"}}},
		"broken pattern":  map[string]any{"accept": map[string]any{"pattern": "("}},
		"bad window":      map[string]any{"availability": map[string]any{"windows": []any{map[string]any{"start": 2000}}}},
		"unknown zone":    map[string]any{"availability": map[string]any{"timeZone": "Mars/Base"}},
	} {
		rec := h.do(t, http.MethodPut, "/devices/"+dev.ID.String()+"/policy", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, rec.Code)
		}
	}
	if len(h.hub.sent) != 0 {
		t.Error("invalid rules were pushed to the phone")
	}
}

func TestPutPolicyUnknownDevice(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	rec := h.do(t, http.MethodPut, "/devices/00000000-0000-0000-0000-000000000001/policy", map[string]any{})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d, want 404", rec.Code)
	}
}

func TestCountries(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	got := decode[struct {
		Countries []policy.Country `json:"countries"`
	}](t, h.do(t, http.MethodGet, "/countries", nil))
	found := false
	for _, c := range got.Countries {
		if c.Code == "BF" && len(c.Prefixes) == 1 && c.Prefixes[0] == "226" {
			found = true
		}
	}
	if !found || len(got.Countries) < 200 {
		t.Errorf("countries: %d entries, BF found %v", len(got.Countries), found)
	}
}

// GET /devices reports what each device was handed, as the scheduler counts
// it against the caps.
func TestDeviceListingReportsUsage(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	dev := h.store.SeedDevice(&store.Device{Label: "u", Enabled: true})
	ctx := context.Background()
	for _, sub := range []int32{2, 0} {
		j, err := h.store.Jobs().Create(ctx, &store.Job{Recipient: "+22670000000", Body: "x", Mode: store.ModeQueued})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.store.Jobs().MarkAssigned(ctx, j.ID, dev.ID, sub, testNow); err != nil {
			t.Fatal(err)
		}
	}

	list := decode[struct {
		Devices []deviceResponse `json:"devices"`
	}](t, h.do(t, http.MethodGet, "/devices", nil))
	if len(list.Devices) != 1 {
		t.Fatalf("%d devices", len(list.Devices))
	}
	u := list.Devices[0].Usage
	if u.LastHour != 2 || u.LastDay != 2 || u.Sims[2].LastHour != 1 {
		t.Errorf("usage = %+v, want 2/2 with 1 on SIM 2", u)
	}
}

// Disabling cuts the connection at once; enabling leaves it alone.
func TestDisablingDisconnectsTheDevice(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey})
	dev := h.store.SeedDevice(&store.Device{Label: "d", Enabled: true})
	path := "/devices/" + dev.ID.String()

	if rec := h.do(t, http.MethodPatch, path, map[string]any{"enabled": false}); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d", rec.Code)
	}
	if len(h.hub.disconnected) != 1 || h.hub.disconnected[0] != dev.ID {
		t.Fatalf("disconnected = %v, want the device once", h.hub.disconnected)
	}
	if rec := h.do(t, http.MethodPatch, path, map[string]any{"enabled": true}); rec.Code != http.StatusOK {
		t.Fatalf("enable: %d", rec.Code)
	}
	if len(h.hub.disconnected) != 1 {
		t.Errorf("enabling disconnected the device too")
	}
}

// Rules may be larger than the general body limit, but are not read without
// bound: past maxPolicyBodyBytes the request is refused and nothing is stored.
func TestPutPolicyBodyIsBounded(t *testing.T) {
	h := newHarness(t, Options{APIKey: testAPIKey, MaxBodyBytes: 128})
	dev := h.store.SeedDevice(&store.Device{Label: "p", Enabled: true})
	path := "/devices/" + dev.ID.String() + "/policy"

	// Over the general limit, well under the rules' own: accepted.
	roomy := map[string]any{"accept": map[string]any{"pattern": "^" + strings.Repeat("1", 300)}}
	if rec := h.do(t, http.MethodPut, path, roomy); rec.Code != http.StatusOK {
		t.Fatalf("rules over the general limit: status %d: %s", rec.Code, rec.Body)
	}

	huge := `{"accept":{"pattern":"` + strings.Repeat("1", maxPolicyBodyBytes) + `"}}`
	rec := h.do(t, http.MethodPut, path, huge)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body)
	}
	got := decode[errorBody](t, rec)
	if got.Error.Code != "invalid_json" || !strings.Contains(got.Error.Message, "larger than") {
		t.Errorf("error = %+v, want invalid_json saying the body is too large", got.Error)
	}
	if d, err := h.store.Devices().Get(context.Background(), dev.ID); err != nil || d.Policy.Version != 1 {
		t.Errorf("device = %+v, %v; want the earlier rules kept, version 1", d, err)
	}
}
