package semantic

import (
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	got := strings.Join(Tokens("Fix parseHTTPHeader in auth_token.go; the tests pass and Done when: 2 files"), ",")
	if got != "fix,parsehttpheader,parse,http,header,auth,token" {
		t.Fatal(got)
	}
}

func TestSimilarAndVote(t *testing.T) {
	ix := Build([]Doc{
		{ID: "auth-1", Kind: "code", Text: "Task: rotate the password hashing in the login handler", Tier: "strong"},
		{ID: "auth-2", Kind: "code", Text: "Task: change password hashing to argon2 for login", Tier: "strong"},
		{ID: "typo", Kind: "code", Text: "Task: fix a typo in the README install section", Tier: "cheap"},
		{ID: "review", Kind: "review", Text: "Task: review password hashing in login", Tier: "medium"},
	})
	ns := ix.Similar("Task: move login password hashing to bcrypt", "code", 5, 0.1)
	if len(ns) != 2 || ns[0].ID[:4] != "auth" || ns[1].ID[:4] != "auth" || ns[0].Similarity < ns[1].Similarity {
		t.Fatalf("%+v", ns)
	}
	if tier, share := Vote(ns); tier != "strong" || share != 1 {
		t.Fatal(tier, share)
	}
	if ns := ix.Similar("Task: completely unrelated words zebra", "code", 5, 0.1); len(ns) != 0 {
		t.Fatalf("%+v", ns)
	}
	if ns := ix.Similar("Task: login password hashing", "", 1, 0); len(ns) != 1 {
		t.Fatalf("%+v", ns)
	}
	if tier, _ := Vote([]Neighbour{{ID: "x", Similarity: 0.5}}); tier != "" {
		t.Fatal(tier)
	}
	mixed := []Neighbour{{Tier: "cheap", Similarity: 0.4}, {Tier: "strong", Similarity: 0.5}, {Tier: "cheap", Similarity: 0.3}}
	if tier, share := Vote(mixed); tier != "cheap" || share != 0.583 {
		t.Fatal(tier, share)
	}
}
