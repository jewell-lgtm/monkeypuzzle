package web

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jewell-lgtm/monkeypuzzle/internal/server/auth/crypto"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/auth/identity"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/auth/session"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/auth/workos"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/forge"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/service"
	"github.com/jewell-lgtm/monkeypuzzle/internal/server/store"
)

type noopTrigger struct{}

func (noopTrigger) StartSync(context.Context, int64) (string, error) { return "", nil }
func (noopTrigger) SyncStatus(context.Context, int64) (store.SyncStatus, error) {
	return store.SyncStatus{Status: store.SyncIdle}, nil
}

// Light smoke test of the HTML surface (the MCP suite is the primary one): the
// dashboard shell renders, the repos fragment lists the repo, and unauthenticated
// requests are redirected to login.
func TestWeb_Smoke(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemoryStore()
	uid, _ := mem.UpsertUser(ctx, store.User{ExternalUserID: "ext1", Provider: "github", ForgeUserID: 1, ForgeLogin: "octo"})
	rid, _ := mem.UpsertRepo(ctx, store.Repo{Provider: "github", ForgeRepoID: 7, Owner: "o", Name: "r", DefaultBranch: "main"})
	_ = mem.SetUserRepos(ctx, uid, []int64{rid})

	key := make([]byte, crypto.KeySize)
	cipher, _ := crypto.NewAESGCMCipher(key)
	codec := session.NewSecureCookieCodec([]byte("smoke-secret-smoke-secret-smoke-1"))

	h := NewHandler(Deps{
		Service: service.New(mem, noopTrigger{}, nil, nil, false),
		Store:   mem,
		Logins:  map[string]identity.Provider{"github": workos.NewStubClient("ext1", "ghtok")},
		Forge:   forge.Registry{"github": forge.NewStubFactory()},
		Session: codec,
		Cipher:  cipher,
	})
	mux := http.NewServeMux()
	h.Routes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// Unauthenticated GET / redirects to /login.
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
		t.Fatalf("unauthenticated /: status %d location %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Authenticated: craft a valid session cookie.
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(ts.URL)
	val, _ := codec.Encode(uid)
	jar.SetCookies(u, []*http.Cookie{{Name: session.CookieName, Value: val}})
	authed := &http.Client{Jar: jar}

	if body := getBody(t, authed, ts.URL+"/"); !strings.Contains(body, "Your pieces") {
		t.Fatalf("dashboard shell missing: %s", body)
	}
	if body := getBody(t, authed, ts.URL+"/partials/repos"); !strings.Contains(body, "o/r") {
		t.Fatalf("repos fragment missing repo: %s", body)
	}
}

// TestDashboard_SyncErrorBanner: the non-fatal sync banner renders only when the
// dashboard is told the first-login sync trigger failed.
func TestDashboard_SyncErrorBanner(t *testing.T) {
	const marker = "start syncing your repositories"
	h := NewHandler(Deps{})

	var withErr strings.Builder
	if err := h.dashboardPage(true).Render(&withErr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withErr.String(), marker) {
		t.Fatalf("sync_error banner missing when syncError=true: %s", withErr.String())
	}

	var noErr strings.Builder
	if err := h.dashboardPage(false).Render(&noErr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(noErr.String(), marker) {
		t.Fatalf("sync_error banner present when syncError=false: %s", noErr.String())
	}
}

func TestLoginPage_Analytics(t *testing.T) {
	const sanitizer = `src="/static/analytics.js"`
	const scriptURL = "https://analytics.example.com/script.js"
	const websiteID = "self-hosted-site"

	h := NewHandler(Deps{})
	var disabled strings.Builder
	if err := h.loginPage().Render(&disabled); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(disabled.String(), sanitizer) || strings.Contains(disabled.String(), "data-before-send") {
		t.Fatal("analytics scripts rendered with no configuration")
	}

	h = NewHandler(Deps{AnalyticsScriptURL: scriptURL, AnalyticsWebsiteID: websiteID})
	var enabled strings.Builder
	if err := h.loginPage().Render(&enabled); err != nil {
		t.Fatal(err)
	}
	html := enabled.String()
	sanitizerIndex := strings.Index(html, sanitizer)
	scriptIndex := strings.Index(html, `src="`+scriptURL+`"`)
	if sanitizerIndex < 0 || scriptIndex <= sanitizerIndex {
		t.Fatal("sanitizer must load before the configured analytics script")
	}
	if !strings.Contains(html, `data-website-id="`+websiteID+`"`) ||
		!strings.Contains(html, `data-before-send="sanitizeAnalytics"`) {
		t.Fatal("analytics script is missing the configured site ID or sanitizer hook")
	}
}

// TestWeb_LoginProviderSelection covers the provider chooser and per-provider
// flow: bare /login renders a chooser with both providers; /login?provider=github
// starts the (stub) GitHub flow; an unknown provider is a 400.
func TestWeb_LoginProviderSelection(t *testing.T) {
	mem := store.NewMemoryStore()
	key := make([]byte, crypto.KeySize)
	cipher, _ := crypto.NewAESGCMCipher(key)
	codec := session.NewSecureCookieCodec([]byte("smoke-secret-smoke-secret-smoke-1"))

	h := NewHandler(Deps{
		Service: service.New(mem, noopTrigger{}, nil, nil, false),
		Store:   mem,
		Logins:  map[string]identity.Provider{"github": workos.NewStubClient("ext1", "ghtok")},
		Forge:   forge.Registry{"github": forge.NewStubFactory()},
		Session: codec,
		Cipher:  cipher,
	})
	mux := http.NewServeMux()
	h.Routes(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Bare /login renders the chooser with both providers.
	body := getBody(t, &http.Client{}, ts.URL+"/login")
	if !strings.Contains(body, "/login?provider=github") || !strings.Contains(body, "/login?provider=gitlab") {
		t.Fatalf("login chooser missing provider links: %s", body)
	}

	// /login?provider=github redirects to the stub authorization URL.
	resp, err := noRedirect.Get(ts.URL + "/login?provider=github")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusFound || !strings.Contains(resp.Header.Get("Location"), "authkit.test") {
		t.Fatalf("github login: status %d location %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Unknown provider is a 400.
	resp, err = noRedirect.Get(ts.URL + "/login?provider=bogus")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown provider: want 400, got %d", resp.StatusCode)
	}
}

func getBody(t *testing.T, c *http.Client, url string) string {
	t.Helper()
	resp, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", url, resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
