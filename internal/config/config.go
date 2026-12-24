// Package config holds the built-in defaults, the global config file and
// per-project overrides.
//
// Precedence (later wins): defaults < ~/.openrouting/config.json
// < ~/.openrouting/projects/<id>/config.json. Objects merge key by key;
// lists and scalars replace.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"openrouting/internal/ojson"
)

//go:embed defaults.json
var defaultsJSON []byte

//go:embed starter.json
var starterJSON []byte

// Error is a configuration problem the user must fix.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func mustObject(data []byte) *ojson.Object {
	v, err := ojson.Decode(data)
	if err != nil {
		panic(err)
	}
	return v.(*ojson.Object)
}

// Defaults returns a fresh copy of the built-in config.
func Defaults() *ojson.Object { return mustObject(defaultsJSON) }

// Starter returns the starter global config written by `openroute init`.
func Starter() *ojson.Object { return mustObject(starterJSON) }

// Home is OPENROUTING_HOME or ~/.openrouting.
func Home() string {
	if h := os.Getenv("OPENROUTING_HOME"); h != "" {
		return filepath.Clean(h)
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, ".openrouting")
}

// GlobalPath is the global config file.
func GlobalPath() string { return filepath.Join(Home(), "config.json") }

// DeepMerge returns base with override merged in; keys starting with "$" are skipped.
func DeepMerge(base, override *ojson.Object) *ojson.Object {
	out := ojson.Clone(base).(*ojson.Object)
	for _, key := range override.Keys() {
		if strings.HasPrefix(key, "$") {
			continue
		}
		value := override.Val(key)
		vo, vIsObj := value.(*ojson.Object)
		bo, bIsObj := out.Val(key).(*ojson.Object)
		if vIsObj && bIsObj {
			out.Set(key, DeepMerge(bo, vo))
		} else {
			out.Set(key, ojson.Clone(value))
		}
	}
	return out
}

// ReadJSON reads a JSON object; a missing file is an empty object.
func ReadJSON(path string) (*ojson.Object, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ojson.NewObject(), nil
		}
		return nil, err
	}
	v, err := ojson.Decode(data)
	if err != nil {
		return nil, &Error{fmt.Sprintf("%s is not valid JSON: %v", path, err)}
	}
	obj, ok := v.(*ojson.Object)
	if !ok {
		return nil, &Error{fmt.Sprintf("%s must hold a JSON object", path)}
	}
	return obj, nil
}

// Load merges defaults, the global config and an optional project config, then validates.
func Load(projectConfig string) (*ojson.Object, error) {
	g, err := ReadJSON(GlobalPath())
	if err != nil {
		return nil, err
	}
	layers := []*ojson.Object{g}
	if projectConfig != "" {
		p, err := ReadJSON(projectConfig)
		if err != nil {
			return nil, err
		}
		layers = append(layers, p)
	}
	return Build(layers...)
}

// Build merges the defaults and the given layers (global first, then project),
// resolves "extends" and validates: the effective config, as Load makes it.
func Build(layers ...*ojson.Object) (*ojson.Object, error) {
	cfg := Defaults()
	for _, l := range layers {
		cfg = DeepMerge(cfg, l)
	}
	if backends := cfg.Obj("backends"); backends != nil {
		resolved, err := ResolveExtends(backends)
		if err != nil {
			return nil, err
		}
		cfg.Set("backends", resolved)
	}
	if err := Validate(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ResolveExtends builds each backend that has "extends": NAME from a copy of
// backend NAME with its own keys merged over it. Runs after all config layers are merged.
func ResolveExtends(backends *ojson.Object) (*ojson.Object, error) {
	done := map[string]any{}
	var resolve func(name string, chain []string) (any, error)
	resolve = func(name string, chain []string) (any, error) {
		if v, ok := done[name]; ok {
			return v, nil
		}
		for _, c := range chain {
			if c == name {
				loop := append(append([]string(nil), chain...), name)
				return nil, &Error{fmt.Sprintf("backend '%s': extends loop (%s)", chain[0], strings.Join(loop, " -> "))}
			}
		}
		v := backends.Val(name)
		b, isObj := v.(*ojson.Object)
		var base any
		if isObj {
			base = b.Val("extends")
		}
		if base == nil {
			done[name] = v
			return v, nil
		}
		baseName, isStr := base.(string)
		if !isStr {
			return nil, &Error{fmt.Sprintf("backend '%s': extends must be a backend name", name)}
		}
		if backends.Obj(baseName) == nil {
			return nil, &Error{fmt.Sprintf("backend '%s': extends unknown backend '%s'", name, baseName)}
		}
		parent, err := resolve(baseName, append(append([]string(nil), chain...), name))
		if err != nil {
			return nil, err
		}
		merged := DeepMerge(parent.(*ojson.Object), b)
		done[name] = merged
		return merged, nil
	}
	out := ojson.NewObject()
	for _, name := range backends.Keys() {
		v, err := resolve(name, nil)
		if err != nil {
			return nil, err
		}
		out.Set(name, v)
	}
	return out, nil
}

// Validate checks kinds and backends.
func Validate(cfg *ojson.Object) error {
	backends := cfg.Obj("backends")
	kinds := cfg.Obj("kinds")
	for _, name := range kinds.Keys() {
		kind := kinds.Obj(name)
		mode := kind.Val("mode")
		if mode != "read" && mode != "write" {
			return &Error{fmt.Sprintf("kind '%s': mode must be 'read' or 'write'", name)}
		}
		route := kind.Val("route")
		if !ojson.Truthy(route) {
			return &Error{fmt.Sprintf("kind '%s': route is empty", name)}
		}
		steps, _ := route.([]any)
		for _, s := range steps {
			step, _ := s.(*ojson.Object)
			b := step.Val("backend")
			bs, ok := b.(string)
			if !ok || !backends.Has(bs) {
				return &Error{fmt.Sprintf("kind '%s': unknown backend '%s'", name, ojson.Str(b))}
			}
			if agent, has := step.Get("agent"); has {
				if s, isStr := agent.(string); !isStr || s == "" {
					return &Error{fmt.Sprintf("kind '%s': a route step's agent must be a non-empty string", name)}
				}
				if !ojson.Truthy(backends.Obj(bs).Val("agent_args")) {
					return &Error{fmt.Sprintf("kind '%s': backend '%s' has no agent_args, so its route step cannot set agent", name, bs)}
				}
			}
			if env, has := step.Get("env"); has {
				if _, isObj := env.(*ojson.Object); !isObj {
					return &Error{fmt.Sprintf("kind '%s': a route step's env must be an object", name)}
				}
			}
		}
	}
	if err := validateKindVerify(cfg); err != nil {
		return err
	}
	if err := validateRouting(cfg); err != nil {
		return err
	}
	if err := validateChatFailover(cfg); err != nil {
		return err
	}
	if raw, has := cfg.Get("evidence"); has {
		ev, ok := raw.(*ojson.Object)
		if !ok {
			return &Error{"evidence must be an object"}
		}
		if s, has := ev.Get("strict"); has {
			if _, isBool := s.(bool); !isBool {
				return &Error{"evidence.strict must be true or false"}
			}
		}
	}
	for _, name := range backends.Keys() {
		b := backends.Obj(name)
		if !ojson.Truthy(b.Val("command")) {
			return &Error{fmt.Sprintf("backend '%s': command is empty", name)}
		}
		via, has := b.Get("prompt_via")
		if !has {
			via = "stdin"
		}
		if via != "stdin" && via != "arg" {
			return &Error{fmt.Sprintf("backend '%s': prompt_via must be 'stdin' or 'arg'", name)}
		}
		if via == "arg" && !containsPrompt(b.Val("command")) {
			return &Error{fmt.Sprintf("backend '%s': prompt_via 'arg' needs a {prompt} entry in command", name)}
		}
	}
	return validateVerification(cfg)
}

// validateChatFailover checks chat.failover: enabled and an account list.
func validateChatFailover(cfg *ojson.Object) error {
	raw, has := cfg.Obj("chat").Get("failover")
	if !has {
		return nil
	}
	f, ok := raw.(*ojson.Object)
	if !ok {
		return &Error{"chat.failover must be an object"}
	}
	if v, has := f.Get("enabled"); has {
		if _, isBool := v.(bool); !isBool {
			return &Error{"chat.failover.enabled must be true or false"}
		}
	}
	if v, has := f.Get("accounts"); has {
		list, ok := v.([]any)
		if !ok {
			return &Error{"chat.failover.accounts must be a list of account names"}
		}
		backends := cfg.Obj("backends")
		for _, item := range list {
			name, ok := item.(string)
			if !ok || name == "" {
				return &Error{"chat.failover.accounts must be a list of account names"}
			}
			if !backends.Has(name) {
				return &Error{fmt.Sprintf("chat.failover.accounts: unknown account '%s'", name)}
			}
		}
	}
	return nil
}

// RoutingTiers are the model tiers routing uses, cheapest first.
var RoutingTiers = []string{"cheap", "medium", "strong", "strongest"}

func isTier(s string) bool {
	for _, t := range RoutingTiers {
		if s == t {
			return true
		}
	}
	return false
}

// validateRouting checks the routing block: preflight settings and the
// models each backend (or CLI) uses per tier.
func validateRouting(cfg *ojson.Object) error {
	raw, has := cfg.Get("routing")
	if !has {
		return nil
	}
	r, ok := raw.(*ojson.Object)
	if !ok {
		return &Error{"routing must be an object"}
	}
	if praw, has := r.Get("preflight"); has {
		p, ok := praw.(*ojson.Object)
		if !ok {
			return &Error{"routing.preflight must be an object"}
		}
		if v, has := p.Get("enabled"); has {
			if _, isBool := v.(bool); !isBool {
				return &Error{"routing.preflight.enabled must be true or false"}
			}
		}
		if v, has := p.Get("max_auto_confidence"); has {
			f, ok := ojson.Float(v)
			if _, isBool := v.(bool); !ok || isBool || f < 0 || f > 1 {
				return &Error{"routing.preflight.max_auto_confidence must be a number from 0 to 1"}
			}
		}
		if v, has := p.Get("ambiguous_tier"); has {
			if s, isStr := v.(string); !isStr || (s != "" && !isTier(s)) {
				return &Error{"routing.preflight.ambiguous_tier must be one of " + strings.Join(RoutingTiers, ", ")}
			}
		}
	}
	if v, has := r.Get("max_tier"); has {
		if s, isStr := v.(string); !isStr || (s != "" && !isTier(s)) {
			return &Error{"routing.max_tier must be one of " + strings.Join(RoutingTiers, ", ") + ", or \"\" for no cap"}
		}
	}
	if eraw, has := r.Get("escalation"); has {
		e, ok := eraw.(*ojson.Object)
		if !ok {
			return &Error{"routing.escalation must be an object"}
		}
		if v, has := e.Get("enabled"); has {
			if _, isBool := v.(bool); !isBool {
				return &Error{"routing.escalation.enabled must be true or false"}
			}
		}
		if v, has := e.Get("max_attempts"); has {
			f, ok := ojson.Float(v)
			if _, isBool := v.(bool); !ok || isBool || f < 0 || f != float64(int(f)) || f > 5 {
				return &Error{"routing.escalation.max_attempts must be a whole number from 0 to 5"}
			}
		}
		policies := []string{"stop", "same_model", "same_model_then_escalate", "stronger_model", "strongest_model"}
		for _, key := range []string{"on_verification_failure", "on_security_failure", "on_test_failure"} {
			v, has := e.Get(key)
			if !has {
				continue
			}
			s, isStr := v.(string)
			okP := false
			for _, p := range policies {
				okP = okP || s == p
			}
			if !isStr || !okP {
				return &Error{fmt.Sprintf("routing.escalation.%s must be one of %s", key, strings.Join(policies, ", "))}
			}
		}
	}
	if craw, has := r.Get("classifier"); has {
		c, ok := craw.(*ojson.Object)
		if !ok {
			return &Error{"routing.classifier must be an object"}
		}
		if v, has := c.Get("enabled"); has {
			if _, isBool := v.(bool); !isBool {
				return &Error{"routing.classifier.enabled must be true or false"}
			}
		}
		if v, has := c.Get("backend"); has {
			s, isStr := v.(string)
			if !isStr {
				return &Error{"routing.classifier.backend must be a backend name, or \"\" for the kind's first route step"}
			}
			if s != "" && !cfg.Obj("backends").Has(s) {
				return &Error{fmt.Sprintf("routing.classifier.backend: unknown backend '%s'", s)}
			}
		}
		if v, has := c.Get("model"); has && v != nil {
			if s, isStr := v.(string); !isStr || s == "" {
				return &Error{"routing.classifier.model must be a model name or null"}
			}
		}
		if v, has := c.Get("max_confidence"); has {
			f, ok := ojson.Float(v)
			if _, isBool := v.(bool); !ok || isBool || f < 0 || f > 1 {
				return &Error{"routing.classifier.max_confidence must be a number from 0 to 1"}
			}
		}
		if v, has := c.Get("ttl_seconds"); has {
			f, ok := ojson.Float(v)
			if _, isBool := v.(bool); !ok || isBool || f <= 0 {
				return &Error{"routing.classifier.ttl_seconds must be a positive number"}
			}
		}
	}
	if sraw, has := r.Get("semantic"); has {
		sm, ok := sraw.(*ojson.Object)
		if !ok {
			return &Error{"routing.semantic must be an object"}
		}
		if v, has := sm.Get("enabled"); has {
			if _, isBool := v.(bool); !isBool {
				return &Error{"routing.semantic.enabled must be true or false"}
			}
		}
		if v, has := sm.Get("dataset"); has {
			if _, isStr := v.(string); !isStr {
				return &Error{"routing.semantic.dataset must be a file path, or \"\" for the project's routing-eval.jsonl"}
			}
		}
		for _, key := range []string{"neighbours", "min_neighbours"} {
			if v, has := sm.Get(key); has {
				f, ok := ojson.Float(v)
				if _, isBool := v.(bool); !ok || isBool || f < 1 || f != float64(int(f)) {
					return &Error{fmt.Sprintf("routing.semantic.%s must be a whole number of at least 1", key)}
				}
			}
		}
		for _, key := range []string{"min_similarity", "min_agreement"} {
			if v, has := sm.Get(key); has {
				f, ok := ojson.Float(v)
				if _, isBool := v.(bool); !ok || isBool || f < 0 || f > 1 {
					return &Error{fmt.Sprintf("routing.semantic.%s must be a number from 0 to 1", key)}
				}
			}
		}
	}
	if mraw, has := r.Get("models"); has {
		m, ok := mraw.(*ojson.Object)
		if !ok {
			return &Error{"routing.models must be an object of backend or CLI name to {tier: model}"}
		}
		for _, name := range m.Keys() {
			tiers, ok := m.Val(name).(*ojson.Object)
			if !ok {
				return &Error{fmt.Sprintf("routing.models.%s must be an object of tier to model", name)}
			}
			for _, t := range tiers.Keys() {
				if !isTier(t) {
					return &Error{fmt.Sprintf("routing.models.%s: unknown tier '%s' (use %s)", name, t, strings.Join(RoutingTiers, ", "))}
				}
				if s, isStr := tiers.Val(t).(string); !isStr || s == "" {
					return &Error{fmt.Sprintf("routing.models.%s.%s must be a model name", name, t)}
				}
			}
		}
	}
	return nil
}

// validateKindVerify checks each kind's "verify": true (every suite), false,
// or a list of suite names that exist under verification.suites.
func validateKindVerify(cfg *ojson.Object) error {
	kinds := cfg.Obj("kinds")
	suites := cfg.Obj("verification").Obj("suites")
	for _, name := range kinds.Keys() {
		raw, has := kinds.Obj(name).Get("verify")
		if !has || raw == nil {
			continue
		}
		switch v := raw.(type) {
		case bool:
		case []any:
			for _, s := range v {
				sn, ok := s.(string)
				if !ok {
					return &Error{fmt.Sprintf("kind '%s': verify must list suite names", name)}
				}
				if !suites.Has(sn) {
					return &Error{fmt.Sprintf("kind '%s': verify names unknown suite '%s' (add it under verification.suites)", name, sn)}
				}
			}
		default:
			return &Error{fmt.Sprintf("kind '%s': verify must be true, false or a list of suite names", name)}
		}
	}
	return nil
}

// validateVerification checks the verification block (see package verify):
// optional positive limits, and suites mapping a name to a non-empty list of
// checks, each a non-empty command string or a non-empty list of strings.
func validateVerification(cfg *ojson.Object) error {
	raw, has := cfg.Get("verification")
	if !has {
		return nil
	}
	v, ok := raw.(*ojson.Object)
	if !ok {
		return &Error{"verification must be an object"}
	}
	for _, key := range []string{"ttl_seconds", "output_bytes"} {
		if val, has := v.Get(key); has {
			n, ok := ojson.Int(val)
			if _, isBool := val.(bool); !ok || isBool || n < 0 || (key == "ttl_seconds" && n == 0) {
				return &Error{fmt.Sprintf("verification.%s must be a positive whole number", key)}
			}
		}
	}
	sraw, has := v.Get("suites")
	if !has {
		return nil
	}
	suites, ok := sraw.(*ojson.Object)
	if !ok {
		return &Error{"verification.suites must be an object of suite name to a list of checks"}
	}
	for _, name := range suites.Keys() {
		list, ok := suites.Val(name).([]any)
		if !ok || len(list) == 0 {
			return &Error{fmt.Sprintf("verification suite '%s' must be a non-empty list of checks", name)}
		}
		for _, item := range list {
			switch c := item.(type) {
			case string:
				if strings.TrimSpace(c) == "" {
					return &Error{fmt.Sprintf("verification suite '%s': a check is an empty command", name)}
				}
			case []any:
				if len(c) == 0 {
					return &Error{fmt.Sprintf("verification suite '%s': a check is an empty list", name)}
				}
				for _, arg := range c {
					if _, isStr := arg.(string); !isStr {
						return &Error{fmt.Sprintf("verification suite '%s': a check's arguments must be strings", name)}
					}
				}
			default:
				return &Error{fmt.Sprintf("verification suite '%s': a check must be a command string or a list of arguments", name)}
			}
		}
	}
	return nil
}

func containsPrompt(cmd any) bool {
	switch c := cmd.(type) {
	case []any:
		for _, p := range c {
			if p == "{prompt}" {
				return true
			}
		}
	case string:
		return strings.Contains(c, "{prompt}")
	}
	return false
}
