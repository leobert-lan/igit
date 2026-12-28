package search

import (
	"testing"

	"github.com/leobert-lan/igit/internal/state"
)

func sampleRepos() []*state.Repo {
	return []*state.Repo{
		{
			ID:          "d:/work/payment-gateway",
			Path:        `D:\work\payment-gateway`,
			Name:        "payment-gateway",
			Branch:      "main",
			PrimaryURL:  "https://alice@gitlab.corp.com/fin/payment-gateway.git",
			Remotes:     map[string]string{"origin": "https://alice@gitlab.corp.com/fin/payment-gateway.git", "mirror": "https://github.com/alice/pay.git"},
			Commit:      "a91f3c2000",
			Author:      "alice",
			Subject:     "feat: 支付回调幂等校验",
			Dirty:       true,
			Ahead:       2,
			HasUpstream: true,
			Group:       "核心业务",
			Tags:        []string{"go", "支付"},
			Note:        "待联调渠道超时",
		},
		{
			ID:          "d:/work/order-sync",
			Path:        `D:\work\order-sync`,
			Name:        "order-sync",
			Branch:      "feat/pay-v2",
			PrimaryURL:  "https://gitlab.corp.com/fin/order-sync.git",
			Remotes:     map[string]string{"origin": "https://gitlab.corp.com/fin/order-sync.git"},
			Commit:      "f21c84a111",
			Author:      "wang",
			Subject:     "fix: 重试队列积压",
			Dirty:       false,
			Ahead:       0,
			HasUpstream: true,
			Group:       "",
			Tags:        []string{"go"},
			Note:        "",
		},
		{
			ID:          "e:/backup/payment-gateway-old",
			Path:        `E:\backup\payment-gateway-old`,
			Name:        "payment-gateway-old",
			Branch:      "main",
			PrimaryURL:  "https://gitlab.corp.com/fin/payment-gateway",
			Remotes:     map[string]string{"origin": "https://gitlab.corp.com/fin/payment-gateway"},
			Commit:      "1102aa0",
			Author:      "chen",
			Subject:     "init",
			Dirty:       false,
			HasUpstream: false,
			Group:       "归档",
			Tags:        []string{"待清理"},
		},
		{
			ID:          "d:/tmp/local-proto",
			Path:        `D:\tmp\local-proto`,
			Name:        "local-proto",
			Branch:      "master",
			Commit:      "77aa001",
			Author:      "alice",
			Subject:     "wip parser",
			Dirty:       true,
			HasUpstream: false,
		},
	}
}

func TestExecuteCrossFieldAndHighlights(t *testing.T) {
	repos := sampleRepos()

	hits, err := Execute(repos, "gitlab 回调", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 1 || hits[0].Repo.Name != "payment-gateway" {
		t.Fatalf("expected 1 hit payment-gateway, got %d", len(hits))
	}
	if len(hits[0].Matches) < 2 {
		t.Fatalf("expected match evidence for both clauses, got %+v", hits[0].Matches)
	}
	// Verify rune-accurate Chinese highlight reconstruction
	for _, fm := range hits[0].Matches {
		if fm.Before+fm.Matched+fm.After != fm.Text {
			t.Fatalf("highlight pieces do not reconstruct text: %+v", fm)
		}
	}
}

func TestExecuteFieldPrefixesNegationAndPredicates(t *testing.T) {
	repos := sampleRepos()

	// Field prefix + negation
	hits, err := Execute(repos, "remote:gitlab.corp.com -group:归档", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 hits, got %d", len(hits))
	}

	// is:ungrouped
	hits, err = Execute(repos, "is:ungrouped", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 ungrouped repos, got %d", len(hits))
	}

	// is:dupe should match payment-gateway and payment-gateway-old even with different user/suffix
	hits, err = Execute(repos, "is:dupe", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 dupe repos, got %d", len(hits))
	}

	// is:no-remote
	hits, err = Execute(repos, "is:no-remote", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 1 || hits[0].Repo.Name != "local-proto" {
		t.Fatalf("expected local-proto, got %+v", hits)
	}
}

func TestExecuteRegexAndInvertAndFields(t *testing.T) {
	repos := sampleRepos()

	// Inline /regex/
	hits, err := Execute(repos, "/order|proto/", Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 regex hits, got %d", len(hits))
	}

	// Force regex -E with invalid regex should error
	if _, err := Execute(repos, "[unclosed", Options{Regex: true}); err == nil {
		t.Fatalf("expected error on invalid regex")
	}

	// Invert -v
	hits, err = Execute(repos, "is:dirty", Options{Invert: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 clean repos via invert, got %d", len(hits))
	}

	// Restricted --field=note
	hits, err = Execute(repos, "超时", Options{Fields: []string{"note"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 1 || hits[0].Repo.Name != "payment-gateway" {
		t.Fatalf("expected payment-gateway via note field, got %+v", hits)
	}
	hits, err = Execute(repos, "gitlab", Options{Fields: []string{"note"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("expected 0 hits when searching 'gitlab' only in note, got %d", len(hits))
	}
}
