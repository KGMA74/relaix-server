package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KGMA74/relaix-server/store"
)

func TestScopes(t *testing.T) {
	sender := Principal{Scopes: []string{ScopeSMSSend}}
	reader := Principal{Scopes: []string{ScopeMessagesRead, ScopeDevicesRead}}
	all := Principal{}
	cases := []struct {
		p      Principal
		method string
		path   string
		ok     bool
	}{
		{sender, "POST", "/send", true},
		{sender, "POST", "/ussd", false},
		{sender, "DELETE", "/jobs/abc", true},
		{sender, "GET", "/jobs", false},
		{reader, "GET", "/jobs/abc/events", true},
		{reader, "GET", "/devices", true},
		{reader, "PUT", "/devices/abc/policy", false},
		{reader, "POST", "/admin/devices/enroll-token", false},
		{reader, "GET", "/inbox", false},
		{reader, "GET", "/ui-config", true},
		{reader, "GET", "/cloud/account", true},
		{all, "PUT", "/devices/abc/policy", true},
		{Principal{Scopes: []string{}}, "GET", "/jobs", false},
	}
	for _, c := range cases {
		_, ok := permitted(c.p, httptest.NewRequest(c.method, c.path, nil))
		if ok != c.ok {
			t.Errorf("%v %s %s: permitted = %v", c.p.Scopes, c.method, c.path, ok)
		}
	}
}

func TestVersionedPrefix(t *testing.T) {
	var seen string
	h := versioned(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.URL.Path }))
	for in, want := range map[string]string{"/api/v1/send": "/send", "/send": "/send", "/api/v1": "/", "/api/v10/x": "/api/v10/x"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", in, nil))
		if seen != want {
			t.Errorf("%s routed as %s, want %s", in, seen, want)
		}
	}
}

// A key may cancel only the kind of job it may create: the route lets either
// permission through, and the job's kind decides.
func TestCancelNeedsThePermissionOfTheJobsKind(t *testing.T) {
	var scopes []string
	h := newHarness(t, Options{Authenticator: AuthenticatorFunc(func(*http.Request) (Principal, error) {
		return Principal{AccountID: store.DefaultAccountID, Scopes: scopes}, nil
	})})
	sms := h.store.SeedJob(&store.Job{Kind: store.KindSMS, Recipient: "+33600000000", Body: "x", Mode: store.ModeQueued, Status: store.JobPending})
	ussd := h.store.SeedJob(&store.Job{Kind: store.KindUSSD, Body: "*144#", Mode: store.ModeQueued, Status: store.JobPending})

	cases := []struct {
		scope string
		job   *store.Job
		want  int
	}{
		{ScopeUSSDRun, sms, http.StatusForbidden},
		{ScopeSMSSend, ussd, http.StatusForbidden},
		{ScopeSMSSend, sms, http.StatusOK},
		{ScopeUSSDRun, ussd, http.StatusOK},
	}
	for _, c := range cases {
		scopes = []string{c.scope}
		rec := h.do(t, http.MethodDelete, "/jobs/"+c.job.ID.String(), nil)
		if rec.Code != c.want {
			t.Errorf("%s cancelling a %s job: status = %d, want %d: %s", c.scope, c.job.Kind, rec.Code, c.want, rec.Body)
		}
		if c.want == http.StatusForbidden {
			if got := decode[errorBody](t, rec); got.Error.Code != "insufficient_scope" {
				t.Errorf("code = %q, want insufficient_scope", got.Error.Code)
			}
			if st := h.store.JobByID(c.job.ID).Status; st != store.JobPending {
				t.Errorf("refused cancel still moved the job to %s", st)
			}
		}
	}
}
