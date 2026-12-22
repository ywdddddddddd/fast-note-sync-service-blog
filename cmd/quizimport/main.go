// Package main 是刷题 v2 自定义题库的安全幂等导入工具 cmd/quizimport。
//
// 它存在的理由只有一个：把一份题库文件导入某个学习口令对应的档案，而不需要启动整台服务。
// 三条约束决定了它的形状：
//   - 与服务端完全一致：建表、解析、配额校验、目录节点、题组键前缀全部走 QuizV2Service，
//     工具里没有第二份实现，因此命令行导入与服务端导入的产物逐字节相同；
//   - 幂等：默认用文件 basename 作为幂等键，同一个文件重跑只会报告「已存在」而不会复制出
//     第二个题库；--source-ref 可以把它换成任意稳定的键；
//   - 安全：口令只用于派生 profile id，绝不打印到 stdout 或日志里。
//
// 用法：
//
//	quizimport --passphrase '我的学习口令' --file 口腔内科.json
//	quizimport --passphrase '我的学习口令' --file a.csv --file b.csv --name '口腔综合' --chunk 100
//	quizimport --db storage/database/quiz-user.sqlite3 --profile-id <32位id> --file x.xlsx
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/config"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
)

// stringList collects a flag that may be given more than once, and also accepts a comma-separated
// value, because both spellings are what people type.
//
// stringList 收集一个可以重复给出的参数，同时接受逗号分隔的值，因为两种写法都有人用。
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

func main() {
	var files stringList
	var (
		dbPath     = flag.String("db", config.DefaultQuizUserDBPath, "用户数据库路径（与服务端同一份文件）")
		passphrase = flag.String("passphrase", "", "学习口令（必填，除非给出 --profile-id）；不会被打印")
		profileID  = flag.String("profile-id", "", "直接指定 32 位 profile id，替代 --passphrase")
		name       = flag.String("name", "", "题库名（可选，默认取文件名）")
		chunk      = flag.Int("chunk", 100, "无章节时每 N 题自动分一章；0 表示保留原样")
		sourceRef  = flag.String("source-ref", "", "幂等键（可选，默认取文件 basename）")
		keepLead   = flag.Bool("keep-lead-number", false, "保留题干开头的「1.」「(1)」等原始序号")
	)
	flag.Var(&files, "file", "题库文件路径，可重复或用逗号分隔")
	flag.Usage = usage
	flag.Parse()

	if err := run(*dbPath, *passphrase, *profileID, files, *name, *chunk, *sourceRef, !*keepLead); err != nil {
		fmt.Fprintln(os.Stderr, "导入失败："+err.Error())
		os.Exit(1)
	}
}

// usage prints the one screen a reader needs.
//
// usage 打印读者需要的那一屏说明。
func usage() {
	fmt.Fprintf(os.Stderr, `刷题自定义题库导入工具

用法：
  quizimport --passphrase <学习口令> --file <题库文件> [--file <题库文件> ...] [选项]

选项：
  --db <路径>            用户数据库路径（默认 %s）
  --passphrase <口令>    学习口令；与站点登录用的是同一个口令
  --profile-id <id>      直接指定 profile id，替代 --passphrase
  --file <路径>          题库文件，支持 .q/.df/.json/.jsonl/.csv/.tsv/.xlsx/.txt/.md
                         可重复给出或用逗号分隔
  --name <名称>          题库名（默认取文件名）
  --chunk <N>            无章节的题库每 N 题自动分一章（默认 100，0 表示保留原样）
  --source-ref <键>      幂等键（默认取文件 basename，同一键重跑不会重复入库）
  --keep-lead-number     保留题干开头的「1.」「(1)」等原始序号（默认清理）

示例：
  quizimport --passphrase '我的学习口令' --file 口腔内科.json
  quizimport --passphrase '我的学习口令' --file a.csv,b.csv --name '口腔综合' --chunk 100
`, config.DefaultQuizUserDBPath)
}

// run performs one import session: open the same user database the service uses, derive the
// profile, then import every file in order and report what landed.
//
// run 执行一次导入会话：打开与服务端同一份用户库、派生档案，然后按顺序导入每个文件并汇报结果。
func run(dbPath, passphrase, profileID string, files []string, name string, chunk int,
	sourceRef string, stripLead bool) error {
	if len(files) == 0 {
		return fmt.Errorf("请用 --file 指定至少一个题库文件")
	}
	passphrase = strings.TrimSpace(passphrase)
	profileID = strings.TrimSpace(profileID)
	if passphrase == "" && profileID == "" {
		return fmt.Errorf("请用 --passphrase 或 --profile-id 指定要导入到哪个学习档案")
	}

	cfg := &config.BlogConfig{QuizUserDBPath: strings.TrimSpace(dbPath)}
	svc := service.NewQuizV2Service(cfg, "", nil)
	defer func() { _ = svc.Close() }()
	if profileID == "" {
		profileID = svc.ProfileIDForPassphrase(passphrase)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	quota, err := svc.CustomBankQuota(ctx, profileID)
	if err != nil {
		return fmt.Errorf("读取配额失败：%w", err)
	}
	fmt.Printf("目标档案：%s\n数据库：%s\n当前配额：已用 %d / 上限 %d 题\n\n",
		profileID, cfg.QuizUserDBFile(), quota.Used, quota.Limit)

	for _, path := range files {
		if err := importOne(ctx, svc, profileID, path, name, chunk, sourceRef, stripLead, len(files) > 1); err != nil {
			return fmt.Errorf("%s：%w", path, err)
		}
	}
	final, err := svc.CustomBankQuota(ctx, profileID)
	if err != nil {
		return fmt.Errorf("读取配额失败：%w", err)
	}
	fmt.Printf("完成：已用 %d / 上限 %d 题，剩余 %d 题\n", final.Used, final.Limit, final.Remaining)
	return nil
}

// importOne imports a single file and prints what it produced.
//
// importOne 导入单个文件并打印产物。
func importOne(ctx context.Context, svc *service.QuizV2Service, profileID, path, name string,
	chunk int, sourceRef string, stripLead, multi bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("读取文件失败：%w", err)
	}
	if info.Size() > 64<<20 {
		return fmt.Errorf("文件超过 64MB 上限（%d 字节）", info.Size())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取文件失败：%w", err)
	}
	base := filepath.Base(path)
	// The idempotency key defaults to the file name, and a multi-file run keeps the file name even
	// when an explicit prefix was given: two files must never share one key.
	//
	// 幂等键默认取文件名；多文件运行时即使给了前缀也保留文件名：两个文件绝不能共用一个键。
	ref := strings.TrimSpace(sourceRef)
	switch {
	case ref == "":
		ref = base
	case multi:
		ref = ref + "/" + base
	}

	opts := service.QuizImportParseOpts("", base, name, ref, chunk, stripLead)
	resp, err := svc.ImportCustomBankBytes(ctx, profileID, raw, opts, true)
	if err != nil {
		return err
	}
	fmt.Printf("题库 %s（%s）\n  题数 %d，学科 %s，章节 %s\n  配额：已用 %d / 上限 %d，剩余 %d\n",
		resp.Bank.BankKey, resp.Bank.Name, resp.ImportedCount,
		firstNonEmpty(resp.Bank.SubjectLabel, "-"), firstNonEmpty(resp.Bank.ChapterLabel, "-"),
		resp.Quota.Used, resp.Quota.Limit, resp.Quota.Remaining)
	return nil
}

// firstNonEmpty returns the first non-empty value, so a report never prints an empty label.
//
// firstNonEmpty 返回第一个非空值，使报告永远不会打印空标签。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
