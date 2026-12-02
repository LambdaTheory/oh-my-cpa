package advice

import "strings"

// Which class a card belongs to is decided by who issued the credential, not by
// the work it happened to serve. An agent that can both plan and build is still
// one vendor's credential: letting its usage move it between classes would put
// the same subscription's price and quota in a different bucket every cycle.
//
// The table below is the operator's decision, checked into code so the mapping
// has one reviewable home. It is read-only in the console: a provider outside
// the table stays unclassified until someone changes this file.

var classByProvider = map[string]Class{
	"codex":  ClassPrimary,
	"claude": ClassPrimary,

	"commandcode": ClassLabor,
	"opencode":    ClassLabor,
	"ollama":      ClassLabor,
	"antigravity": ClassLabor,
	"kimi":        ClassLabor,
	"kimi-ai":     ClassLabor,
	"xai":         ClassLabor,
	"devin":       ClassLabor,
	"meta":        ClassLabor,
	"mistral":     ClassLabor,
}

// providerAliases folds the spellings a credential's type or provider key can
// take onto the table's key. The quota package's own normalizer serves a
// different question - which reader parses a credential - and answers it for
// plugin keys by keeping their literal prefix, so this table spells them itself.
var providerAliases = map[string]string{
	"chatgpt":                        "codex",
	"openai":                         "codex",
	"anthropic":                      "claude",
	"cmc":                            "commandcode",
	"command-code":                   "commandcode",
	"command code":                   "commandcode",
	"openai-compatible-command code": "commandcode",
	"opc":                            "opencode",
	"openai-compatible-opencode":     "opencode",
	"moonshot":                       "kimi",
	"grok":                           "xai",
	"meta-muse":                      "meta",
	"meta_muse":                      "meta",
	"mistral-vibe":                   "mistral",
	"vibe":                           "mistral",
}

// ClassifyProvider maps a credential's provider key to its class.
//
// An unknown provider is returned as unclassified rather than defaulted into
// labour: a wrong class would spend quota under a class the team never agreed
// to, and it would do so silently.
func ClassifyProvider(provider string) Class {
	normalized := normalizeProvider(provider)
	if class, ok := classByProvider[normalized]; ok {
		return class
	}
	return ClassUnclassified
}

// normalizeProvider lowercases, trims and folds an alias onto the table key.
func normalizeProvider(provider string) string {
	normalized := strings.ToLower(strings.TrimSpace(provider))
	if alias, ok := providerAliases[normalized]; ok {
		return alias
	}
	return normalized
}

// ProvidersOf lists, in the order given, the providers that map into a class.
// The console shows this beside the class name so an operator can see which
// vendors a verdict covers without opening the credential list.
func ProvidersOf(providers []string) map[Class][]string {
	grouped := map[Class][]string{}
	seen := map[Class]map[string]bool{}
	for _, provider := range providers {
		normalized := normalizeProvider(provider)
		if normalized == "" {
			continue
		}
		class := ClassifyProvider(provider)
		if seen[class] == nil {
			seen[class] = map[string]bool{}
		}
		if seen[class][normalized] {
			continue
		}
		seen[class][normalized] = true
		grouped[class] = append(grouped[class], normalized)
	}
	return grouped
}
