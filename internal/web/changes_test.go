package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"companymaps/internal/store"
)

func TestChangesRemovalAccess(t *testing.T) {
	app := newTestApp(t)
	now := time.Now()
	for _, typ := range []string{"Employee", "Title", "Removed", "Name"} {
		if err := app.db.AddChangelog(store.ChangelogEntry{
			Year: now.Year(), Month: int(now.Month()), Day: now.Day(), Type: typ, Name: "Jane Example",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		level int
		sess  Session
		want  int
	}{
		{name: "anonymous", want: http.StatusForbidden},
		{name: "regular user", sess: Session{Username: "regular"}, want: http.StatusForbidden},
		{name: "admin panel reader", level: 1, sess: Session{Username: "reader"}, want: http.StatusForbidden},
		{name: "superadmin", level: 2, sess: Session{Username: "super"}, want: http.StatusOK},
		{name: "break glass", sess: Session{AdminPassword: true, Username: "admin"}, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.sess.Username != "" {
				if err := app.db.PutRole(store.Role{ID: tc.level + 10, Perms: map[string]int{"adminpanel": tc.level}}); err != nil {
					t.Fatal(err)
				}
				if err := app.db.PutUser(store.User{Username: tc.sess.Username, Role: tc.level + 10}); err != nil {
					t.Fatal(err)
				}
			}
			for _, include := range []bool{false, true} {
				url := "/rest/changes/?maxresults=50"
				if include {
					url += "&includeRemoved=1"
				}
				req := httptest.NewRequest(http.MethodGet, url, nil)
				if tc.sess.Username != "" {
					token, err := app.sessions.Create(tc.sess)
					if err != nil {
						t.Fatal(err)
					}
					req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
				}
				w := httptest.NewRecorder()
				app.handleRestChanges(w, req)
				want := http.StatusOK
				if include {
					want = tc.want
				}
				if w.Code != want {
					t.Fatalf("include=%v: status=%d, want %d", include, w.Code, want)
				}
				if want != http.StatusOK {
					continue
				}
				var response struct {
					Changes []struct{ Type string }
				}
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				wantCount := 2
				if include {
					wantCount = 3
					if w.Header().Get("Cache-Control") != "private, no-store" {
						t.Error("sensitive history must not be cached")
					}
				}
				if len(response.Changes) != wantCount {
					t.Fatalf("include=%v: changes=%+v", include, response.Changes)
				}
				for _, c := range response.Changes {
					if c.Type == "Name" || (!include && c.Type == "Removed") {
						t.Errorf("unexpected event: %+v", c)
					}
				}
			}
		})
	}
}

func TestRemovedChangesSearchPagingAndAge(t *testing.T) {
	app := newTestApp(t)
	now := time.Now()
	for _, e := range []store.ChangelogEntry{
		{Year: now.Year(), Month: int(now.Month()), Day: now.Day(), Type: "Removed", Name: "Jane Example", Oldvalue: "Engineer"},
		{Year: now.Year(), Month: int(now.Month()), Day: now.Day(), Type: "Employee", Name: "Another Person"},
		{Year: now.Year() - 3, Month: int(now.Month()), Day: now.Day(), Type: "Removed", Name: "Old Engineer"},
		{Year: now.Year(), Month: int(now.Month()), Day: now.Day(), Type: "Removed", Name: "Alex Example", Oldvalue: "Engineer"},
	} {
		if err := app.db.AddChangelog(e); err != nil {
			t.Fatal(err)
		}
	}
	token, err := app.sessions.Create(Session{AdminPassword: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query string
		name  string
		more  bool
	}{
		{query: "q=engineer&limit=1", name: "Alex Example", more: true},
		{query: "q=ENGINEER&limit=1&offset=1", name: "Jane Example"},
		{query: "q=removed&limit=1", name: "Alex Example", more: true},
	} {
		req := httptest.NewRequest(http.MethodGet, "/rest/changes/?includeRemoved=1&"+tc.query, nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		app.handleRestChanges(w, req)
		var response struct {
			Changes []struct{ Fullname string }
			HasMore bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Changes) != 1 || response.Changes[0].Fullname != tc.name || response.HasMore != tc.more {
			t.Errorf("%s: unexpected response: %s", tc.query, w.Body.String())
		}
	}
}

func TestChangesColumnFiltersAndInclusiveDates(t *testing.T) {
	app := newTestApp(t)
	from := time.Now().In(app.db.Location()).AddDate(0, 0, -5)
	to := from.AddDate(0, 0, 2)
	add := func(date time.Time, hour, minute int, name, typ, old, current string) {
		t.Helper()
		if err := app.db.AddChangelog(store.ChangelogEntry{
			Year: date.Year(), Month: int(date.Month()), Day: date.Day(), Hour: hour, Minute: minute,
			Name: name, Type: typ, Oldvalue: old, Newvalue: current,
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(from.AddDate(0, 0, -1), 23, 59, "Jane Example", "Title", "Engineer", "Too early")
	add(from, 0, 0, "Jane Example", "Title", "Engineer", "Senior Engineer")
	add(from, 12, 0, "Alex Example", "Title", "Engineer", "Senior Engineer")
	add(from, 13, 0, "Jane Example", "Employee", "none", "Engineer")
	add(from, 14, 0, "Jane Example", "Title", "Designer", "Lead Designer")
	add(to, 23, 59, "Jane Example", "Title", "Principal Engineer", "Engineering Manager")
	add(to.AddDate(0, 0, 1), 0, 0, "Jane Example", "Title", "Engineer", "Too late")
	base := url.Values{
		"from": {from.Format("2006-01-02")}, "to": {to.Format("2006-01-02")},
		"name": {" JANE "}, "title": {"ENGINEER"}, "type": {"Title"}, "limit": {"1"},
	}
	for _, tc := range []struct {
		name    string
		change  url.Values
		current string
		more    bool
	}{
		{name: "combined filters before paging", current: "Engineering Manager", more: true},
		{name: "second page", change: url.Values{"offset": {"1"}}, current: "Senior Engineer"},
		{name: "previous title searchable", change: url.Values{"title": {"principal"}}, current: "Engineering Manager"},
		{name: "name is not a title search", change: url.Values{"name": {"engineer"}}},
		{name: "title is not a name search", change: url.Values{"title": {"jane"}}},
		{name: "new person type", change: url.Values{"type": {"Employee"}}, current: "Engineer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{}
			for key, value := range base {
				query[key] = value
			}
			for key, value := range tc.change {
				query[key] = value
			}
			w := httptest.NewRecorder()
			app.handleRestChanges(w, httptest.NewRequest(http.MethodGet, "/rest/changes/?"+query.Encode(), nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			var response struct {
				Changes []struct {
					Newvalue string
					Date     string
					Time     string
				}
				HasMore bool
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.current != "" {
				want = 1
			}
			if len(response.Changes) != want || response.HasMore != tc.more {
				t.Fatalf("unexpected page: %s", w.Body.String())
			}
			if want == 1 && response.Changes[0].Newvalue != tc.current {
				t.Fatalf("wrong result: %s", w.Body.String())
			}
			if tc.current == "Engineering Manager" && (response.Changes[0].Date != to.Format("2006-01-02") || response.Changes[0].Time != "23:59") {
				t.Errorf("table timestamp lost date or minutes: %s", w.Body.String())
			}
		})
	}
}

func TestChangesRejectInvalidFilters(t *testing.T) {
	app := newTestApp(t)
	for _, query := range []string{
		"from=not-a-date", "to=2026-02-30", "from=2026-1-2",
		"from=2026-11-27&to=2026-11-26", "type=Name",
	} {
		w := httptest.NewRecorder()
		app.handleRestChanges(w, httptest.NewRequest(http.MethodGet, "/rest/changes/?"+query, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status=%d, want 400", query, w.Code)
		}
	}
}

func TestChangesDateFiltersCannotBypassHistoryCap(t *testing.T) {
	app := newTestApp(t)
	now := time.Now().In(app.db.Location())
	for _, years := range []int{1, 3} {
		if err := app.db.AddChangelog(store.ChangelogEntry{
			Year: now.Year() - years, Month: int(now.Month()), Day: now.Day(), Type: "Employee",
		}); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	app.handleRestChanges(w, httptest.NewRequest(http.MethodGet, "/rest/changes/?from=2000-01-01&to=2099-12-31", nil))
	var response struct{ Changes []store.ChangelogEntry }
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || len(response.Changes) != 1 {
		t.Fatalf("date filter bypassed history limit: %d %s", w.Code, w.Body.String())
	}
}

func TestRemovalToggleVisibility(t *testing.T) {
	tmpl, err := template.New("").Funcs(template.FuncMap{
		"ucfirst": ucfirst, "assetver": func() string { return "test" },
	}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []int{0, 1, 2} {
		for _, page := range []struct {
			name string
			data interface{}
			id   string
		}{
			{"index.html", indexData{PermAdmin: level}, `id="changesIncludeRemoved"`},
			{"changes.html", struct {
				CanIncludeRemoved bool
				AppTitle          string
			}{CanIncludeRemoved: level >= 2}, `id="includeRemoved"`},
		} {
			var b bytes.Buffer
			if err := tmpl.ExecuteTemplate(&b, page.name, page.data); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(b.String(), page.id); got != (level >= 2) {
				t.Errorf("%s level %d: checkbox visible=%v", page.name, level, got)
			}
			if strings.Contains(b.String(), page.id+` checked`) {
				t.Errorf("%s: removal checkbox must be unchecked by default", page.name)
			}
		}
	}
}
