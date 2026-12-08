package testenv

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// TokenEnvPrefix starts the environment variable that carries each test token.
//
//nolint:gosec // G101: an environment variable name prefix, not a credential.
const TokenEnvPrefix = "LF_TESTENV_TOKEN_"

// Descriptor tells a test runner how to reach its copy. Token values travel
// only through [Descriptor.Env]; JSON and reports carry variable names.
type Descriptor struct {
	ID       string            `json:"id"`
	State    string            `json:"state"`
	Hash     string            `json:"hash"`
	Template string            `json:"template"`
	DSN      string            `json:"dsn"`
	AppURL   string            `json:"app_url,omitempty"`
	Tokens   map[string]string `json:"-"`
}

// MarshalJSON encodes the descriptor with tokens as role → environment
// variable name, never the token value.
func (d *Descriptor) MarshalJSON() ([]byte, error) {
	type plain Descriptor
	refs := make(map[string]string, len(d.Tokens))
	for role := range d.Tokens {
		refs[role] = tokenEnvName(role)
	}
	return json.Marshal(struct {
		*plain
		Tokens map[string]string `json:"tokens"`
	}{(*plain)(d), refs})
}

// Env returns the environment a test runner needs to reach its copy, sorted.
func (d *Descriptor) Env() []string {
	env := []string{
		"TEST_DATABASE_URL=" + d.DSN,
		"LF_TESTENV_ID=" + d.ID,
		"LF_TESTENV_STATE=" + d.State,
		"LF_TESTENV_HASH=" + d.Hash,
	}
	if d.AppURL != "" {
		env = append(env, "TEST_BASE_URL="+d.AppURL)
	}
	for role, value := range d.Tokens {
		env = append(env, tokenEnvName(role)+"="+value)
	}
	sort.Strings(env)
	return env
}

// Report returns a short human summary of the descriptor without token values.
func (d *Descriptor) Report() string {
	var b strings.Builder
	fmt.Fprintf(&b, "test environment %s for state %q (template %s)", d.ID, d.State, d.Template)
	if d.AppURL != "" {
		fmt.Fprintf(&b, ", app at %s", d.AppURL)
	}
	if len(d.Tokens) > 0 {
		names := make([]string, 0, len(d.Tokens))
		for role := range d.Tokens {
			names = append(names, tokenEnvName(role))
		}
		sort.Strings(names)
		fmt.Fprintf(&b, ", tokens in %s", strings.Join(names, ", "))
	}
	return b.String()
}

// tokenEnvName returns the environment variable that carries role's token:
// the role upper-cased, with every character outside [A-Z0-9_] replaced by '_'.
func tokenEnvName(role string) string {
	name := []byte(strings.ToUpper(role))
	for i, c := range name {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' {
			name[i] = '_'
		}
	}
	return TokenEnvPrefix + string(name)
}

// redact replaces every non-empty token value in text with "[redacted]".
// Longer values are replaced first so a value that contains another is
// still fully hidden.
func redact(text string, tokens map[string]string) string {
	values := make([]string, 0, len(tokens))
	for _, v := range tokens {
		if v != "" {
			values = append(values, v)
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, "[redacted]")
	}
	return text
}
