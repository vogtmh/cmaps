package directory

import (
	"path/filepath"
	"testing"

	"companymaps/internal/store"
)

func TestFailedFullSyncDoesNotRecordRemovals(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer db.Close()
	for _, src := range []store.LdapSource{
		{ID: 1, Demo: true, Description: "Successful source"},
		{ID: 2, Type: "invalid", Description: "Failing source"},
	} {
		if err := db.PutLdapSource(src); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.PutSourceMirror("ldap", 1, []store.LdapUser{{Userid: "jane"}}); err != nil {
		t.Fatal(err)
	}
	s := Syncer{
		DB:                db,
		DemoDirectory:     func() []store.DirectoryUser { return nil },
		EnsureDemoAvatars: func([]store.DirectoryUser) {},
	}
	if _, err := s.RunADSync(); err == nil {
		t.Fatal("expected second source to fail")
	}
	users, err := db.GetSourceMirror("ldap", 1)
	if err != nil || len(users) != 1 || users[0].Userid != "jane" {
		t.Fatalf("failed sync changed snapshot: %+v, %v", users, err)
	}
	entries, err := db.ListChangelog(0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed sync recorded removals: %+v, %v", entries, err)
	}
	sources, err := db.ListLdapSources()
	if err != nil || sources[0].LastSync != "" {
		t.Fatalf("failed sync advanced LastSync: %+v, %v", sources, err)
	}
}

func TestADSyncRecordsRemovalOnce(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.PutLdapSource(store.LdapSource{ID: 1, Demo: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSourceMirror("ldap", 1, []store.LdapUser{{
		Userid: "jane", Givenname: "Jane", Surname: "Example", Description: "Engineer",
	}}); err != nil {
		t.Fatal(err)
	}
	s := Syncer{
		DB:                db,
		DemoDirectory:     func() []store.DirectoryUser { return nil },
		EnsureDemoAvatars: func([]store.DirectoryUser) {},
	}
	for range 2 {
		if count, err := s.RunADSync(); err != nil || count != 0 {
			t.Fatalf("sync = %d, %v; want empty successful sync", count, err)
		}
	}
	entries, err := db.ListChangelog(0)
	if err != nil || len(entries) != 1 || entries[0].Type != "Removed" || entries[0].Name != "Jane Example" {
		t.Fatalf("unexpected changelog after repeated sync: %+v, %v", entries, err)
	}
	users, err := db.GetSourceMirror("ldap", 1)
	if err != nil || len(users) != 0 {
		t.Fatalf("sync did not persist empty snapshot: %+v, %v", users, err)
	}
}
