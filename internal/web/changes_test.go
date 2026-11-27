package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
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

func TestRemovalCheckboxVisibility(t *testing.T) {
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
