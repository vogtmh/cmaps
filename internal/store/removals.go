package store

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// SourceMirror is a successfully fetched LDAP or EntraID placement snapshot.
type SourceMirror struct {
	Kind  string
	ID    int
	Users []LdapUser
}

// SyncSourceMirrors commits a sync's snapshots and removal events together.
// Only people absent from every enabled, assigning directory source count as
// removed. Configuration changes use Put/DeleteSourceMirror instead, so removing
// or disabling a source does not announce personnel removals.
func (db *DB) SyncSourceMirrors(updates []SourceMirror) error {
	return db.bolt.Update(func(tx *bolt.Tx) error {
		sources := map[string]bool{}
		for _, cfg := range []struct {
			kind   string
			bucket []byte
		}{{"ldap", BucketLdapSrc}, {"entra", BucketEntraSrc}} {
			if err := tx.Bucket(cfg.bucket).ForEach(func(_, v []byte) error {
				var src struct {
					ID       int  `json:"id"`
					Disabled bool `json:"disabled"`
				}
				if err := json.Unmarshal(v, &src); err != nil {
					return err
				}
				sources[string(srcKey(cfg.kind, src.ID))] = !src.Disabled
				return nil
			}); err != nil {
				return fmt.Errorf("reading %s sources: %w", cfg.kind, err)
			}
		}
		if data := tx.Bucket(BucketMeta).Get(metaSourceOrder); data != nil {
			var rules []SourceRule
			if err := json.Unmarshal(data, &rules); err != nil {
				return fmt.Errorf("reading source assignment rules: %w", err)
			}
			for _, rule := range rules {
				if _, exists := sources[rule.Ref]; exists && rule.NoAssign {
					sources[rule.Ref] = false
				}
			}
		}

		b := tx.Bucket(BucketSrcMirror)
		var previous []LdapUser
		for _, update := range updates {
			key := srcKey(update.Kind, update.ID)
			assign, exists := sources[string(key)]
			if !exists {
				return fmt.Errorf("unknown directory source %s", key)
			}
			if assign {
				if data := b.Get(key); data != nil {
					var users []LdapUser
					if err := json.Unmarshal(data, &users); err != nil {
						return fmt.Errorf("reading source mirror %s: %w", key, err)
					}
					previous = append(previous, users...)
				}
			}
			data, err := json.Marshal(update.Users)
			if err != nil {
				return err
			}
			if err := b.Put(key, data); err != nil {
				return err
			}
		}

		present := map[string]bool{}
		for ref, assign := range sources {
			if !assign {
				continue
			}
			data := b.Get([]byte(ref))
			if data == nil {
				continue // A new source has not been synced yet.
			}
			var users []LdapUser
			if err := json.Unmarshal(data, &users); err != nil {
				return fmt.Errorf("reading source mirror %s: %w", ref, err)
			}
			for _, u := range users {
				for _, key := range placementIdentityKeys(u) {
					present[key] = true
				}
			}
		}

		now := time.Now().In(db.loc)
		for _, u := range previous {
			keys := placementIdentityKeys(u)
			found := false
			for _, key := range keys {
				if present[key] {
					found = true
					break
				}
			}
			if found {
				continue
			}
			if len(keys) == 0 {
				return fmt.Errorf("directory placement has no identifier")
			}
			name := strings.TrimSpace(u.Givenname + " " + u.Surname)
			if name == "" {
				name = u.Userid
			}
			if err := addChangelog(tx, ChangelogEntry{
				Year: now.Year(), Month: int(now.Month()), Day: now.Day(),
				Hour: now.Hour(), Minute: now.Minute(),
				Name: name, Avatar: u.Userid, Type: "Removed", Oldvalue: u.Description,
			}); err != nil {
				return fmt.Errorf("recording directory removal: %w", err)
			}
			// Multiple desks or sources must produce just one removal per person.
			for _, key := range keys {
				present[key] = true
			}
		}
		return nil
	})
}

func placementIdentityKeys(u LdapUser) []string {
	var keys []string
	if id := strings.ToLower(strings.TrimSpace(u.Userid)); id != "" {
		keys = append(keys, "id:"+id)
	}
	if sam := strings.ToLower(strings.TrimSpace(u.Samaccountname)); sam != "" {
		keys = append(keys, "sam:"+sam)
	}
	for _, mail := range append([]string{u.Mail}, u.Aliases...) {
		if mail = strings.ToLower(strings.TrimSpace(mail)); mail != "" {
			keys = append(keys, "mail:"+mail)
		}
	}
	return keys
}
