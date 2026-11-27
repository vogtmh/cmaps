package store

import (
	"reflect"
	"testing"
	"time"
)

func TestSyncSourceMirrorsRemovals(t *testing.T) {
	person := LdapUser{
		Userid: "jane", Samaccountname: "account-jane", Givenname: "Jane", Surname: "Example",
		Mail: "jane@example.test", Office: "A1", Description: "Engineer",
	}
	otherDesk := person
	otherDesk.Office = "A2"
	renamedID := person
	renamedID.Userid = "JANE_NEW"
	renamedMail := renamedID
	renamedMail.Mail = "jane.renamed@example.test"
	alias := LdapUser{Userid: "entra-jane", Mail: "new@example.test", Aliases: []string{"JANE@EXAMPLE.TEST"}}

	for _, tc := range []struct {
		name         string
		oldLDAP      []LdapUser
		oldEntra     []LdapUser
		updates      []SourceMirror
		disableLDAP  bool
		disableEntra bool
		noAssign     string
		want         int
	}{
		{name: "first sync", updates: []SourceMirror{{Kind: "ldap", ID: 1, Users: []LdapUser{person}}}},
		{name: "removed once for all desks", oldLDAP: []LdapUser{person, otherDesk},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}}, want: 1},
		{name: "remaining desk", oldLDAP: []LdapUser{person, otherDesk},
			updates: []SourceMirror{{Kind: "ldap", ID: 1, Users: []LdapUser{otherDesk}}}},
		{name: "same mail new identifier", oldLDAP: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1, Users: []LdapUser{renamedID}}}},
		{name: "same account renamed mail", oldLDAP: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1, Users: []LdapUser{renamedMail}}}},
		{name: "still in Entra by alias", oldLDAP: []LdapUser{person}, oldEntra: []LdapUser{alias},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}}},
		{name: "moved between sources in full sync", oldLDAP: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}, {Kind: "entra", ID: 1, Users: []LdapUser{person}}}},
		{name: "removed from both sources once", oldLDAP: []LdapUser{person}, oldEntra: []LdapUser{alias},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}, {Kind: "entra", ID: 1}}, want: 1},
		{name: "Entra removal", oldEntra: []LdapUser{person},
			updates: []SourceMirror{{Kind: "entra", ID: 1}}, want: 1},
		{name: "disabled source does not hide real removal", oldLDAP: []LdapUser{person}, oldEntra: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}}, disableEntra: true, want: 1},
		{name: "unassigned source does not hide real removal", oldLDAP: []LdapUser{person}, oldEntra: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}}, noAssign: "entra:1", want: 1},
		{name: "disabling source is not a departure", oldLDAP: []LdapUser{person},
			updates: []SourceMirror{{Kind: "entra", ID: 1}}, disableLDAP: true},
		{name: "unassigning source is not a departure", oldLDAP: []LdapUser{person},
			updates: []SourceMirror{{Kind: "ldap", ID: 1}}, noAssign: "ldap:1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			if err := db.PutLdapSource(LdapSource{ID: 1, Disabled: tc.disableLDAP}); err != nil {
				t.Fatal(err)
			}
			if err := db.PutEntraSource(EntraSource{ID: 1, Disabled: tc.disableEntra}); err != nil {
				t.Fatal(err)
			}
			if err := db.SetSourceOrder([]SourceRule{{Ref: tc.noAssign, NoAssign: true}}); err != nil {
				t.Fatal(err)
			}
			for _, old := range []SourceMirror{{Kind: "ldap", ID: 1, Users: tc.oldLDAP}, {Kind: "entra", ID: 1, Users: tc.oldEntra}} {
				if err := db.PutSourceMirror(old.Kind, old.ID, old.Users); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err := db.SyncSourceMirrors(tc.updates); err != nil {
					t.Fatal(err)
				}
			}
			entries, err := db.ListChangelog(0)
			if err != nil || len(entries) != tc.want {
				t.Fatalf("changelog = %+v, err = %v; want %d events", entries, err, tc.want)
			}
			if tc.want == 1 {
				e := entries[0]
				if e.Type != "Removed" || e.Name != "Jane Example" || e.Avatar != "jane" || e.Oldvalue != "Engineer" || e.Newvalue != "" {
					t.Errorf("unexpected removal: %+v", e)
				}
				now := time.Now().In(db.Location())
				if e.Year != now.Year() || e.Month != int(now.Month()) || e.Day != now.Day() {
					t.Errorf("unexpected removal date: %+v", e)
				}
			}
			for _, update := range tc.updates {
				got, err := db.GetSourceMirror(update.Kind, update.ID)
				if err != nil || !reflect.DeepEqual(got, update.Users) {
					t.Errorf("snapshot = %+v, err = %v; want %+v", got, err, update.Users)
				}
			}
		})
	}
}

func TestSyncSourceMirrorsRollback(t *testing.T) {
	db := newTestDB(t)
	if err := db.PutLdapSource(LdapSource{ID: 1}); err != nil {
		t.Fatal(err)
	}
	before := []LdapUser{
		{Userid: "jane", Givenname: "Jane", Surname: "Example", Office: "A1"},
		{Givenname: "Invalid", Office: "A2"},
	}
	if err := db.PutSourceMirror("ldap", 1, before); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncSourceMirrors([]SourceMirror{{Kind: "ldap", ID: 1}}); err == nil {
		t.Fatal("expected invalid previous placement to abort the transaction")
	}
	got, err := db.GetSourceMirror("ldap", 1)
	if err != nil || !reflect.DeepEqual(got, before) {
		t.Fatalf("failed transaction changed snapshot: %+v, %v", got, err)
	}
	entries, err := db.ListChangelog(0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed transaction persisted events: %+v, %v", entries, err)
	}
}

func TestDeletingSourceDoesNotAnnounceRemoval(t *testing.T) {
	db := newTestDB(t)
	if err := db.PutLdapSource(LdapSource{ID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSourceMirror("ldap", 1, []LdapUser{{Userid: "jane"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteLdapSource(1); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteSourceMirror("ldap", 1); err != nil {
		t.Fatal(err)
	}
	if err := db.SyncSourceMirrors(nil); err != nil {
		t.Fatal(err)
	}
	entries, err := db.ListChangelog(0)
	if err != nil || len(entries) != 0 {
		t.Fatalf("source deletion produced events: %+v, %v", entries, err)
	}
}
