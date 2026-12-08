package auth

import (
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
)

func stateWithTokens() *model.State {
	return &model.State{
		Tokens: map[string]model.Token{
			"reader-key":   {Key: "reader-key", TenantID: "t1", Role: model.RoleReader},
			"platform-key": {Key: "platform-key", TenantID: "", Role: model.RolePlatform},
		},
	}
}

func TestBearerPrefersAuthorization(t *testing.T) {
	cases := []struct {
		name, auth, key, want string
	}{
		{"bearer prefix", "Bearer abc", "", "abc"},
		{"lowercase prefix", "bearer abc", "", "abc"},
		{"raw header", "abc", "", "abc"},
		{"falls back to api key header", "", "XYZ", "XYZ"},
		{"authorization wins", "Bearer abc", "XYZ", "abc"},
		{"empty", "", "", ""},
		{"whitespace", "  Bearer   abc  ", "", "abc"},
	}
	for _, c := range cases {
		if got := Bearer(c.auth, c.key); got != c.want {
			t.Errorf("%s: Bearer(%q, %q) = %q, want %q", c.name, c.auth, c.key, got, c.want)
		}
	}
}

func TestLookup(t *testing.T) {
	st := stateWithTokens()
	p, ok := Lookup(st, "reader-key")
	if !ok {
		t.Fatal("Lookup rejected a valid key")
	}
	if p.TenantID != "t1" || p.Role != model.RoleReader {
		t.Fatalf("principal = %+v", p)
	}
	if _, ok := Lookup(st, "missing"); ok {
		t.Error("Lookup accepted an unknown key")
	}
	if _, ok := Lookup(st, ""); ok {
		t.Error("Lookup accepted an empty key")
	}
}

func TestHasRoles(t *testing.T) {
	reader := Principal{Role: model.RoleReader}
	if !reader.Has(model.RoleReader, model.RoleAdmin) {
		t.Error("reader should be allowed on a reader role")
	}
	if reader.Has(model.RoleEditor) {
		t.Error("reader should not be allowed on an editor role")
	}
	platform := Principal{Role: model.RolePlatform}
	if !platform.Has(model.RoleEditor) {
		t.Error("platform role should pass every check")
	}
	empty := Principal{}
	if empty.Has(model.RoleReader) {
		t.Error("empty principal must not pass a role check")
	}
	if empty.Has() {
		t.Error("empty principal must not pass an empty role check")
	}
}

func TestCanAccessTenant(t *testing.T) {
	reader := Principal{TenantID: "t1", Role: model.RoleReader}
	if !reader.CanAccessTenant("t1") {
		t.Error("reader must access its own tenant")
	}
	if reader.CanAccessTenant("t2") {
		t.Error("reader must not access another tenant")
	}
	if reader.CanAccessTenant("") {
		t.Error("reader must not access an empty tenant id")
	}
	platform := Principal{Role: model.RolePlatform}
	if !platform.CanAccessTenant("t2") {
		t.Error("platform must access any tenant")
	}
}

func TestValidRole(t *testing.T) {
	for _, role := range []string{
		model.RoleIngest, model.RoleReader, model.RoleEditor,
		model.RoleAnalyst, model.RoleAdmin, model.RolePlatform,
	} {
		if !ValidRole(role) {
			t.Errorf("ValidRole(%q) = false", role)
		}
	}
	for _, role := range []string{"", "root", "Reader"} {
		if ValidRole(role) {
			t.Errorf("ValidRole(%q) = true", role)
		}
	}
}
