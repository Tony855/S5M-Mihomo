package app

import "testing"

func TestEnsureAdminRejectsDatabaseWithoutEnabledAdmin(t *testing.T) {
	for _, tc := range []struct {
		name    string
		role    string
		disable bool
	}{
		{name: "operator only", role: "operator"},
		{name: "disabled admin", role: "admin", disable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := OpenStore(t.TempDir() + "/s5m.db")
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			if err := store.CreateUser("existing", "hash", tc.role); err != nil {
				t.Fatal(err)
			}
			if tc.disable {
				if _, err := store.db.Exec("UPDATE users SET enabled = 0 WHERE username = 'existing'"); err != nil {
					t.Fatal(err)
				}
			}
			a := &App{store: store, cfg: Config{AdminUser: "admin", AdminPass: "valid-admin-password-123"}}
			if err := a.ensureAdmin(); err == nil {
				t.Fatal("startup must reject a database without an enabled admin")
			}
			var count int
			if err := store.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 1 {
				t.Fatalf("ensureAdmin unexpectedly changed user records: count=%d", count)
			}
		})
	}
}

func TestEnsureAdminCreatesFirstAdminOnEmptyDatabase(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	a := &App{store: store, cfg: Config{AdminUser: "admin", AdminPass: "valid-admin-password-123"}}
	if err := a.ensureAdmin(); err != nil {
		t.Fatal(err)
	}
	count, err := store.CountEnabledAdmins()
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("enabled admin count=%d, want 1", count)
	}
}

func TestEnsureAdminAcceptsExistingEnabledAdmin(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.CreateUser("admin", "existing-hash", "admin"); err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}
	if err := a.ensureAdmin(); err != nil {
		t.Fatal(err)
	}
}
