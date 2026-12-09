package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBlogSearchRankVaultScale measures the in-memory scan against the real vault.
//
// The brief claims a full scan of the published set costs under 5 ms. That claim is load-bearing:
// it is the only reason the substring pass always runs instead of being a fallback that only
// fires when Bleve fails. A claim nobody measures is a claim that quietly stops being true when
// the vault doubles.
//
// The assertion is therefore scaled rather than absolute. This test walks every Markdown file in
// the vault — 324 notes and 3.2 M characters on 2026-12-09, which is 3.5× the published set the
// brief measured — so an absolute 5 ms bound would fail on a corpus the production path never
// scans. A per-megacharacter bound catches the failure that matters: an accidental quadratic, or
// a per-query rebuild of something that should be cached.
//
// The test is skipped unless BLOG_VAULT points at a directory of Markdown notes, so it never
// fails on a machine that does not have this vault.
//
// TestBlogSearchRankVaultScale 用真实仓库测量内存扫描。
//
// 任务书声称全量扫描已发布集耗时低于 5 ms。这个声称是承重的：它是子串扫描每次都跑、
// 而不是「Bleve 坏了才跑」的唯一理由。一个没人测量的声称，会在仓库体量翻倍时悄悄变成假话。
//
// 因此断言是「按规模缩放」而不是绝对值。本测试走遍仓库里每一个 Markdown 文件——
// 2026-12-09 是 324 篇、320 万字，是任务书所测已发布集的 3.5 倍——所以一个绝对的 5 ms 上限
// 会在一份生产路径根本不会扫描的语料上失败。按百万字符设限能抓住真正要紧的失败：
// 意外的平方复杂度，或把本该缓存的东西每次查询重建。
//
// 除非 BLOG_VAULT 指向一个 Markdown 笔记目录，否则本测试被跳过，因此它不会在没有这个仓库的
// 机器上失败。
func TestBlogSearchRankVaultScale(t *testing.T) {
	root := strings.TrimSpace(os.Getenv("BLOG_VAULT"))
	if root == "" {
		t.Skip("set BLOG_VAULT to a Markdown vault to measure the scan")
	}

	var sources []*blogHomeSource
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(path), ".md") {
			return nil
		}
		if strings.Contains(path, string(filepath.Separator)+".obsidian"+string(filepath.Separator)) {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = strings.ReplaceAll(rel, "\\", "/")
		if blogIsSectionNote(rel) {
			return nil
		}
		sources = append(sources, newSearchSource(int64(len(sources)+1), rel, string(raw)))
		return nil
	})
	if len(sources) == 0 {
		t.Skipf("no notes found under %s", root)
	}

	total := 0
	for _, s := range sources {
		total += len([]rune(s.Content))
	}

	queries := []string{"干槽症", "根管治疗", "上颌第一磨牙", "拔牙 并发症", "牙周炎", "种植体周围炎"}
	// One warm-up pass: the first call pays for lazily compiled regexes and for building the
	// per-note cache the next calls reuse.
	//
	// 先跑一遍热身：第一次调用要付惰性编译正则的代价，以及构建后续调用会复用的一份缓存。
	blogSearchRank(queries[0], "", 20, sources, nil)

	// 12 ms per million characters is roughly double the measured cost, which leaves room for a
	// slower machine without leaving room for a regression of the kind this test exists to catch.
	//
	// 每百万字符 12 ms 约为实测代价的两倍，既给更慢的机器留了余量，又不给本测试要抓的那类回归
	// 留余地。
	budgetPerMillion := 12 * time.Millisecond
	budget := time.Duration(total) * budgetPerMillion / 1_000_000
	if budget < 5*time.Millisecond {
		budget = 5 * time.Millisecond
	}

	for _, q := range queries {
		start := time.Now()
		got := blogSearchRank(q, "", 20, sources, nil)
		elapsed := time.Since(start)
		t.Logf("%-14s %3d hits in %v (vault: %d notes, %d chars, budget %v)",
			q, got.Total, elapsed, len(sources), total, budget)
		if elapsed > budget {
			t.Errorf("query %q took %v, budget %v — the scan has regressed", q, elapsed, budget)
		}
		if got.Total == 0 {
			t.Errorf("query %q found nothing in the real vault — recall is broken", q)
		}
	}
}
