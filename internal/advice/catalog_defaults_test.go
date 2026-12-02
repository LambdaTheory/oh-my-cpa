package advice

import "testing"

// Every default has to be checkable against a vendor page: without a source and
// a check date the value is just a memory, and AC-59 forbids that. This runs
// over the whole table so a new row that forgets its provenance fails here.
func TestCatalogDefaultsCarryASourceAndCheckDate(t *testing.T) {
	rows := CatalogDefaults()
	if len(rows) == 0 {
		t.Fatal("no official defaults are defined")
	}
	for _, row := range rows {
		label := row.Provider + "/" + row.PlanID
		if row.Provider == "" || row.PlanID == "" || row.PlanName == "" {
			t.Errorf("%s: provider, plan id and plan name are required", label)
		}
		if row.OfficialSourceURL == "" {
			t.Errorf("%s: no official source link", label)
		}
		if row.OfficialCheckedOn != OfficialCheckedOn {
			t.Errorf("%s: checked on %q, want %q", label, row.OfficialCheckedOn, OfficialCheckedOn)
		}
		if row.SourceQuote == "" {
			t.Errorf("%s: no excerpt backing the amounts", label)
		}
	}
}

// A duplicated (provider, plan) would make CatalogDefault answer with whichever
// row happened to be first, and a later edit could silently change which.
func TestCatalogDefaultsHaveUniqueKeys(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range CatalogDefaults() {
		key := row.Provider + "\x00" + row.PlanID
		if seen[key] {
			t.Fatalf("duplicate default for %s/%s", row.Provider, row.PlanID)
		}
		seen[key] = true
	}
}

// The values that the official pages did not publish must stay nil, because a
// zero would read as "costs nothing" and a made-up number would enter every
// recommendation. Each assertion is one documented gap from the official study.
func TestCatalogDefaultsLeaveUnpublishedAmountsEmpty(t *testing.T) {
	// Claude publishes only relative multiples (Pro = 1x); no absolute grant.
	for _, plan := range []string{"pro", "max", "ultra"} {
		row, ok := CatalogDefault("claude", plan)
		if !ok {
			t.Fatalf("claude/%s should be a known type", plan)
		}
		if row.OfficialGrant != nil {
			t.Errorf("claude/%s publishes no absolute grant, got %v", plan, *row.OfficialGrant)
		}
	}
	// Codex publishes message estimates per model, never one absolute quota.
	for _, plan := range []string{"plus", "pro-100", "business-standard"} {
		row, ok := CatalogDefault("codex", plan)
		if !ok {
			t.Fatalf("codex/%s should be a known type", plan)
		}
		if row.OfficialGrant != nil {
			t.Errorf("codex/%s publishes no absolute grant, got %v", plan, *row.OfficialGrant)
		}
		if row.OfficialPriceUSD == nil {
			t.Errorf("codex/%s has an official price and must not be待填", plan)
		}
	}
	// OpenCode's allowance is per-model dollars, not one figure.
	if row, ok := CatalogDefault("opencode", "go"); !ok || row.OfficialGrant != nil {
		t.Errorf("opencode/go has no single monthly figure; ok=%v grant=%v", ok, row.OfficialGrant)
	}
	// Google AI Plus price was unreadable (Google One page unreachable).
	if row, ok := CatalogDefault("antigravity", "google-ai-plus"); !ok || row.OfficialPriceUSD != nil {
		t.Errorf("antigravity/google-ai-plus price was not found; ok=%v price=%v", ok, row.OfficialPriceUSD)
	}
	// Kimi prices were not readable (front-end rendered pages).
	if row, ok := CatalogDefault("kimi", "new-plus"); !ok || row.OfficialPriceUSD != nil {
		t.Errorf("kimi/new-plus price was not found; ok=%v price=%v", ok, row.OfficialPriceUSD)
	}
}

// The amounts that were published must be present and exact, so a typo shows up
// here instead of in a recommendation. These are read straight from the study's
// "看到的" columns.
func TestCatalogDefaultsMatchTheOfficialAmounts(t *testing.T) {
	cases := []struct {
		provider string
		plan     string
		price    *float64
		grant    *float64
		unit     string
	}{
		{"codex", "plus", ptr(20), nil, ""},
		{"codex", "pro-500", ptr(500), nil, ""},
		{"claude", "ultra", ptr(200), nil, ""},
		{"commandcode", "go", ptr(1), ptr(10), "credit"},
		{"commandcode", "pro", ptr(20), ptr(110), "credit"},
		{"commandcode", "max-20x", ptr(200), ptr(300), "credit"},
		{"opencode", "go", ptr(10), nil, "usd"},
		{"devin", "teams", ptr(80), nil, "credit"},
		{"mistral", "pro", ptr(14.99), nil, "message"},
	}
	for _, tc := range cases {
		row, ok := CatalogDefault(tc.provider, tc.plan)
		if !ok {
			t.Fatalf("%s/%s is missing", tc.provider, tc.plan)
		}
		assertAmount(t, tc.provider+"/"+tc.plan+" price", row.OfficialPriceUSD, tc.price)
		assertAmount(t, tc.provider+"/"+tc.plan+" grant", row.OfficialGrant, tc.grant)
		if row.GrantUnit != tc.unit {
			t.Errorf("%s/%s grant unit = %q, want %q", tc.provider, tc.plan, row.GrantUnit, tc.unit)
		}
	}
}

// CatalogDefault must fold the same provider spellings classification folds, or
// a credential stored under an alias would never match its researched row.
func TestCatalogDefaultFoldsProviderAliases(t *testing.T) {
	// Each alias is paired with a plan its canonical provider actually has.
	cases := []struct{ alias, canonical, plan string }{
		{"cmc", "commandcode", "pro"},
		{"command-code", "commandcode", "pro"},
		{"opc", "opencode", "go"},
		{"anthropic", "claude", "pro"},
		{"chatgpt", "codex", "plus"},
		{"vibe", "mistral", "pro"},
	}
	for _, tc := range cases {
		fromAlias, ok := CatalogDefault(tc.alias, tc.plan)
		if !ok {
			t.Errorf("alias %q did not resolve to %s", tc.alias, tc.canonical)
			continue
		}
		want, ok := CatalogDefault(tc.canonical, tc.plan)
		if !ok {
			t.Fatalf("%s/%s is missing", tc.canonical, tc.plan)
		}
		if fromAlias.Provider != want.Provider {
			t.Errorf("alias %q resolved to %q, want %q", tc.alias, fromAlias.Provider, want.Provider)
		}
	}
}

// A type this build never researched must not be answered with an invented
// default: the caller has to see ok=false and show 待填 itself.
func TestCatalogDefaultRefusesUnknownTypes(t *testing.T) {
	for _, tc := range []struct{ provider, plan string }{
		{"copilot", "pro"},          // copilot is unclassified, not in the table
		{"codex", "does-not-exist"}, // known provider, unknown plan
		{"", "pro"},                 // no provider
		{"codex", ""},               // no plan
	} {
		if _, ok := CatalogDefault(tc.provider, tc.plan); ok {
			t.Errorf("CatalogDefault(%q, %q) should be unknown", tc.provider, tc.plan)
		}
	}
}

// The lookup matches on either the stable plan id or the display name, so the
// panel can ask with whatever it has and still land on one row.
func TestCatalogDefaultMatchesByIdOrName(t *testing.T) {
	byID, ok := CatalogDefault("claude", "max")
	if !ok {
		t.Fatal("claude/max is missing")
	}
	byName, ok := CatalogDefault("claude", "Max")
	if !ok {
		t.Fatal("claude/Max by name is missing")
	}
	if byID.PlanID != byName.PlanID {
		t.Fatalf("id and name resolved to different rows: %q vs %q", byID.PlanID, byName.PlanID)
	}
}

// A caller must not be able to edit the shared table by mutating a returned
// pointer; otherwise one request could rewrite a default for every later one.
func TestCatalogDefaultHandsOutCopies(t *testing.T) {
	first, ok := CatalogDefault("codex", "plus")
	if !ok || first.OfficialPriceUSD == nil {
		t.Fatal("codex/plus price is missing")
	}
	*first.OfficialPriceUSD = 0.01
	second, _ := CatalogDefault("codex", "plus")
	if second.OfficialPriceUSD == nil || *second.OfficialPriceUSD != 20 {
		t.Fatalf("editing a returned default changed the table: got %v", second.OfficialPriceUSD)
	}
}

// R-3: a row's link must point at the page its price and grant were actually
// read from. These rows used to point at a window/quota page while their prices
// came from the pricing page; a reviewer could not check the number the link
// claimed to back.
func TestCatalogDefaultsLinkThePageTheirAmountsCameFrom(t *testing.T) {
	cases := []struct{ provider, plan, source string }{
		{"codex", "business-standard", "https://developers.openai.com/codex/pricing"},
		{"codex", "business-premium", "https://developers.openai.com/codex/pricing"},
		{"codex", "enterprise", "https://developers.openai.com/codex/pricing"},
		{"opencode", "go-teams", "https://opencode.ai/console/go"},
	}
	for _, tc := range cases {
		row, ok := CatalogDefault(tc.provider, tc.plan)
		if !ok {
			t.Fatalf("%s/%s is missing", tc.provider, tc.plan)
		}
		if row.OfficialSourceURL != tc.source {
			t.Errorf("%s/%s source = %q, want %q", tc.provider, tc.plan, row.OfficialSourceURL, tc.source)
		}
	}
}

func assertAmount(t *testing.T, label string, got, want *float64) {
	t.Helper()
	switch {
	case want == nil && got != nil:
		t.Errorf("%s: want 待填 (nil), got %v", label, *got)
	case want != nil && got == nil:
		t.Errorf("%s: want %v, got 待填 (nil)", label, *want)
	case want != nil && got != nil && *want != *got:
		t.Errorf("%s: want %v, got %v", label, *want, *got)
	}
}
