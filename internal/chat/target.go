package chat

import (
	"errors"
	"fmt"

	"openrouting/internal/accounts"
	"openrouting/internal/ojson"
	"openrouting/internal/runner"
)

func SupportsChat(cli *accounts.CLI) bool {
	return cli != nil && (cli.Name == "claude" || cli.Name == "codex")
}

// FailoverAccounts is chat.failover's account order for a chat of account:
// the accounts listed there that support chats, except account itself.
// It is nil when chat.failover.enabled is false.
func FailoverAccounts(cfg *ojson.Object, account string) []string {
	f := cfg.Obj("chat").Obj("failover")
	if !ojson.Truthy(f.Val("enabled")) {
		return nil
	}
	all := accounts.List(cfg)
	var names []string
	for _, v := range f.List("accounts") {
		name, _ := v.(string)
		if a, ok := accounts.Find(all, name); ok && name != account && SupportsChat(a.CLI) {
			names = append(names, name)
		}
	}
	return names
}

func ResolveTarget(cfg *ojson.Object, account string) (Target, error) {
	a, ok := accounts.Find(accounts.List(cfg), account)
	if !ok {
		return Target{}, fmt.Errorf("unknown chat account %q", account)
	}
	if !SupportsChat(a.CLI) {
		return Target{}, errors.New("chats support Claude Code and Codex accounts only")
	}
	home := a.Dir
	if home == "" {
		home = a.CLI.DefaultDir
	}
	target := Target{CLI: a.CLI.Name, Bin: a.CLI.Exe, Home: runner.ExpandHome(home)}
	for _, p := range cfg.Obj("backends").Obj(a.Name).List("limit_patterns") {
		if s, ok := p.(string); ok {
			target.LimitPatterns = append(target.LimitPatterns, s)
		}
	}
	env := cfg.Obj("backends").Obj(a.Name).Obj("env")
	for _, key := range env.Keys() {
		target.Env = append(target.Env, key+"="+runner.ExpandHome(ojson.Str(env.Val(key))))
	}
	return target, nil
}
