package advice

import "testing"

func TestClassifyProviderUsesTheDecidedTable(t *testing.T) {
	cases := []struct {
		provider string
		want     Class
	}{
		{"codex", ClassPrimary},
		{"Codex", ClassPrimary},
		{"chatgpt", ClassPrimary},
		{"claude", ClassPrimary},
		{"anthropic", ClassPrimary},
		{"commandcode", ClassLabor},
		{"cmc", ClassLabor},
		{"opencode", ClassLabor},
		{"ollama", ClassLabor},
		{"antigravity", ClassLabor},
		{"kimi", ClassLabor},
		{"kimi-ai", ClassLabor},
		{"moonshot", ClassLabor},
		{"xai", ClassLabor},
		{"grok", ClassLabor},
		{"devin", ClassLabor},
		{"meta", ClassLabor},
		{"mistral", ClassLabor},
		// OpenAI-compatible keys and plugin-registered providers have no
		// decided class and must stay out of both rather than default to labour.
		{"openai-compatible-command code", ClassLabor},
		{"some-plugin", ClassUnclassified},
		{"", ClassUnclassified},
	}
	for _, tc := range cases {
		if got := ClassifyProvider(tc.provider); got != tc.want {
			t.Errorf("ClassifyProvider(%q) = %q, want %q", tc.provider, got, tc.want)
		}
	}
}

// Copilot is a model-directory name, not a credential source OMC can see, so a
// Copilot-shaped string must not be counted as either class.
func TestCopilotIsNotACredentialClass(t *testing.T) {
	if got := ClassifyProvider("copilot"); got != ClassUnclassified {
		t.Fatalf("copilot classified as %q, want unclassified", got)
	}
}

func TestProvidersOfGroupsAndDedupes(t *testing.T) {
	grouped := ProvidersOf([]string{"codex", "Codex", "claude", "cmc", "some-plugin", ""})
	primary := grouped[ClassPrimary]
	if len(primary) != 2 || primary[0] != "codex" || primary[1] != "claude" {
		t.Fatalf("primary providers = %v, want [codex claude]", primary)
	}
	labor := grouped[ClassLabor]
	if len(labor) != 1 || labor[0] != "commandcode" {
		t.Fatalf("labor providers = %v, want [commandcode]", labor)
	}
	unknown := grouped[ClassUnclassified]
	if len(unknown) != 1 || unknown[0] != "some-plugin" {
		t.Fatalf("unclassified providers = %v, want [some-plugin]", unknown)
	}
}
