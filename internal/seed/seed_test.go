package seed

import (
	"testing"

	"github.com/DaniellaDance/OyNextKZ/internal/model"
	"github.com/DaniellaDance/OyNextKZ/internal/store"
)

func TestEnsureSeedsDemoTenant(t *testing.T) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	created, err := Ensure(st)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !created {
		t.Fatal("Ensure reported no seed on an empty store")
	}

	_ = st.Read(func(state *model.State) error {
		tenant, ok := state.Tenants[TenantID]
		if !ok {
			t.Fatalf("tenant %q missing", TenantID)
		}
		if tenant.Name != TenantName || tenant.RetentionDays <= 0 || len(tenant.Languages) != 3 {
			t.Errorf("tenant = %+v", tenant)
		}

		wantRoles := map[string]string{
			IngestToken:  model.RoleIngest,
			ReaderToken:  model.RoleReader,
			EditorToken:  model.RoleEditor,
			AnalystToken: model.RoleAnalyst,
			AdminToken:   model.RoleAdmin,
		}
		if len(state.Tokens) != len(wantRoles) {
			t.Fatalf("tokens = %d, want %d", len(state.Tokens), len(wantRoles))
		}
		for key, role := range wantRoles {
			token, ok := state.Tokens[key]
			if !ok {
				t.Errorf("token %q missing", key)
				continue
			}
			if token.Role != role || token.TenantID != TenantID {
				t.Errorf("token %q = %+v, want role %q in %q", key, token, role, TenantID)
			}
		}

		if len(state.Contents) != len(demoItems) {
			t.Errorf("contents = %d, want %d", len(state.Contents), len(demoItems))
		}
		pending := 0
		for i := 1; i <= len(demoItems); i++ {
			id := "cnt_demo_" + itoa(i)
			c, ok := state.Contents[id]
			if !ok {
				t.Fatalf("content %q missing", id)
			}
			if c.TenantID != TenantID || c.Title == "" || c.PublishedAt.IsZero() {
				t.Errorf("content %q = %+v", id, c)
			}
			if !model.ValidLang(c.Lang) {
				t.Errorf("content %q has invalid lang %q", id, c.Lang)
			}
			switch c.Status {
			case model.StatusActive, model.StatusPending:
			default:
				t.Errorf("content %q has unexpected status %q", id, c.Status)
			}
			if c.Status == model.StatusPending {
				pending++
			}
		}
		if pending == 0 {
			t.Error("the ambiguous demo item did not land in the review queue")
		}

		rule, ok := state.Rules["rule_demo_promote"]
		if !ok || !rule.Active || rule.TenantID != TenantID || rule.Kind != model.RulePromote {
			t.Errorf("promote rule = %+v (present %v)", rule, ok)
		}
		exp, ok := state.Experiments["exp_home_top"]
		if !ok || exp.Status != model.ExperimentRunning || len(exp.Variants) != 2 || exp.Block != "home_top" {
			t.Errorf("experiment = %+v (present %v)", exp, ok)
		}
		return nil
	})
}

func TestEnsureIsIdempotent(t *testing.T) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(st); err != nil {
		t.Fatal(err)
	}
	var before int
	_ = st.Read(func(state *model.State) error {
		before = len(state.Contents)
		return nil
	})
	created, err := Ensure(st)
	if err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if created {
		t.Error("second Ensure reported a new seed")
	}
	_ = st.Read(func(state *model.State) error {
		if len(state.Contents) != before {
			t.Errorf("contents changed from %d to %d", before, len(state.Contents))
		}
		if len(state.Tokens) != 5 {
			t.Errorf("tokens = %d, want 5", len(state.Tokens))
		}
		return nil
	})
}

func TestEnsureKeepsExistingData(t *testing.T) {
	st, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(func(state *model.State) error {
		state.Tenants["other"] = model.Tenant{ID: "other", Name: "Other"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	created, err := Ensure(st)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if created {
		t.Error("Ensure seeded a store that already had a tenant")
	}
	_ = st.Read(func(state *model.State) error {
		if _, ok := state.Tenants[TenantID]; ok {
			t.Error("Ensure added a demo tenant to a non-empty store")
		}
		return nil
	})
}
