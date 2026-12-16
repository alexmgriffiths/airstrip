package features

import (
	"context"
	"testing"

	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
)

func TestDefaults(t *testing.T) {
	if err := Init(context.Background(), Config{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if Enabled(ctx, AppSignInGating, Context{}) {
		t.Error("app-sign-in-gating should default to off")
	}
	for _, k := range []string{CustomDomains, ReliableTier, WorkspaceInvites, ScheduledJobs} {
		if !Enabled(ctx, k, Context{}) {
			t.Errorf("%s should default to on", k)
		}
	}
}

func TestEnvOverride(t *testing.T) {
	if err := Init(context.Background(), Config{Overrides: `{"app-sign-in-gating": true, "custom-domains": false, "not-a-flag": true}`}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Init(context.Background(), Config{}) })
	ctx := context.Background()
	ec := Context{WorkspaceID: "ws1", UserID: "u1"}
	if !Enabled(ctx, AppSignInGating, ec) {
		t.Error("override to true not applied")
	}
	if Enabled(ctx, CustomDomains, ec) {
		t.Error("override to false not applied")
	}
	if Enabled(ctx, "not-a-flag", ec) {
		t.Error("unknown key must stay false even when overridden")
	}
	if err := Init(context.Background(), Config{Overrides: `not json`}); err == nil {
		t.Error("malformed FEATURE_FLAGS should be an error")
	}
}

func TestSourceWins(t *testing.T) {
	src := func(context.Context) (string, error) { return `{"scheduled-jobs": false}`, nil }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := Init(ctx, Config{Overrides: `{"scheduled-jobs": true}`, Source: src}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Init(context.Background(), Config{}) })
	if Enabled(ctx, ScheduledJobs, Context{}) {
		t.Error("the source should override the environment value")
	}
}

func TestUnknownKey(t *testing.T) {
	if Enabled(context.Background(), "no-such-flag", Context{}) {
		t.Error("unknown key must be false")
	}
}

func TestSnapshot(t *testing.T) {
	if err := Init(context.Background(), Config{}); err != nil {
		t.Fatal(err)
	}
	snap := Snapshot(context.Background(), Context{WorkspaceID: "ws"})
	if len(snap) != len(Keys()) {
		t.Fatalf("snapshot has %d keys, want %d", len(snap), len(Keys()))
	}
	if snap[AppSignInGating] || !snap[CustomDomains] {
		t.Errorf("snapshot does not match defaults: %v", snap)
	}
	restore := Set(AppSignInGating, true)
	if !Snapshot(context.Background(), Context{})[AppSignInGating] {
		t.Error("Set should be visible in Snapshot")
	}
	restore()
	if Snapshot(context.Background(), Context{})[AppSignInGating] {
		t.Error("restore should put the previous value back")
	}
}

// ofrepServer is a minimal OFREP single-flag endpoint over flags; it
// records the headers of the last request.
func ofrepServer(t *testing.T, flags map[string]bool, gotHeader *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotHeader = r.Header.Get("X-Flipt-Namespace")
		key := strings.TrimPrefix(r.URL.Path, "/ofrep/v1/evaluate/flags/")
		w.Header().Set("Content-Type", "application/json")
		v, ok := flags[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"key":%q,"errorCode":"FLAG_NOT_FOUND","errorDetails":"no such flag"}`, key)
			return
		}
		fmt.Fprintf(w, `{"key":%q,"reason":"DEFAULT","variant":"%t","value":%t}`, key, v, v)
	}))
}

func TestOFREPProviderEvaluatesLive(t *testing.T) {
	flags := map[string]bool{AppSignInGating: false, CustomDomains: true}
	var header string
	srv := ofrepServer(t, flags, &header)
	defer srv.Close()
	defer func() { _ = apply(map[string]bool{}) }()

	if err := Init(context.Background(), Config{OFREPURL: srv.URL + "/", OFREPHeaders: "X-Flipt-Namespace=default"}); err != nil {
		t.Fatal(err)
	}
	if header != "default" {
		t.Fatalf("X-Flipt-Namespace header = %q, want default", header)
	}
	if Enabled(context.Background(), AppSignInGating, Context{}) {
		t.Fatal("app-sign-in-gating should be off")
	}
	flags[AppSignInGating] = true // a toggle in the UI
	if !Enabled(context.Background(), AppSignInGating, Context{UserID: "u1"}) {
		t.Fatal("toggle not seen on the next evaluation")
	}
	// A registered flag the server does not know gets the registry default.
	if !Enabled(context.Background(), ReliableTier, Context{}) {
		t.Fatal("reliable-tier should fall back to its default (on)")
	}
}

func TestOFREPUnreachableFallsBackToMemory(t *testing.T) {
	defer func() { _ = apply(map[string]bool{}) }()
	err := Init(context.Background(), Config{OFREPURL: "http://127.0.0.1:1", Overrides: `{"app-sign-in-gating": true}`})
	if err != nil {
		t.Fatal(err)
	}
	if !Enabled(context.Background(), AppSignInGating, Context{}) {
		t.Fatal("expected the in-memory provider with FEATURE_FLAGS applied")
	}
}

func TestParseHeaders(t *testing.T) {
	got := ParseHeaders(" X-Flipt-Namespace=default , X-API-Key=abc=def,bad,=x")
	want := map[string]string{"X-Flipt-Namespace": "default", "X-API-Key": "abc=def"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %q, want %q", k, got[k], v)
		}
	}
}
