package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/y0f/asura/v4/internal/httputil"
	"github.com/y0f/asura/v4/internal/incident"
	"github.com/y0f/asura/v4/internal/storage"
)

func TestDashboardCountsEveryOpenIncident(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	const open = dashboardIncidents + 2
	for i := range open {
		mon := &storage.Monitor{Name: fmt.Sprintf("monitor %d", i), Type: "manual", Target: "manual", Interval: 60, Timeout: 10, Enabled: true}
		if err := store.CreateMonitor(ctx, mon); err != nil {
			t.Fatal(err)
		}
		if err := store.CreateIncident(ctx, &storage.Incident{MonitorID: mon.ID, Status: incident.StatusOpen, Cause: "down"}); err != nil {
			t.Fatal(err)
		}
	}
	params, err := h.dashboard(adminRequest("GET", "/", nil))
	if err != nil || params.OpenIncidents != open || len(params.Incidents) != dashboardIncidents {
		t.Fatalf("%d open, %d listed, %v", params.OpenIncidents, len(params.Incidents), err)
	}
}

func TestToastShowsOnce(t *testing.T) {
	h, _ := storeHandler(t)
	set := httptest.NewRecorder()
	h.setError(set, "Something failed")
	r := adminRequest("GET", "/groups", nil)
	r.AddCookie(set.Result().Cookies()[0])
	w := httptest.NewRecorder()
	h.Groups(w, r)
	if !strings.Contains(w.Body.String(), "Something failed") {
		t.Fatal("the toast is not shown")
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == toastCookie && cookie.MaxAge < 0 && cookie.Path == set.Result().Cookies()[0].Path {
			return
		}
	}
	t.Fatalf("the toast is not cleared: %v", w.Result().Cookies())
}

func TestRejectedGroupKeepsItsInput(t *testing.T) {
	h, _ := storeHandler(t)
	name := strings.Repeat("g", 256)
	w := httptest.NewRecorder()
	h.GroupCreate(w, adminRequest("POST", "/groups", url.Values{"name": {name}, "sort_order": {"7"}}))
	body := html.UnescapeString(w.Body.String())
	if w.Code != http.StatusOK || !strings.Contains(body, `data-draft="{`) || !strings.Contains(body, name) || !strings.Contains(body, "at most 255 characters") {
		t.Fatalf("%d, input or reason lost", w.Code)
	}
}

func TestGroupNameInUseComesBackAtTheName(t *testing.T) {
	h, _ := storeHandler(t)
	w := httptest.NewRecorder()
	for range 2 {
		w = httptest.NewRecorder()
		h.GroupCreate(w, adminRequest("POST", "/groups", url.Values{"name": {"Webshop"}, "sort_order": {"7"}}))
	}
	body := html.UnescapeString(w.Body.String())
	if w.Code != http.StatusOK || !strings.Contains(body, "Another group already has this name.") || !strings.Contains(body, `data-field="name"`) ||
		!strings.Contains(body, `data-draft="{"id":0,"name":"Webshop","sort_order":7`) {
		t.Fatalf("%d, input or reason lost", w.Code)
	}
}

func TestRejectedNotificationKeepsItsInputWithoutSecrets(t *testing.T) {
	h, _ := storeHandler(t)
	w := httptest.NewRecorder()
	h.NotificationCreate(w, adminRequest("POST", "/notifications", url.Values{
		"name": {"Pager"}, "type": {"telegram"}, "event_mode": {"all"},
		"notif_telegram_bot_token": {"typed-secret-token"},
	}))
	body := html.UnescapeString(w.Body.String())
	if w.Code != http.StatusOK || !strings.Contains(body, `data-draft="{`) || !strings.Contains(body, `"name":"Pager"`) {
		t.Fatalf("%d, input lost", w.Code)
	}
	if strings.Contains(body, "typed-secret-token") {
		t.Fatal("a submitted secret is written into the page")
	}
}

func TestMonitorListPageSize(t *testing.T) {
	h, store := storeHandler(t)
	for i := range 25 {
		mon := &storage.Monitor{Name: fmt.Sprintf("listed-%02d", i), Type: "manual", Target: "manual", Interval: 60, Timeout: 10, Enabled: true}
		if err := store.CreateMonitor(context.Background(), mon); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]int{"": monitorsPerPage, "?per_page=20": 20, "?per_page=0": monitorsPerPage, "?per_page=500": monitorsPerPage} {
		w := httptest.NewRecorder()
		h.Monitors(w, adminRequest("GET", "/monitors"+query, nil))
		listed := 0
		for i := range 25 {
			if strings.Contains(w.Body.String(), fmt.Sprintf("listed-%02d", i)) {
				listed++
			}
		}
		if listed != want {
			t.Errorf("%q lists %d monitors, want %d", query, listed, want)
		}
	}
}

func TestMonitorListStartsWithWhatIsDown(t *testing.T) {
	h, store := storeHandler(t)
	ctx := context.Background()
	for i := range monitorsPerPage + 1 {
		status := "up"
		if i == monitorsPerPage {
			status = "down"
		}
		mon := &storage.Monitor{Name: fmt.Sprintf("listed-%02d", i), Type: "manual", Target: "manual", Interval: 60, Timeout: 10, Enabled: true}
		if err := store.CreateMonitor(ctx, mon); err != nil {
			t.Fatal(err)
		}
		if err := store.UpsertMonitorStatus(ctx, &storage.MonitorStatus{MonitorID: mon.ID, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]struct {
		first, next string
		clear       bool
	}{
		"":             {"listed-15", "/monitors?page=2", false},
		"?sort=status": {"listed-15", "/monitors?page=2", false},
		"?sort=wrong":  {"listed-15", "/monitors?page=2", false},
		"?sort=name":   {"listed-00", "/monitors?page=2&sort=name", true},
	} {
		w := httptest.NewRecorder()
		h.Monitors(w, adminRequest("GET", "/monitors"+query, nil))
		body := html.UnescapeString(w.Body.String())
		if at := strings.Index(body, "listed-"); at < 0 || !strings.HasPrefix(body[at:], want.first) {
			t.Errorf("%q does not start with %s", query, want.first)
		}
		if !strings.Contains(body, `"`+want.next+`"`) {
			t.Errorf("%q: the next page is not %s", query, want.next)
		}
		if strings.Contains(body, `class="text-link">Clear</a>`) != want.clear {
			t.Errorf("%q: Clear shown = %v, want %v", query, !want.clear, want.clear)
		}
	}
}

func TestMonitorFormKeepsRedirectsOff(t *testing.T) {
	for settings, want := range map[string]int{
		`{"follow_redirects":false}`:                   0,
		`{"follow_redirects":false,"max_redirects":5}`: 0,
		`{"follow_redirects":true}`:                    defaultMaxRedirects,
		`{"max_redirects":3}`:                          3,
		`{}`:                                           defaultMaxRedirects,
	} {
		form := storedMonitorFormData(&storage.Monitor{Type: "http", Settings: []byte(settings)}, false)
		if form.MaxRedirects != want {
			t.Errorf("%s: max redirects %d, want %d", settings, form.MaxRedirects, want)
		}
		r := buildFormRequest(url.Values{"settings_max_redirects": {fmt.Sprint(form.MaxRedirects)}})
		saved := assembleHTTPSettings(r)
		if off := saved.FollowRedirects != nil && !*saved.FollowRedirects; off != (want == 0) {
			t.Errorf("%s: saving the form unchanged turned redirects %v", settings, saved.FollowRedirects)
		}
	}
}

func publicPage(t *testing.T, store storage.Store, passwordHash string) *storage.StatusPage {
	t.Helper()
	page, err := store.SaveStatusPage(context.Background(), 0, func(*storage.StatusPage) (*storage.StatusPage, *[]storage.StatusPageMonitor, error) {
		return &storage.StatusPage{Title: "Status", Slug: "public", Enabled: true, PasswordHash: passwordHash}, nil, nil
	}, storage.StatusPageAccess{Monitors: []storage.MonitorAccess{{All: true}}, Incidents: []storage.MonitorAccess{{All: true}}})
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestStatusPageShowsOnlyKnownNotices(t *testing.T) {
	h, store := storeHandler(t)
	h.cfg.Subscriptions.Enabled = true
	page := publicPage(t, store, "")
	show := func(notice string) string {
		w := httptest.NewRecorder()
		h.StatusPageByID(w, httptest.NewRequest("GET", "/public?msg="+url.QueryEscape(notice), nil), page.ID)
		return w.Body.String()
	}
	if strings.Contains(show("Call 555-0100 to restore your account"), "555-0100") {
		t.Error("a link can put arbitrary text on a public page")
	}
	if !strings.Contains(show(noticePending), subscriptionNotices[noticePending]) {
		t.Error("a known notice is not shown")
	}
}

func TestLimitedPasswordAttemptIsNotCalledIncorrect(t *testing.T) {
	h, store := storeHandler(t)
	h.loginRL = httputil.NewRateLimiter(0.01, 1)
	t.Cleanup(h.loginRL.Stop)
	page := publicPage(t, store, "unused-hash")
	attempt := func() string {
		w := httptest.NewRecorder()
		h.StatusPageAuthPost(w, adminRequest("POST", "/public/auth", url.Values{"password": {"wrong"}}), page.ID, page.Slug)
		return w.Header().Get("Location")
	}
	show := func(location string) string {
		w := httptest.NewRecorder()
		h.StatusPageAuthGet(w, httptest.NewRequest("GET", location, nil), page.ID)
		return w.Body.String()
	}
	if body := show(attempt()); !strings.Contains(body, "Incorrect password") {
		t.Error("a wrong password is not reported")
	}
	if body := show(attempt()); strings.Contains(body, "Incorrect password") || !strings.Contains(body, "Too many attempts") {
		t.Error("a limited attempt is reported as a wrong password")
	}
}
