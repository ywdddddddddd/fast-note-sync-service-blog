package dto

// This file is the frozen wire contract of the quiz v2 feature. Worker 3 (routers) and
// Worker 4 (front-end bridge) depend on these exact type names and JSON field names; renaming
// anything here breaks them silently, because JSON tags are the only contract the browser sees.
//
// 本文件是刷题 v2 的冻结传输契约。Worker 3（路由）与 Worker 4（前端桥接）依赖这里确切的
// 类型名与 JSON 字段名；改动任何一处都会静默破坏它们——浏览器只认 JSON tag。

// QuizBankSummaryDTO is one question bank as the bank picker shows it.
//
// QuizBankSummaryDTO 是题库选择器里的一行。
type QuizBankSummaryDTO struct {
	BankKey       string `json:"bankKey"`
	Name          string `json:"name"`
	SubjectLabel  string `json:"subjectLabel"`
	ChapterLabel  string `json:"chapterLabel"`
	QuestionCount int    `json:"questionCount"`
	DoneCount     int    `json:"doneCount"`
	CorrectCount  int    `json:"correctCount"`
	WrongCount    int    `json:"wrongCount"`

	// IsCustom marks a bank the reader imported themselves, so the picker can offer rename and
	// delete only for those. SourceType / SourceRef record where it came from (file, text,
	// fojiao) and the original file name or 佛脚 code, which is what a re-import dialog shows.
	//
	// IsCustom 标记读者自己导入的题库，选择器因此只对这类题库提供重命名与删除；
	// SourceType / SourceRef 记录来源（file、text、fojiao）与原始文件名或佛脚码，供再次导入时展示。
	IsCustom   bool   `json:"isCustom,omitempty"`
	SourceType string `json:"sourceType,omitempty"`
	SourceRef  string `json:"sourceRef,omitempty"`
}

// QuizNodeDTO is one node of a bank's chapter tree. Children is nested rather than flat so the
// browser can render the tree without rebuilding it.
//
// QuizNodeDTO 是题库章节目录树的一个节点。Children 直接嵌套而不是平铺，
// 浏览器因此无需自己重建树。
type QuizNodeDTO struct {
	NodeID        string             `json:"nodeId"`
	BankKey       string             `json:"bankKey"`
	ParentID      string             `json:"parentId"`
	Title         string             `json:"title"`
	IdentityID    string             `json:"identityId"`
	Level         int                `json:"level"`
	SortOrder     int                `json:"sortOrder"`
	QuestionCount int                `json:"questionCount"`
	DoneCount     int                `json:"doneCount"`
	CorrectCount  int                `json:"correctCount"`
	WrongCount    int                `json:"wrongCount"`
	TypeBreakdown []QuizTypeCountDTO `json:"typeBreakdown,omitempty"`
	Children      []QuizNodeDTO      `json:"children,omitempty"`
}

// QuizTreeDTO is one bank plus its chapter tree.
//
// QuizTreeDTO 是一个题库及其章节目录树。
type QuizTreeDTO struct {
	Bank  QuizBankSummaryDTO `json:"bank"`
	Nodes []QuizNodeDTO      `json:"nodes"`
}

// QuizOptionDTO is one answer option. Key is the letter the answer field refers to.
//
// QuizOptionDTO 是一个选项。Key 是答案字段引用的字母。
type QuizOptionDTO struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// QuizGroupDTO is a shared-stem group: A3/A4 style case clusters and B1 style shared-option
// sets. Questions in one group are shown together, so the stem is carried once here.
//
// QuizGroupDTO 是共用题干的题组：A3/A4 类型的病例串题与 B1 类型的共用选项题。
// 同组题目一起展示，因此题干在这里只携带一份。
type QuizGroupDTO struct {
	GroupKey      string          `json:"groupKey"`
	GroupType     string          `json:"groupType"`
	SharedStem    string          `json:"sharedStem"`
	SharedOptions []QuizOptionDTO `json:"sharedOptions"`
	TotalInGroup  int             `json:"totalInGroup"`
}

// QuizUserStateDTO is one profile's state for one question.
//
// Status: 0 未做, 1 已掌握/做对, 2 模糊/Hard, 3 错题/不会.
//
// QuizUserStateDTO 是一个档案在一道题上的状态。
//
// Status：0 未做，1 已掌握/做对，2 模糊/Hard，3 错题/不会。
type QuizUserStateDTO struct {
	QID               string `json:"qid"`
	Status            int    `json:"status"`
	LastChoice        string `json:"lastChoice"`
	LastCorrect       bool   `json:"lastCorrect"`
	AttemptCount      int    `json:"attemptCount"`
	WrongCount        int    `json:"wrongCount"`
	StreakCorrect     int    `json:"streakCorrect"`
	DontKnowCount     int    `json:"dontKnowCount"`
	PartialCount      int    `json:"partialCount"`
	GuessedCount      int    `json:"guessedCount"`
	DirectMasterCount int    `json:"directMasterCount"`
	IsWrongBook       bool   `json:"isWrongBook"`
	IsFavorite        bool   `json:"isFavorite"`
	NoteText          string `json:"noteText"`
	UpdatedAt         int64  `json:"updatedAt"`

	// BestStreak is the longest run of consecutive correct answers this question ever had;
	// LastStreakDay is the study day (YYYY-MM-DD) that run was last extended on, so a new day
	// starts a fresh run instead of carrying yesterday's streak into today.
	//
	// BestStreak 是这道题历史上最长的连续答对次数；LastStreakDay 是这条连续记录最后一次被延长的
	// 学习日（YYYY-MM-DD），因此新的一天从头计数，而不是把昨天的连对带进今天。
	BestStreak    int    `json:"bestStreak"`
	LastStreakDay string `json:"lastStreakDay,omitempty"`

	// GraduatedReason records why the question left the review rotation ("mastered" after the
	// configured streak, "easy" after a manual easy grade, …). Empty means still in rotation.
	//
	// GraduatedReason 记录这道题为何退出复习轮转（连续答对达标后的 "mastered"、手动判易后的
	// "easy" 等）。为空表示仍在轮转中。
	GraduatedReason string `json:"graduatedReason,omitempty"`

	// CleanStreak counts consecutive reviews answered correctly without a single lapse, and
	// LastCleanAt is when that run was last extended. Together they drive the "clean run" badge
	// and the automatic graduation rule.
	//
	// CleanStreak 统计连续多少次复习全对、中途未失误；LastCleanAt 是这条记录最后一次被延长的时间。
	// 两者共同驱动「全对连击」徽标与自动毕业规则。
	CleanStreak int   `json:"cleanStreak"`
	LastCleanAt int64 `json:"lastCleanAt"`

	// FirstWrongAt / FirstWrongGrade are the M11 trajectory header: the first time this question was
	// answered at or below "partial", and the grade it got then. They are written once and never
	// overwritten, which is what makes them a fixed starting point instead of a moving average.
	//
	// FlashbackCount is the lifetime number of same-sitting re-flashes. It is deliberately separate
	// from a card's day_reps: that one is today's budget, this one is the total.
	//
	// FirstWrongAt / FirstWrongGrade 是 M11 轨迹的头部：这道题第一次被答到「部分会」及以下的时间，
	// 以及当时的档位。它们只写一次、后续不覆盖，这正是它们能作为固定起点而不是滑动均值的原因。
	//
	// FlashbackCount 是终身回闪次数。它刻意与卡片的 day_reps 分开：那个是今天的额度，这个是总数。
	FirstWrongAt    int64 `json:"firstWrongAt,omitempty"`
	FirstWrongGrade int   `json:"firstWrongGrade,omitempty"`
	FlashbackCount  int   `json:"flashbackCount,omitempty"`

	// MisclickCount is the lifetime number of answers the reader retracted as a mis-tap
	// ("I clicked the wrong row / misread the stem"). It is separate from every other counter
	// because a retracted answer is not a wrong answer: it never happened, and the counters it
	// had already moved are rolled back by UndoWrongAttempt.
	//
	// MisclickCount 是读者以「点错 / 看错」撤回的作答次数（终身）。它刻意与其它计数分开：
	// 被撤回的作答不是错答——它没有发生过，而它已经推动过的计数由 UndoWrongAttempt 回滚。
	MisclickCount int `json:"misclickCount,omitempty"`

	// IsDup is the three-state duplicate marker: 0 normal, 1 manually marked duplicate,
	// -1 experimental dedup whitelist (never skipped by the similarity filter).
	//
	// IsDup 是三态重复标记：0 正常、1 手动标重复、-1 实验去重白名单（永不被相似度过滤跳过）。
	IsDup int    `json:"isDup,omitempty"`
	DupOf string `json:"dupOf,omitempty"`
}

// QuizSRSCardDTO is one profile's memory card. NextLabel is a human sentence ("明天复习")
// computed server-side so every client shows the same wording.
//
// QuizSRSCardDTO 是一个档案的记忆卡片。NextLabel 是服务端算好的人话（"明天复习"），
// 使每个客户端显示同样的措辞。
type QuizSRSCardDTO struct {
	QID          string  `json:"qid"`
	State        int     `json:"state"`
	Stability    float64 `json:"stability"`
	Difficulty   float64 `json:"difficulty"`
	Reps         int     `json:"reps"`
	Lapses       int     `json:"lapses"`
	DueAt        int64   `json:"dueAt"`
	LastReviewAt int64   `json:"lastReviewAt"`
	NextLabel    string  `json:"nextLabel"`

	// Grade is the last FSRS rating (1 again … 4 easy). DayReps, DayRecovered, DayFailed and
	// DayYmd are the per-study-day counters the daily cap and the "recovered today" rule read;
	// DayYmd is the day those counters belong to, so a stale day is reset rather than added to.
	//
	// Grade 是最近一次 FSRS 评分（1 again … 4 easy）。DayReps、DayRecovered、DayFailed 与
	// DayYmd 是每日上限与「今日已找回」规则所读的按学习日计数；DayYmd 是这些计数所属的日子，
	// 因此过期的一天会被重置而不是累加。
	Grade        int    `json:"grade,omitempty"`
	DayReps      int    `json:"dayReps,omitempty"`
	DayRecovered int    `json:"dayRecovered,omitempty"`
	DayYmd       string `json:"dayYmd,omitempty"`
	DayFailed    int    `json:"dayFailed,omitempty"`
	// DayStreak is how many correct answers this card has in a row inside the current study day
	// (#7), DayDDrop how much difficulty the day has been credited with removing, FlashbackSeq
	// the sequence number of the last accepted flashback, and WrongClearedYmd the study day the
	// wrong book was cleared on (#12).
	//
	// DayStreak 是这张卡在当前学习日内连续答对的次数（#7），DayDDrop 是这一天被记为降低了多少难度，
	// FlashbackSeq 是最后一次被接受的回闪序号，WrongClearedYmd 是错题本被清除的学习日（#12）。
	DayStreak       int     `json:"dayStreak,omitempty"`
	DayDDrop        float64 `json:"dayDDrop,omitempty"`
	FlashbackSeq    int     `json:"flashbackSeq,omitempty"`
	WrongClearedYmd string  `json:"wrongClearedYmd,omitempty"`

	// LastInterval is the previous interval in days, kept so an interval can be compared with
	// the one before it. OverdueDays is how late this review was when it happened.
	//
	// LastInterval 是上一次的间隔天数，保留它以便与更早的间隔对比；OverdueDays 是这次复习发生时
	// 已经逾期了多久。
	LastInterval int `json:"lastInterval,omitempty"`
	OverdueDays  int `json:"overdueDays,omitempty"`

	// FuzzPct is the random jitter applied to the interval (a fraction of it), LastR the
	// retrievability the scheduler predicted at review time and LastH the resulting hazard.
	// They are exposed for the explain panel, not for scheduling decisions on the client.
	//
	// FuzzPct 是施加在间隔上的随机抖动（占间隔的比例），LastR 是调度器在复习时预测的可提取度，
	// LastH 是对应的风险值。它们只为可解释面板而暴露，客户端不得据此做调度决策。
	FuzzPct float64 `json:"fuzzPct,omitempty"`
	LastR   float64 `json:"lastR,omitempty"`
	LastH   float64 `json:"lastH,omitempty"`

	// AlgoVer is the algorithm version that produced this card's schedule (2 = FSRS-5, 1 = the
	// v1 rollback), so a card written by one scheduler is never silently re-read by another.
	//
	// AlgoVer 是产出这张卡调度结果的算法版本（2 = FSRS-5，1 = v1 回滚），因此由某个调度器写入的
	// 卡片不会被另一个调度器静默误读。
	AlgoVer int `json:"algoVer,omitempty"`

	// GraduatedReason mirrors the question state's reason, so the card list can show why a card
	// stopped being scheduled without loading the state row.
	//
	// GraduatedReason 与题目状态的同名字段一致，使卡片列表无需加载状态行就能显示这张卡为何
	// 不再被调度。
	GraduatedReason string `json:"graduatedReason,omitempty"`

	// Explain holds the human-readable scheduling factors of the last review, newest first. The
	// workbench shows them behind a click, so the reader can see why the next date moved.
	//
	// Explain 保存最近一次复习的可读调度因子（新的在前）。工作台把它们放在点击展开之后，
	// 读者因此能看到下次日期为何移动。
	Explain []string `json:"explain,omitempty"`

	// UnmasteredToPending reports that "取消掌握" did not merely undo a graduation: it rolled the
	// card all the way back to the state before a subjective self-rating, so the question is
	// pending that self-rating again. It is only ever true for a subjective question whose own
	// Good/Easy answer was the last thing that happened to it; an objective question that was
	// answered right and then marked mastered keeps its answer and only loses the graduation.
	//
	// UnmasteredToPending 表示「取消掌握」不只是撤销毕业：它把卡片一路回退到主观自评之前，
	// 因此这道题重新回到「待自评」。它只对「最后一次发生的事就是它自己的 Good/Easy 自评」的
	// 主观题为真；一道答对后又被标为掌握了的客观题会保住它的作答，只丢掉毕业状态。
	UnmasteredToPending bool `json:"unmasteredToPending,omitempty"`
}

// QuizQuestionDTO is one question as the browser receives it.
//
// Answer travels with the question because the practice UI reveals it after judging; the
// server never trusts a client-side verdict, it re-judges every submission itself.
//
// QuizQuestionDTO 是浏览器收到的一道题。
//
// Answer 随题目一起下发，因为练习界面在判分后要展示答案；服务端从不相信客户端的判定，
// 每次提交都由自己重判。
type QuizQuestionDTO struct {
	QID            string `json:"qid"`
	RawID          string `json:"rawId"`
	BankKey        string `json:"bankKey"`
	SubjectID      string `json:"subjectId"`
	SubjectName    string `json:"subjectName"`
	ChapterID      string `json:"chapterId"`
	ChapterName    string `json:"chapterName"`
	TypeStr        string `json:"typeStr"`
	GroupKey       string `json:"groupKey"`
	Stem           string `json:"stem"`
	Answer         string `json:"answer"`
	Explanation    string `json:"explanation"`
	RestoreText    string `json:"restoreText"`
	OutlineText    string `json:"outlineText"`
	ExamYear       string `json:"examYear"`
	SchoolName     string `json:"schoolName"`
	SortOrder      int    `json:"sortOrder"`
	QMode          int    `json:"qMode"`
	GroupSeq       int    `json:"groupSeq"`
	Difficulty     int    `json:"difficulty"`
	DupSchoolCount int    `json:"dupSchoolCount"`
	// Options and DupSchools are always arrays, never null: the browser reads .length on them
	// without a guard, and a missing field would break a question that simply has no options.
	//
	// Options 与 DupSchools 永远是数组、绝不是 null：浏览器不加判断就读取它们的 .length，
	// 而一个本来就没有选项的题目不该因为字段缺失而崩掉。
	Options    []QuizOptionDTO   `json:"options"`
	DupSchools []string          `json:"dupSchools"`
	Group      *QuizGroupDTO     `json:"group,omitempty"`
	UserState  *QuizUserStateDTO `json:"userState,omitempty"`
	SRS        *QuizSRSCardDTO   `json:"srs,omitempty"`

	// HasAIExplain reports whether a shared AI explanation already exists for this question, so
	// the workbench can show the entry without asking for it first. The explanation itself is
	// fetched from /questions/ai-explain.
	//
	// HasAIExplain 表示这道题已有共享的 AI 讲解，工作台因此无需先请求即可展示入口；
	// 讲解正文由 /questions/ai-explain 获取。
	HasAIExplain bool `json:"hasAiExplain,omitempty"`

	// IsDup mirrors the user's duplicate marker; SimDupOf / SimDupScore describe an
	// experimental similar-stem skip (the question that was matched and the similarity score).
	//
	// IsDup 镜像读者的重复标记；SimDupOf / SimDupScore 描述实验性相似题干去重命中（命中的原题与相似度）。
	IsDup       int     `json:"isDup,omitempty"`
	SimDupOf    string  `json:"simDupOf,omitempty"`
	SimDupScore float64 `json:"simDupScore,omitempty"`
}

// QuizUserPrefs is the per-profile UI preference blob. It is stored as JSON so adding a
// preference never needs a migration.
//
// QuizUserPrefs 是按档案隔离的界面偏好。以 JSON 存储，因此新增偏好无需迁移。
type QuizUserPrefs struct {
	AutoNext       bool              `json:"autoNext"`
	ShuffleOptions bool              `json:"shuffleOptions"`
	FontSize       string            `json:"fontSize"`
	ReciteDefault  bool              `json:"reciteDefault"`
	ActivePlanID   string            `json:"activePlanId"`
	ThemeHint      string            `json:"themeHint"`
	RandomConfig   *QuizRandomConfig `json:"randomConfig,omitempty"`

	// Nickname is the public display name on the leaderboard. It is optional: without one the
	// board shows the masked passphrase instead.
	//
	// Nickname 是排行榜上的公开昵称。可选：没有昵称时榜单展示脱敏口令。
	Nickname string `json:"nickname,omitempty"`

	// RefreshHour is the local study-day rollover hour (0..6, nil means 02:00).
	// MasterStreakAfterWrong is how many consecutive correct answers after a mistake trigger
	// automatic graduation (2..10, 0 means default 5).
	//
	// RefreshHour 是本地学习日刷新小时（0..6，nil 表示 02:00）。
	// MasterStreakAfterWrong 是做错后连续答对多少次自动毕业不再推送（2..10，0 表示默认 5）。
	RefreshHour            *int `json:"refreshHour,omitempty"`
	MasterStreakAfterWrong int  `json:"masterStreakAfterWrong,omitempty"`

	// PrefsVersion lets the server migrate the blob when a preference changes meaning. It is
	// written by the server, not by the browser.
	//
	// PrefsVersion 使服务端在某个偏好语义变化时能迁移这份 JSON；它由服务端写入，浏览器不写。
	PrefsVersion int `json:"prefsVersion,omitempty"`

	// RTarget is the desired retention the FSRS-5 scheduler aims at (0.80..0.95, default 0.90).
	// A higher target means shorter intervals and more reviews.
	//
	// RTarget 是 FSRS-5 调度器瞄准的目标可提取度（0.80..0.95，默认 0.90）。目标越高，间隔越短、
	// 复习次数越多。
	RTarget float64 `json:"rTarget,omitempty"`

	// FuzzEnabled and ShuffleFlashback are pointers so "unset" reads as on: the default is the
	// behaviour most readers want, and an omitted key must not silently turn it off.
	// FuzzEnabled adds random jitter to intervals; ShuffleFlashback interleaves old questions
	// into the queue.
	//
	// FuzzEnabled 与 ShuffleFlashback 用指针，使「未设置」读作开启：默认值才是多数读者想要的行为，
	// 省略该键不该静默关掉它。FuzzEnabled 给间隔加随机抖动；ShuffleFlashback 把旧题穿插进队列。
	FuzzEnabled      *bool `json:"fuzzEnabled,omitempty"`
	ShuffleFlashback *bool `json:"shuffleFlashback,omitempty"`

	// Timezone is the IANA zone that decides where a study day starts and ends (default
	// "Asia/Shanghai"). It is a name, not an offset, so daylight saving is handled by the tzdb.
	//
	// Timezone 是决定学习日起止的 IANA 时区名（默认 "Asia/Shanghai"）。它是名字而不是偏移量，
	// 夏令时因此交给时区数据库处理。
	Timezone string `json:"timezone,omitempty"`

	// AutoNextDelayMs is the delay in milliseconds before auto-advancing after a correct answer
	// (0 means unset, frontend defaults to 600ms; non-zero values are clamped to 200..5000).
	// AutoExpandExplain controls whether the explanation panel expands automatically after
	// answering (nil means unset, which reads as true so legacy profiles keep auto-expanding).
	//
	// AutoNextDelayMs 是答对后自动跳题的延迟毫秒数（0 表示未设，前端按默认 600ms 处理；
	// 非 0 时服务端归一化夹到 200..5000）。
	// AutoExpandExplain 控制作答后是否自动展开解析（nil 表示未设，即默认 true 自动展开；
	// 使用指针确保旧账号无需迁移也能读作自动展开）。
	AutoNextDelayMs   int   `json:"autoNextDelayMs,omitempty"`
	AutoExpandExplain *bool `json:"autoExpandExplain,omitempty"`

	// AutoScrollToExplain scrolls to the answer position once the explanation panel has
	// auto-expanded. nil reads as true, matching the auto-expand default.
	//
	// AutoScrollToExplain 表示解析面板自动展开后是否自动滑动到答案位置。nil 读作 true，
	// 与自动展开的默认行为保持一致。
	AutoScrollToExplain *bool `json:"autoScrollToExplain,omitempty"`

	// QuickSlashEnabled enables the quick-slash graduation rule (first-try correct objective
	// question answered in 1.5..5s). ExtraGroupSize is the extra-group size (5/10/15/20, default
	// 10). ExpSimDedupEnabled / ExpSimDedupThreshold control the experimental similar-stem dedup
	// (threshold default 0.85, clamped 0.70..0.98).
	//
	// QuickSlashEnabled 开启快斩毕业规则（首次作答且在 1.5..5 秒内答对的客观题）；ExtraGroupSize 是
	// 加餐组大小（5/10/15/20，默认 10）；ExpSimDedupEnabled / ExpSimDedupThreshold 控制实验性相似题干
	// 去重（阈值默认 0.85，夹取 0.70..0.98）。
	QuickSlashEnabled    *bool   `json:"quickSlashEnabled,omitempty"`
	ExtraGroupSize       int     `json:"extraGroupSize,omitempty"`
	ExpSimDedupEnabled   *bool   `json:"expSimDedupEnabled,omitempty"`
	ExpSimDedupThreshold float64 `json:"expSimDedupThreshold,omitempty"`
}

// QuizRandomConfig is the cloud-remembered scope and sampling settings for quick random drills.
//
// QuizRandomConfig 是快速随机刷题的范围与抽题配置（可随偏好云端记忆）。
type QuizRandomConfig struct {
	Scope        QuizPlanScope `json:"scope"`
	QModes       []int         `json:"qModes"`
	Count        int           `json:"count"`        // 默认 20，夹取 5..100
	PreferUndone bool          `json:"preferUndone"` // 默认 true，优先抽未做题，不够再用已做题补足
}

// QuizRandomResp is one batch of randomly sampled questions plus the total pool size.
//
// QuizRandomResp 是一批随机抽题结果及其范围总题数。
type QuizRandomResp struct {
	TotalInScope int               `json:"totalInScope"`
	Count        int               `json:"count"`
	Questions    []QuizQuestionDTO `json:"questions"`
}

// QuizPlanScope is the question selection of a plan. The three lists are a union: picking a
// subject covers all of its chapters, picking a chapter narrows to that chapter.
//
// QuizPlanScope 是一个计划的选题范围。三个列表取并集：选中某学科即覆盖其下全部章节，
// 选中某章节则精确到该章节。
type QuizPlanScope struct {
	Banks    []string `json:"banks"`
	Subjects []string `json:"subjects"`
	Chapters []string `json:"chapters"`
}

// QuizPlanQuotaSnapshotDTO is the quota pair an M10 back-pressure adjustment replaced, kept so
// one click can put the reader's own numbers back.
//
// QuizPlanQuotaSnapshotDTO 是 M10 反压调整所替换的配额对，保留它是为了一键把读者自己的数字放回去。
type QuizPlanQuotaSnapshotDTO struct {
	DailyNew    int   `json:"dailyNew"`
	DailyReview int   `json:"dailyReview"`
	SavedAt     int64 `json:"savedAt"`
}

// QuizPlanDTO is one study plan plus its live progress.
//
// QuizPlanDTO 是一个学习计划及其实时进度。
type QuizPlanDTO struct {
	PlanID                   string        `json:"planId"`
	Name                     string        `json:"name"`
	Scope                    QuizPlanScope `json:"scope"`
	QModes                   []int         `json:"qModes"`
	TypeStrs                 []string      `json:"typeStrs"`
	DailyNew                 int           `json:"dailyNew"`
	DailyReview              int           `json:"dailyReview"`
	SkipTomorrowOnFirstRight bool          `json:"skipTomorrowOnFirstRight"`
	IsActive                 bool          `json:"isActive"`
	TotalInScope             int           `json:"totalInScope"`
	LearnedCount             int           `json:"learnedCount"`
	DueCount                 int           `json:"dueCount"`
	TodayNewDone             int           `json:"todayNewDone"`
	TodayReviewDone          int           `json:"todayReviewDone"`
	TodayCorrect             int           `json:"todayCorrect"`
	TodayWrong               int           `json:"todayWrong"`
	// TodayRemNew and TodayRemReview are the two numbers a flashcard-style home screen puts on
	// its two buttons. Both are already capped by what the scope can still offer, so the browser
	// never has to reason about "quota minus done" versus "how many questions are left".
	//
	// TodayRemNew 与 TodayRemReview 是背单词式主页两个按钮上的数字。两者都已被范围里真正还能
	// 提供的题数封顶，因此浏览器不必自己去权衡「配额减已完成」与「还剩多少题」。
	TodayRemNew    int   `json:"todayRemNew"`
	TodayRemReview int   `json:"todayRemReview"`
	CreatedAt      int64 `json:"createdAt"`
	UpdatedAt      int64 `json:"updatedAt"`

	// ScheduleMode (balanced|custom), BatchSize (5..100), ReviewInterleave (grouped|full_mix),
	// SubjectOrder, DeadlineAt and PrevQuota are the M9/A3/A5 scheduling settings. They are plain
	// stored preferences: a plan written by an older client reads back the defaults
	// (balanced / 10 / grouped / [] / 0 / {}), so no migration of the JSON body is needed.
	//
	// ScheduleMode（balanced|custom）、BatchSize（5..100）、ReviewInterleave（grouped|full_mix）、
	// SubjectOrder、DeadlineAt 与 PrevQuota 是 M9/A3/A5 的调度设置。它们只是被存下来的偏好：
	// 旧客户端写的计划读回默认值（balanced / 10 / grouped / [] / 0 / {}），因此无需迁移 JSON 体。
	ScheduleMode     string                    `json:"scheduleMode"`
	BatchSize        int                       `json:"batchSize"`
	ReviewInterleave string                    `json:"reviewInterleave"`
	SubjectOrder     []string                  `json:"subjectOrder"`
	DeadlineAt       int64                     `json:"deadlineAt"`
	PrevQuota        *QuizPlanQuotaSnapshotDTO `json:"prevQuota,omitempty"`

	// TotalDueInScope is every card due in the scope, before DailyReview truncates the queue;
	// OverflowDueCount is what is left over for tomorrow, i.e. max(0, TotalDueInScope - remReview).
	// The pair is what lets the home screen say "还有 37 张顺延到明天" instead of hiding the backlog.
	//
	// TotalDueInScope 是范围内全部到期卡片，未经过 DailyReview 截断；OverflowDueCount 是顺延到
	// 明天的数量，即 max(0, TotalDueInScope - remReview)。这一对数字让首页能说「还有 37 张顺延到
	// 明天」，而不是把积压藏起来。
	TotalDueInScope  int `json:"totalDueInScope"`
	OverflowDueCount int `json:"overflowDueCount"`

	// QuotaMode (fixed|deadline|unlimited), BatchTarget, UnlimitedBatchSeq, DrawMode,
	// StartPoints, the weekly-smart set and BackpressureDismissedAt are the #8/#9/#10/#13/#14
	// controls. Every one of them reads back the value an older plan already meant, so a plan
	// written before this round keeps behaving exactly as it did.
	//
	// QuotaMode（fixed|deadline|unlimited）、BatchTarget、UnlimitedBatchSeq、DrawMode、StartPoints、
	// 七日智能课表与 BackpressureDismissedAt 是 #8/#9/#10/#13/#14 的开关。每一项都会读回旧计划
	// 本来就表示的值，因此本轮之前写入的计划行为完全不变。
	QuotaMode               string            `json:"quotaMode"`
	BatchTarget             int               `json:"batchTarget"`
	UnlimitedBatchSeq       int               `json:"unlimitedBatchSeq"`
	DrawMode                string            `json:"drawMode"`
	StartPoints             map[string]string `json:"startPoints,omitempty"`
	WeeklySmartEnabled      bool              `json:"weeklySmartEnabled"`
	WeeklyWeights           []float64         `json:"weeklyWeights"`
	WeeklyQuotas            []int             `json:"weeklyQuotas"`
	WeeklyManual            bool              `json:"weeklyManual"`
	BackpressureDismissedAt int64             `json:"backpressureDismissedAt,omitempty"`

	// DeadlineExpired reports that the deadline has already passed, in which case the quota
	// degrades to "fixed" instead of dividing by a remaining-days figure that is gone.
	//
	// DeadlineExpired 表示截止日已经过去，此时配额降级按 fixed 执行，而不是去除一个已经归零的剩余天数。
	DeadlineExpired bool `json:"deadlineExpired,omitempty"`

	// LearnedInScope / Unlearned / ByTypeBreakdown / ScopeHintCode are the #3/#21 scope reports;
	// PresetMasteredCount is how many questions the start-point "master the earlier ones" rule
	// pre-graduated, so the editor can show it and the bootstrap can exclude it from accuracy.
	//
	// LearnedInScope / Unlearned / ByTypeBreakdown / ScopeHintCode 是 #3/#21 的范围报告；
	// PresetMasteredCount 是起始点「前置题预置已掌握」规则预先毕业的题数，编辑器可以展示它，
	// 首屏则把它排除在正确率分母之外。
	LearnedInScope      int                `json:"learnedInScope"`
	Unlearned           int                `json:"unlearned"`
	ByTypeBreakdown     []QuizTypeCountDTO `json:"byTypeBreakdown,omitempty"`
	ScopeHintCode       string             `json:"scopeHintCode,omitempty"`
	PresetMasteredCount int                `json:"presetMasteredCount,omitempty"`

	// Unlimited mode (#8): BatchDone is how many distinct questions this batch already saw,
	// BatchComplete / PoolExhausted say whether the batch is finished by target or by running
	// out of questions, and PlanTodayUniqueDone / ProfileTodayUniqueDone are the #15 counters.
	//
	// 无限制模式（#8）：BatchDone 是本批次已经见过的去重题数，BatchComplete / PoolExhausted 分别
	// 表示「按目标结束」与「范围已全部学完」，PlanTodayUniqueDone / ProfileTodayUniqueDone 是 #15 计数。
	BatchDone              int  `json:"batchDone,omitempty"`
	BatchComplete          bool `json:"batchComplete,omitempty"`
	PoolExhausted          bool `json:"poolExhausted,omitempty"`
	PlanTodayUniqueDone    int  `json:"planTodayUniqueDone"`
	ProfileTodayUniqueDone int  `json:"profileTodayUniqueDone"`

	// Backpressure is the #13 warning: three consecutive full study days below 80% of the day's
	// own quota. It is reported, never applied — the POST /backpressure call is the reader's
	// confirmation.
	//
	// Backpressure 是 #13 的提醒：连续三个完整学习日低于当日配额的 80%。它只被报告、从不被自动应用——
	// POST /backpressure 才是读者的确认。
	Backpressure *QuizBackpressureStreakDTO `json:"backpressure,omitempty"`

	// DupCount is how many questions in scope are marked duplicate (is_dup = 1) and excluded from
	// TotalInScope. TotalOverdueReview is the uncapped due backlog before daily quota truncation.
	// RampEnabled is computed dynamically (stored flag AND todayYmd <= rampEndYmd).
	//
	// DupCount 是范围内被标为重复（is_dup = 1）并从 TotalInScope 扣减的题数；TotalOverdueReview 是
	// 每日配额截断前的未封顶到期积压；RampEnabled 动态计算（存储开关且今天不晚于 rampEndYmd）。
	DupCount           int    `json:"dupCount,omitempty"`
	TotalOverdueReview int    `json:"totalOverdueReview"`
	RampEnabled        bool   `json:"rampEnabled"`
	RampDays           int    `json:"rampDays,omitempty"`
	RampEndYmd         string `json:"rampEndYmd,omitempty"`
	RampDailyReviewCap int    `json:"rampDailyReviewCap,omitempty"`
}

// QuizPlanUpsertReq creates or updates a plan. SetActive makes it the profile's active plan
// in the same call, which is what the plan editor's save button does.
//
// QuizPlanUpsertReq 新建或更新计划。SetActive 在同一次调用里把它设为当前计划，
// 正是计划编辑器的保存按钮要做的事。
type QuizPlanUpsertReq struct {
	PlanID                   string        `json:"planId"`
	Name                     string        `json:"name"`
	Scope                    QuizPlanScope `json:"scope"`
	QModes                   []int         `json:"qModes"`
	TypeStrs                 []string      `json:"typeStrs"`
	DailyNew                 int           `json:"dailyNew"`
	DailyReview              int           `json:"dailyReview"`
	SkipTomorrowOnFirstRight *bool         `json:"skipTomorrowOnFirstRight,omitempty"`
	SetActive                bool          `json:"setActive"`
	// The M9/A3/A5 scheduling settings. Zero values mean "keep the default": an older client that
	// never sends them must not silently reset a plan the reader configured by hand.
	//
	// M9/A3/A5 的调度设置。零值表示「取默认」：从未发过它们的旧客户端不得静默重置读者手工配置的计划。
	ScheduleMode     string   `json:"scheduleMode"`
	BatchSize        int      `json:"batchSize"`
	ReviewInterleave string   `json:"reviewInterleave"`
	SubjectOrder     []string `json:"subjectOrder"`
	// DeadlineAt is a pointer so "clear the deadline" is expressible: an absent field keeps
	// what the plan holds, and an explicit 0 clears it.
	//
	// DeadlineAt 是指针，使「清除截止日」可以表达：字段缺省保留计划已有的值，显式传 0 则清除。
	DeadlineAt *int64                    `json:"deadlineAt,omitempty"`
	PrevQuota  *QuizPlanQuotaSnapshotDTO `json:"prevQuota,omitempty"`

	// QuotaMode / BatchTarget / DrawMode / StartPoints / weekly-smart / backpressure (#8..#14).
	// A nil weekly set keeps the plan's own columns; an explicit false disables the feature.
	//
	// QuotaMode / BatchTarget / DrawMode / StartPoints / 七日智能课表 / 反压（#8..#14）。
	// weekly 相关字段为 nil 表示保留计划自己的列；显式 false 表示关闭该功能。
	QuotaMode          string            `json:"quotaMode,omitempty"`
	BatchTarget        int               `json:"batchTarget,omitempty"`
	DrawMode           string            `json:"drawMode,omitempty"`
	StartPoints        map[string]string `json:"startPoints,omitempty"`
	WeeklySmartEnabled *bool             `json:"weeklySmartEnabled,omitempty"`
	WeeklyWeights      []float64         `json:"weeklyWeights,omitempty"`
	WeeklyQuotas       []int             `json:"weeklyQuotas,omitempty"`
	WeeklyManual       *bool             `json:"weeklyManual,omitempty"`

	// StartPoint / BeforeAction / UndoPresetSubjects are the #10 start-point controls: the plan
	// editor previews a point, then saves it together with what should happen to the questions
	// before it (master them / defer them to the end of the round), and which subjects should
	// have their earlier preset-mastered questions restored because the point moved back.
	//
	// StartPoint / BeforeAction / UndoPresetSubjects 是 #10 的起始点控制：计划编辑器先预览一个点，
	// 再连同「它之前的题怎么办」（预置已掌握 / 顺延到本轮末尾）一起保存，并指明哪些学科因为起始点
	// 回退而应当把此前被预置掌握的题还原。
	StartPoint         *QuizPlanStartPoint `json:"startPoint,omitempty"`
	BeforeAction       string              `json:"beforeAction,omitempty"`
	UndoPresetSubjects []string            `json:"undoPresetSubjects,omitempty"`
}

// QuizPlanQueueResp is today's queue: how many reviews and new questions it holds, and the
// interleaved questions themselves.
//
// SoftOverflow reports that the new-question pile went over today's quota by one whole shared-stem
// group (A3/A4/B1). A case cluster must never be split across days, so the quota yields instead.
//
// QuizPlanQueueResp 是今日队列：其中有多少复习题与新题，以及穿插好的题目本身。
//
// SoftOverflow 表示新题堆为了一个完整的共用题干题组（A3/A4/B1）超出了今日配额。病例串题绝不
// 能被拆到不同天，因此让配额让步。
// QuizSimDupSkipDTO records one question skipped by the experimental similar-stem dedup.
//
// QuizSimDupSkipDTO 记录一次被实验性相似题干去重跳过的题目。
type QuizSimDupSkipDTO struct {
	QID         string  `json:"qid"`
	SimDupOf    string  `json:"simDupOf"`
	SimDupScore float64 `json:"simDupScore"`
	StemPreview string  `json:"stemPreview"`
}

type QuizPlanQueueResp struct {
	Plan         QuizPlanDTO       `json:"plan"`
	ReviewCount  int               `json:"reviewCount"`
	NewCount     int               `json:"newCount"`
	SoftOverflow bool              `json:"softOverflow,omitempty"`
	Questions    []QuizQuestionDTO `json:"questions"`

	// RemainingNew / RemainingReview / TotalRemaining / HasMore let the client continue pulling
	// the same queue with exclude. IsExtraGroup marks an extra-group queue (always HasMore=false).
	// SimDupSkipped lists up to 10 questions skipped by experimental similar-stem dedup.
	//
	// RemainingNew / RemainingReview / TotalRemaining / HasMore 供客户端携带 exclude 续拉同一种队列；
	// IsExtraGroup 标记加餐组队列（恒 HasMore=false）；SimDupSkipped 列出最多前 10 条实验去重跳过记录。
	RemainingNew    int                 `json:"remainingNew"`
	RemainingReview int                 `json:"remainingReview"`
	TotalRemaining  int                 `json:"totalRemaining"`
	HasMore         bool                `json:"hasMore"`
	IsExtraGroup    bool                `json:"isExtraGroup,omitempty"`
	SimDupSkipped   []QuizSimDupSkipDTO `json:"simDupSkipped,omitempty"`

	// SoftOverflowAt is the index in Questions of the first question of the case cluster that
	// crossed the quota, so the workbench can print "quota done, one last shared case ahead"
	// exactly where it starts instead of above the whole queue. It is only meaningful when
	// SoftOverflow is true: 0 there means the crossing case is the very first block, and 0 with
	// SoftOverflow false means "nothing overflowed", which is why the flag gates the field.
	//
	// SoftOverflowAt 是越过配额的那套病例在 Questions 中的起始下标，工作台因此能在它真正开始
	// 的地方（而不是整个队列的开头）提示「配额已学完，接下来是最后一套共用病例」。它只在
	// SoftOverflow 为真时有意义：此时 0 表示越界病例就是第一块，而 SoftOverflow 为假时的 0
	// 表示「没有溢出」——这正是该字段由那个布尔量把关的原因。
	SoftOverflowAt int `json:"softOverflowAt,omitempty"`
}

// QuizBootstrapDTO is everything the quiz page needs on first paint.
//
// QuizBootstrapDTO 是刷题页首屏需要的全部内容。
type QuizBootstrapDTO struct {
	Available           bool                 `json:"available"`
	GateEnabled         bool                 `json:"gateEnabled"`
	RelatedNotesEnabled bool                 `json:"relatedNotesEnabled"`
	ProfileHint         string               `json:"profileHint"`
	Banks               []QuizBankSummaryDTO `json:"banks"`
	Prefs               QuizUserPrefs        `json:"prefs"`
	Plans               []QuizPlanDTO        `json:"plans"`
	WrongBookCount      int                  `json:"wrongBookCount"`
	FavoriteCount       int                  `json:"favoriteCount"`
	TotalDone           int                  `json:"totalDone"`
	TotalCorrect        int                  `json:"totalCorrect"`
	TodayDone           int                  `json:"todayDone"`
	TodayCorrect        int                  `json:"todayCorrect"`

	// CustomBankQuota is the reader's own import quota. It is optional so a bootstrap from a
	// deployment that does not serve custom banks stays byte-identical.
	//
	// CustomBankQuota 是读者自定义题库的导入配额。它是可选的，因此不提供自定义题库的部署，
	// 首屏响应保持逐字节不变。
	CustomBankQuota *QuizCustomBankQuotaDTO `json:"customBankQuota,omitempty"`

	// IsOwner reports that this profile unlocked with an owner passphrase (#2), which is what
	// turns on the admin scope of the feedback inbox. It is never true for a shared reader.
	//
	// IsOwner 表示该档案用站主口令解锁（#2），它正是反馈收件箱 admin 视图的开关。共享读者永远为假。
	IsOwner bool `json:"isOwner"`

	// ProfileTodayUniqueDone is the #15 de-duplicated count for the whole profile today.
	//
	// ProfileTodayUniqueDone 是全档案今日去重后的已完成题数（#15）。
	ProfileTodayUniqueDone int `json:"profileTodayUniqueDone"`
}

// QuizCustomBankQuotaDTO is how much of the per-profile custom-bank allowance is used.
//
// QuizCustomBankQuotaDTO 是单档案自定义题库配额的使用情况。
type QuizCustomBankQuotaDTO struct {
	Used      int `json:"used"`
	Limit     int `json:"limit"`
	Remaining int `json:"remaining"`
}

// QuizQueryReq is one page request. Status narrows to a bucket ("new", "wrong", "favorite",
// "due", …); Query is a free-text search; ScopeKey names the checkpoint bucket.
//
// QuizQueryReq 是一次分页请求。Status 收窄到某个桶（"new"、"wrong"、"favorite"、"due" 等）；
// Query 是全文搜索；ScopeKey 是断点续做的桶名。
type QuizQueryReq struct {
	Mode       string   `json:"mode"`
	Bank       string   `json:"bank"`
	SubjectID  string   `json:"subjectId"`
	ChapterID  string   `json:"chapterId"`
	Status     string   `json:"status"`
	Query      string   `json:"query"`
	ScopeKey   string   `json:"scopeKey"`
	QModes     []int    `json:"qModes"`
	TypeStrs   []string `json:"typeStrs"`
	Difficulty int      `json:"difficulty"`
	Limit      int      `json:"limit"`
	Offset     int      `json:"offset"`
}

// QuizQuestionsResp is one page of questions plus the resume point for its scope.
//
// QuizQuestionsResp 是一页题目，以及该范围对应的续做断点。
type QuizQuestionsResp struct {
	Total           int               `json:"total"`
	Offset          int               `json:"offset"`
	Limit           int               `json:"limit"`
	CheckpointQID   string            `json:"checkpointQid"`
	CheckpointIndex int               `json:"checkpointIndex"`
	Questions       []QuizQuestionDTO `json:"questions"`

	// Page / PageSize / TotalPages / HasMore complete the pagination contract (#17): a wrong-book
	// cursor and a stable sort need more than "total + offset", and SnapshotAt pins the moment
	// the page was taken so two consecutive pages cannot silently disagree.
	//
	// Page / PageSize / TotalPages / HasMore 补全分页契约（#17）：错题游标与确定排序需要的不仅是
	// 「总数 + 偏移」，SnapshotAt 则钉住取这一页的时刻，使相邻两页不会悄悄互相矛盾。
	Page       int   `json:"page"`
	PageSize   int   `json:"pageSize"`
	TotalPages int   `json:"totalPages"`
	HasMore    bool  `json:"hasMore"`
	SnapshotAt int64 `json:"snapshotAt"`
}

// QuizExcludedStepDTO is one option-elimination event of a single attempt (M11/A2): the letter the
// reader crossed out or restored, where it sat on screen, when it happened, and which of the two
// it was ("ex" = excluded, "in" = restored).
//
// Opt is the question bank's own letter, not the displayed one: the client reverses the display
// permutation before reporting, so the server never has to know how the options were shuffled.
//
// QuizExcludedStepDTO 是一次作答中的一个选项排除事件（M11/A2）：读者划掉或恢复的字母、它在屏幕上
// 的位置、发生时刻，以及两者中的哪一种（"ex" 排除、"in" 恢复）。
//
// Opt 是题库自己的字母，而不是显示字母：客户端在上报前已把显示置换逆映射回来，服务端因此无需知道
// 选项曾被如何打乱。
type QuizExcludedStepDTO struct {
	Opt  string `json:"opt"`
	Disp string `json:"disp,omitempty"`
	T    int64  `json:"t,omitempty"`
	Act  string `json:"act"`
}

// QuizAnswerReq is one submission. Rating is the FSRS grade when the client sends one (always
// for subjective questions, optionally for objective ones); IsSRS marks a scheduled review.
//
// QuizAnswerReq 是一次提交。Rating 是客户端给出的 FSRS 评分（主观题必填、客观题可选）；
// IsSRS 标记这是一次计划内的复习。
type QuizAnswerReq struct {
	QID         string `json:"qid"`
	Choice      string `json:"choice"`
	Mode        string `json:"mode"`
	ScopeKey    string `json:"scopeKey"`
	PlanID      string `json:"planId"`
	Rating      int    `json:"rating"`
	Index       int    `json:"index"`
	IsSRS       bool   `json:"isSrs"`
	Action      string `json:"action,omitempty"`
	IsFlashback bool   `json:"isFlashback,omitempty"`

	// FlashbackSeq is the position of this question in the flashback queue the server handed
	// out. It is only validated: a submission whose sequence does not match the issued queue is
	// rejected, which stops a replayed or forged flashback from grading a card.
	//
	// FlashbackSeq 是这道题在服务端下发的穿插队列中的位置。它只用于校验：序号与服务端下发的队列
	// 不符的提交会被拒绝，重放或伪造的穿插题因此无法给卡片判分。
	FlashbackSeq int `json:"flashbackSeq,omitempty"`

	// ElapsedMs is the time from showing the question to submitting it. It is a safety net, not
	// a metric: a submission faster than a human can read the stem is treated as a guess.
	//
	// ElapsedMs 是从出题到提交的耗时。它是安全网而不是指标：比人读完题干还快的提交会被当作
	// 蒙对处理。
	ElapsedMs int64 `json:"elapsedMs,omitempty"`

	// AttemptID names this one submission. It is the cache key of the personal AI diagnosis (M11),
	// so the same answer can never be diagnosed twice, and it is stored on the review-log row that
	// the diagnosis reads its evidence from.
	//
	// AttemptID 标识这一次作答。它是个人 AI 错因诊断（M11）的缓存键，因此同一次作答绝不会被诊断两次，
	// 而它也被写在诊断读取证据的那条复习日志上。
	AttemptID string `json:"attemptId,omitempty"`

	// ExcludedTrace is the elimination process in the order it happened, and FinalExcluded is what
	// was still crossed out at submit time. Both carry the bank's own letters.
	//
	// ExcludedTrace 是按发生顺序记录的排除过程，FinalExcluded 是提交时刻仍被划掉的字母。两者都使用
	// 题库自己的字母。
	ExcludedTrace []QuizExcludedStepDTO `json:"excludedTrace,omitempty"`
	FinalExcluded []string              `json:"finalExcluded,omitempty"`
}

// QuizAnswerResp is the authoritative verdict plus the refreshed state and card.
//
// QuizAnswerResp 是权威判定，以及刷新后的状态与卡片。
type QuizAnswerResp struct {
	QID           string           `json:"qid"`
	Correct       bool             `json:"correct"`
	CorrectAnswer string           `json:"correctAnswer"`
	UserState     QuizUserStateDTO `json:"userState"`
	SRS           *QuizSRSCardDTO  `json:"srs,omitempty"`

	// FlashbackRejected reports that the flashback submission was refused (sequence mismatch or
	// an impossible elapsed time), so the workbench can drop it silently instead of showing a
	// verdict the reader never earned.
	//
	// FlashbackRejected 表示这次穿插题提交被拒绝（序号不符或耗时不可能），工作台因此可以静默
	// 丢弃它，而不是展示一个读者并未真正得到的判定。
	FlashbackRejected bool `json:"flashbackRejected,omitempty"`

	// NeedsRating asks the client to send an explicit FSRS rating for a subjective question
	// whose answer cannot be judged automatically.
	//
	// NeedsRating 要求客户端为主观题显式给出 FSRS 评分——这类题的答案无法自动判定。
	NeedsRating bool `json:"needsRating,omitempty"`

	// FlashbackCapReached reports that the day's six flashbacks of this card are spent and the
	// three-in-a-row goal was not reached, so the card leaves today's queue gently (due at the
	// next study-day refresh) instead of being refused forever.
	//
	// FlashbackCapReached 表示这张卡今日六次回闪已用完且没有连对三次，卡片因此温和地离开今日队列
	// （到期日改为下一个学习日刷新点），而不是被永久拒绝。
	FlashbackCapReached bool `json:"flashbackCapReached,omitempty"`

	// AttemptID is the id the server used for this submission (generated when the client sent
	// none), and Replay marks a response rebuilt from an already-recorded attempt instead of a
	// second grading.
	//
	// AttemptID 是服务端为这次提交使用的 id（客户端未发时自动生成），Replay 表示这份响应是由已记录的
	// 作答重放出来的，而不是第二次判分。
	AttemptID string `json:"attemptId,omitempty"`
	Replay    bool   `json:"replay,omitempty"`

	// QuickSlashed reports that the quick-slash graduation rule fired on this answer.
	//
	// QuickSlashed 表示本次作答触发了快斩毕业规则。
	QuickSlashed bool `json:"quickSlashed,omitempty"`

	// DailyStats is the #15 de-duplicated summary, mounted on every response that can change it.
	//
	// DailyStats 是 #15 的去重汇总，挂在每一个可能改变它的响应上。
	DailyStats *QuizDailyStatsSummaryDTO `json:"dailyStats,omitempty"`
}

// QuizSRSAdjustReq re-grades one card without answering it again ("I actually knew this").
//
// QuizSRSAdjustReq 在不重新作答的情况下重判一张卡片（"其实我会"）。
type QuizSRSAdjustReq struct {
	QID    string `json:"qid"`
	PlanID string `json:"planId"`
	Rating int    `json:"rating"`

	// Action is the semantic shortcut the workbench's buttons send: "master", "partial",
	// "guess", "easy" or "unmaster". Rating stays for older clients; when both arrive, Action
	// wins because it carries the reader's intent rather than a number the client derived itself.
	//
	// "unmaster" is the fifth button and the only one that is not a grade: it takes a card out of
	// the graduated state and puts it back into rotation, so it is handled before the grade
	// lookup instead of being mapped onto one.
	//
	// Action 是工作台按钮发出的语义快捷方式："master"、"partial"、"guess"、"easy" 或
	// "unmaster"。Rating 为旧客户端保留；两者同时到达时以 Action 为准，因为它携带的是读者的
	// 意图，而不是客户端自己推导出的数字。
	//
	// "unmaster" 是第五个按钮，也是唯一不是评分的一个：它把卡片从毕业态取出、放回轮转，因此
	// 它在评分映射之前被处理，而不是被折算成某个评分。
	Action string `json:"action,omitempty"`

	// AttemptID names the submission being undone, and is only read by "unmaster": it lets the
	// reader retract one specific attempt instead of whichever one happens to be newest.
	//
	// AttemptID 指名要被撤销的那次提交，只有 "unmaster" 会读它：读者因此能撤回指定的一次
	// 作答，而不是碰巧最新的那一次。
	AttemptID string `json:"attemptId,omitempty"`
}

// QuizMisclickReq retracts one wrong answer as a mis-tap: "I clicked the wrong row" or "I misread
// the stem". PlanID is optional and only used to roll the plan's daily counters back; without it
// the plan log keeps its increment, because the server will not guess which plan was meant.
//
// QuizMisclickReq 把一次错答作为「点错 / 看错」撤回。PlanID 可选，只用于回滚计划的当日计数；
// 不传时计划日志保留那次增量，因为服务端不会去猜读者指的是哪个计划。
type QuizMisclickReq struct {
	QID       string `json:"qid"`
	AttemptID string `json:"attemptId,omitempty"`
	PlanID    string `json:"planId,omitempty"`
}

// QuizMisclickResp reports the retraction plus the refreshed state and card. Reverted is false when
// there was nothing to retract (the newest attempt is a correct answer, or there is no attempt at
// all), which is not an error: the workbench simply leaves the row alone.
//
// SRS is nil when the retraction removed the card entirely, i.e. when the undone answer was the
// question's very first one.
//
// QuizMisclickResp 报告撤回结果，以及刷新后的状态与卡片。Reverted 为 false 表示没有可撤回的东西
// （最新一次作答是答对的，或根本没有作答），这不是错误：工作台只是不去动那一行。
//
// 当撤回把卡片整个删掉时（被撤销的作答就是这道题的第一答），SRS 为 nil。
type QuizMisclickResp struct {
	QID       string           `json:"qid"`
	Reverted  bool             `json:"reverted"`
	UserState QuizUserStateDTO `json:"userState"`
	SRS       *QuizSRSCardDTO  `json:"srs,omitempty"`
}

// QuizMetaReq updates the flags and the note of one question. Pointers distinguish "leave it
// alone" from "set it to false".
//
// QuizMetaReq 更新一道题的标记与笔记。指针用于区分"不要动"与"设为 false"。
type QuizMetaReq struct {
	QID         string  `json:"qid"`
	IsFavorite  *bool   `json:"isFavorite"`
	IsWrongBook *bool   `json:"isWrongBook"`
	NoteText    *string `json:"noteText"`

	// IsDup / DupOf / SimDupAllow manage the three-state duplicate marker: simDupAllow=true sets
	// is_dup=-1, isDup=true sets 1, isDup=false sets 0.
	//
	// IsDup / DupOf / SimDupAllow 管理三态重复标记：simDupAllow=true 置 -1，isDup=true 置 1，
	// isDup=false 置 0。
	IsDup       *bool   `json:"isDup,omitempty"`
	DupOf       *string `json:"dupOf,omitempty"`
	SimDupAllow *bool   `json:"simDupAllow,omitempty"`
}

// QuizExamStartReq assembles a mock exam. Count and DurationMin are clamped server-side.
//
// QuizExamStartReq 组装一次模考。Count 与 DurationMin 由服务端夹取。
type QuizExamStartReq struct {
	Title       string         `json:"title"`
	Mode        string         `json:"mode"`
	Bank        string         `json:"bank"`
	SubjectID   string         `json:"subjectId"`
	ChapterID   string         `json:"chapterId"`
	QModes      []int          `json:"qModes"`
	Scope       *QuizPlanScope `json:"scope,omitempty"`
	TypeStrs    []string       `json:"typeStrs,omitempty"`
	Count       int            `json:"count"`
	DurationMin int            `json:"durationMin"`
}

// QuizExamStartResp is the assembled paper.
//
// QuizExamStartResp 是组装好的试卷。
type QuizExamStartResp struct {
	SessionSeed string            `json:"sessionSeed"`
	Title       string            `json:"title"`
	Mode        string            `json:"mode"`
	DurationSec int               `json:"durationSec"`
	TotalCount  int               `json:"totalCount"`
	Questions   []QuizQuestionDTO `json:"questions"`
}

// QuizExamSubmitReq is a finished paper. Answers holds objective selections; SelfRatings
// holds the subjective self-assessment (1–4); QIDs is the whole paper, so a question the reader
// never touched is still graded — and counted wrong — instead of quietly shrinking the paper.
//
// QuizExamSubmitReq 是一份完成的试卷。Answers 是客观题选择；SelfRatings 是主观题自评（1–4）；
// QIDs 是整张卷子，因此读者完全没碰过的题仍会被判分——并计为错——而不是悄悄把卷子缩小。
type QuizExamSubmitReq struct {
	Title       string            `json:"title"`
	Mode        string            `json:"mode"`
	DurationSec int               `json:"durationSec"`
	Answers     map[string]string `json:"answers"`
	SelfRatings map[string]int    `json:"selfRatings"`
	QIDs        []string          `json:"qids"`
}

// QuizExamTypeStatDTO is the per-question-type breakdown of a paper.
//
// QuizExamTypeStatDTO 是试卷按题型的分项统计。
type QuizExamTypeStatDTO struct {
	TypeStr string `json:"typeStr"`
	Total   int    `json:"total"`
	Correct int    `json:"correct"`
}

// QuizExamResultResp is a graded paper.
//
// QuizExamResultResp 是判分后的试卷。
type QuizExamResultResp struct {
	SessionID        string                `json:"sessionId"`
	Title            string                `json:"title"`
	Mode             string                `json:"mode"`
	TotalCount       int                   `json:"totalCount"`
	AnsweredCount    int                   `json:"answeredCount"`
	CorrectCount     int                   `json:"correctCount"`
	WrongCount       int                   `json:"wrongCount"`
	ObjectiveCount   int                   `json:"objectiveCount"`
	ObjectiveCorrect int                   `json:"objectiveCorrect"`
	SubjectiveCount  int                   `json:"subjectiveCount"`
	DurationSec      int                   `json:"durationSec"`
	Accuracy         float64               `json:"accuracy"`
	WrongQIDs        []string              `json:"wrongQids"`
	TypeStats        []QuizExamTypeStatDTO `json:"typeStats"`
	CreatedAt        int64                 `json:"createdAt"`
}

// QuizExamSessionDTO is one row of exam history.
//
// QuizExamSessionDTO 是模考历史的一行。
type QuizExamSessionDTO struct {
	SessionID     string  `json:"sessionId"`
	Title         string  `json:"title"`
	Mode          string  `json:"mode"`
	TotalCount    int     `json:"totalCount"`
	AnsweredCount int     `json:"answeredCount"`
	CorrectCount  int     `json:"correctCount"`
	DurationSec   int     `json:"durationSec"`
	Accuracy      float64 `json:"accuracy"`
	CreatedAt     int64   `json:"createdAt"`
}

// QuizLocalMigrateItem is one locally stored wrong question, as the browser held it before
// the account existed.
//
// QuizLocalMigrateItem 是浏览器在账号存在之前本地保存的一道错题。
type QuizLocalMigrateItem struct {
	ID          string   `json:"id"`
	Stem        string   `json:"stem"`
	Answer      string   `json:"answer"`
	Explanation string   `json:"explanation"`
	UserChoice  string   `json:"userChoice"`
	Options     []string `json:"options"`
	WrongCount  int      `json:"wrongCount"`
	IsFavorite  bool     `json:"isFavorite"`
}

// QuizMigrateResp reports how much of a local wrong book could be matched to the bank.
//
// QuizMigrateResp 报告本地错题本有多少能被题库匹配上。
type QuizMigrateResp struct {
	Received  int `json:"received"`
	Matched   int `json:"matched"`
	Unmatched int `json:"unmatched"`
}

// ── Plan Analytics & AI Advice ─────────────────────────────────────────────────────────────

// QuizAnalyticsMasteryDTO splits a plan's question pool into four mutually exclusive buckets.
//
// QuizAnalyticsMasteryDTO 把计划候选池拆分为四档互不重叠的掌握度，四者之和严格等于 Total。
type QuizAnalyticsMasteryDTO struct {
	Unlearned int `json:"unlearned"`
	Learning  int `json:"learning"`
	Reviewing int `json:"reviewing"`
	Mastered  int `json:"mastered"`
	Total     int `json:"total"`
}

// QuizAnalyticsDayDTO is one calendar day on the 14-day study trend chart.
//
// QuizAnalyticsDayDTO 是近 14 天学习趋势图上的一个自然日。
type QuizAnalyticsDayDTO struct {
	DayYmd      string  `json:"dayYmd"`
	Label       string  `json:"label"` // 如 "12/11"
	NewDone     int     `json:"newDone"`
	ReviewDone  int     `json:"reviewDone"`
	CorrectDone int     `json:"correctDone"`
	WrongDone   int     `json:"wrongDone"`
	Accuracy    float64 `json:"accuracy"` // 0..100
}

// QuizAnalyticsForecastDTO is one day of the 7-day FSRS review load forecast.
//
// QuizAnalyticsForecastDTO 是未来 7 天 FSRS 复习负荷预测的一天。
type QuizAnalyticsForecastDTO struct {
	DayOffset int    `json:"dayOffset"` // 0=今天剩余到期, 1=明天, 2=后天...6
	Label     string `json:"label"`     // "今日", "明天", "后天", "第4天"...
	DueCount  int    `json:"dueCount"`
}

// QuizAnalyticsNodeStatDTO is one weak chapter/subject row ranked by accuracy.
//
// QuizAnalyticsNodeStatDTO 是按正确率排序的一个薄弱章节/学科条目。
type QuizAnalyticsNodeStatDTO struct {
	NodeID       string  `json:"nodeId"`
	Title        string  `json:"title"`
	BankKey      string  `json:"bankKey"`
	TotalCount   int     `json:"totalCount"`
	DoneCount    int     `json:"doneCount"`
	CorrectCount int     `json:"correctCount"`
	WrongCount   int     `json:"wrongCount"`
	Accuracy     float64 `json:"accuracy"` // 0..100
}

// QuizAnalyticsSummaryDTO holds the headline KPIs of a plan analytics dashboard.
//
// QuizAnalyticsSummaryDTO 保存计划分析仪表盘的核心汇总指标。
type QuizAnalyticsSummaryDTO struct {
	TotalDone           int     `json:"totalDone"`
	OverallAccuracy     float64 `json:"overallAccuracy"`
	StreakDays          int     `json:"streakDays"`
	AvgDaily            float64 `json:"avgDaily"`
	EstimatedFinishDays int     `json:"estimatedFinishDays"`
	WrongBookInScope    int     `json:"wrongBookInScope"`
}

// QuizPlanBehaviorStatsDTO holds the four learning behavior counters aggregated across a plan scope.
//
// QuizPlanBehaviorStatsDTO 保存计划范围内汇总的四项学习行为计数。
type QuizPlanBehaviorStatsDTO struct {
	DontKnowCount     int `json:"dontKnowCount"`
	PartialCount      int `json:"partialCount"`
	GuessedCount      int `json:"guessedCount"`
	DirectMasterCount int `json:"directMasterCount"`

	// MisclickCount is how many answers in this plan's scope the reader retracted as a mis-tap.
	// It is reported beside the four grade counters rather than folded into them: a retracted
	// answer is evidence about the reader's clicking, not about their knowledge.
	//
	// MisclickCount 是本计划范围内被读者以「点错 / 看错」撤回的作答次数。它与四档评分计数并列
	// 而不是并入其中：被撤回的作答证明的是读者点了什么，而不是他记得什么。
	MisclickCount int `json:"misclickCount"`
}

// QuizPlanAnalyticsDTO is the full analytics payload for one study plan.
//
// QuizPlanAnalyticsDTO 是一个学习任务的完整数据分析载荷。
type QuizPlanAnalyticsDTO struct {
	Plan         QuizPlanDTO                `json:"plan"`
	Summary      QuizAnalyticsSummaryDTO    `json:"summary"`
	Mastery      QuizAnalyticsMasteryDTO    `json:"mastery"`
	Behavior     QuizPlanBehaviorStatsDTO   `json:"behavior"`
	Trend14d     []QuizAnalyticsDayDTO      `json:"trend14d"`
	Forecast7d   []QuizAnalyticsForecastDTO `json:"forecast7d"`
	WeakNodes    []QuizAnalyticsNodeStatDTO `json:"weakNodes"`
	CachedAdvice string                     `json:"cachedAdvice,omitempty"`
	AdviceDayYmd string                     `json:"adviceDayYmd,omitempty"`
	AIEnabled    bool                       `json:"aiEnabled"`

	// WindowDays is the effective trend window (14, 30, or the capped all-history span).
	// EarliestDayYmd / EarliestStateAt / HasPreLogHistory describe pre-log history coverage.
	//
	// WindowDays 是趋势图的有效窗口（14、30 或封顶后的全部历史跨度）；EarliestDayYmd / EarliestStateAt /
	// HasPreLogHistory 描述日志之前的历史覆盖情况。
	WindowDays       int    `json:"windowDays"`
	EarliestDayYmd   string `json:"earliestDayYmd,omitempty"`
	EarliestStateAt  int64  `json:"earliestStateAt,omitempty"`
	HasPreLogHistory bool   `json:"hasPreLogHistory,omitempty"`
}

// QuizPlanAIAdviceReq asks the AI coach to generate or refresh today's study advice.
//
// QuizPlanAIAdviceReq 请求 AI 诊断生成或刷新今日学习建议。
type QuizPlanAIAdviceReq struct {
	Refresh bool `json:"refresh"`
}

// QuizPlanAIAdviceResp carries the generated or cached AI study diagnosis.
//
// QuizPlanAIAdviceResp 承载生成或缓存的 AI 学习诊断建议。
type QuizPlanAIAdviceResp struct {
	Advice    string `json:"advice"`
	DayYmd    string `json:"dayYmd"`
	Cached    bool   `json:"cached"`
	Model     string `json:"model,omitempty"`
	ElapsedMs int64  `json:"elapsedMs,omitempty"`
}

// QuizQuestionAIExplainReq asks for the shared AI explanation of one question.
//
// QuizQuestionAIExplainReq 请求某道题的共享 AI 讲解。
type QuizQuestionAIExplainReq struct {
	QID string `json:"qid"`
}

// QuizQuestionAIExplainResp is the shared, cross-profile AI explanation of one question.
//
// Verified means the two-stage self-verification pass produced the text; Cached means the text
// came from the shared cache rather than from a model call made for this request.
//
// QuizQuestionAIExplainResp 是一道题跨档案共享的 AI 讲解。
//
// Verified 表示正文来自两段式自验证；Cached 表示正文取自共享缓存，而不是本次请求调用模型生成。
type QuizQuestionAIExplainResp struct {
	QID       string `json:"qid"`
	Content   string `json:"content"`
	Verified  bool   `json:"verified"`
	Cached    bool   `json:"cached"`
	Model     string `json:"model"`
	CreatedAt int64  `json:"createdAt"`
}

// QuizLeaderboardEntryDTO is one profile's row on the leaderboard.
//
// Accuracy is a 0..1 fraction (0.85 = 85%), not a percentage: the workbench renders it with
// Math.round(accuracy * 100). Rank is 0 for entries that do not qualify in accuracy mode.
//
// QuizLeaderboardEntryDTO 是排行榜上某个档案的一行。
//
// Accuracy 是 0..1 的小数（0.85 表示 85%），不是百分数：工作台用 Math.round(accuracy * 100) 渲染。
// Rank 在正确率模式下对不合格条目为 0。
type QuizLeaderboardEntryDTO struct {
	Rank               int     `json:"rank"`
	DisplayName        string  `json:"displayName"`
	MaskedKey          string  `json:"maskedKey"`
	Nickname           string  `json:"nickname,omitempty"`
	Slot               int     `json:"slot"`
	DoneCount          int     `json:"doneCount"`
	CorrectCount       int     `json:"correctCount"`
	TotalAttempts      int     `json:"totalAttempts"`
	Accuracy           float64 `json:"accuracy"` // 0..1
	Qualified          bool    `json:"qualified"`
	IsMe               bool    `json:"isMe"`
	TodayPlanTarget    int     `json:"todayPlanTarget"`
	TodayPlanDone      int     `json:"todayPlanDone"`
	TodayPlanCompleted bool    `json:"todayPlanCompleted"`
	HasActivePlan      bool    `json:"hasActivePlan"`
}

// QuizLeaderboardResp is the whole leaderboard plus the caller's own row.
//
// Me is always present, even when the caller has not answered enough questions to appear in
// Items; that is what lets the workbench show "your rank" on a fresh profile.
//
// QuizLeaderboardResp 是完整排行榜加上调用者自己的一行。
//
// Me 始终存在，即使调用者做题太少没有进入 Items；工作台因此能在新档案上显示「我的排名」。
type QuizLeaderboardResp struct {
	Range           string                    `json:"range"`
	Sort            string                    `json:"sort"`
	MinAccuracyDone int                       `json:"minAccuracyDone"`
	TotalActive     int                       `json:"totalActive"`
	Me              *QuizLeaderboardEntryDTO  `json:"me"`
	Items           []QuizLeaderboardEntryDTO `json:"items"`
}

// ── SRS detail, defer and forecast ─────────────────────────────────────────────────────────

// QuizReviewLogDTO is one row of a card's review history, as GET /api/blog/quiz/srs/:qid
// returns it. The *Before / *After pairs bracket that single review, so the client can show the
// exact movement of every scheduling variable without recomputing anything itself.
//
// Flags is a compact marker string (e.g. "fuzz,overdue") rather than a list: it is written once
// per review and read only for display.
//
// QuizReviewLogDTO 是卡片复习历史的一行，由 GET /api/blog/quiz/srs/:qid 返回。
// *Before / *After 成对地夹住这一次复习，客户端因此无需自己重算就能展示每个调度变量的确切变化。
//
// Flags 是紧凑的标记串（如 "fuzz,overdue"）而不是列表：它每次复习只写一次，且只用于展示。
type QuizReviewLogDTO struct {
	ID string `json:"id"`
	At int64  `json:"at"`
	// DayYmd is the study day this row belongs to, folded in Go from `at` plus the profile's
	// refresh hour and time zone: quiz_review_log has no day column, and adding one is out of
	// scope, so the fold has to happen here.
	//
	// DayYmd 是这一行所属的学习日，由 `at` 加上账号的刷新时间与时区在 Go 侧折算：quiz_review_log 没有
	// 日列，补列不在本期范围内，因此折叠只能在这里做。
	DayYmd           string  `json:"dayYmd,omitempty"`
	Source           string  `json:"source"`
	Grade            int     `json:"grade"`
	IsFlashback      bool    `json:"isFlashback"`
	StateBefore      int     `json:"stateBefore"`
	StabilityBefore  float64 `json:"stabilityBefore"`
	DifficultyBefore float64 `json:"difficultyBefore"`
	IntervalBefore   int     `json:"intervalBefore"`
	OverdueDays      int     `json:"overdueDays"`
	ElapsedDays      int     `json:"elapsedDays"`
	EffectiveDays    int     `json:"effectiveDays"`
	Retention        float64 `json:"retention"`
	H                float64 `json:"h"`
	StateAfter       int     `json:"stateAfter"`
	StabilityAfter   float64 `json:"stabilityAfter"`
	DifficultyAfter  float64 `json:"difficultyAfter"`
	IntervalAfter    int     `json:"intervalAfter"`
	FuzzPct          float64 `json:"fuzzPct"`
	ElapsedMs        int64   `json:"elapsedMs"`
	Flags            string  `json:"flags"`
	AlgoVer          int     `json:"algoVer"`

	// AttemptID / UserChoice / ExcludedTrace / FinalExcluded are the stored M11 process data of
	// this row (#5.7), and Retracted reports that the reader took the answer back.
	//
	// AttemptID / UserChoice / ExcludedTrace / FinalExcluded 是这一行存下的 M11 过程数据（#5.7），
	// Retracted 表示读者已收回那次作答。
	AttemptID     string                `json:"attemptId,omitempty"`
	UserChoice    string                `json:"userChoice,omitempty"`
	ExcludedTrace []QuizExcludedStepDTO `json:"excludedTrace,omitempty"`
	FinalExcluded []string              `json:"finalExcluded,omitempty"`
	Retracted     bool                  `json:"retracted,omitempty"`

	// Flashbacks are the same-day re-flashes of this row's study day, folded under the day's first
	// ordinary answer. They are nested rather than listed flat because a flashback is not a
	// separate review: it is part of the sitting the day's first answer started.
	//
	// Flashbacks 是这一行所属学习日的同日回闪，折叠在当日首次普通作答之下。它们是嵌套的而不是平铺的，
	// 因为回闪不是一次独立复习：它是当日首次作答开启的那一轮自习的一部分。
	Flashbacks []QuizReviewLogDTO `json:"flashbacks,omitempty"`
}

// QuizSRSDetailDTO is one card plus the history behind it. CurrentR is the retrievability the
// scheduler would predict right now, which is why it is computed per request and not stored.
//
// QuizSRSDetailDTO 是一张卡片及其背后的历史。CurrentR 是调度器此刻会预测的可提取度，
// 因此它按请求计算而不落库。
type QuizSRSDetailDTO struct {
	Card            *QuizSRSCardDTO    `json:"card"`
	CurrentR        float64            `json:"currentR"`
	CleanStreak     int                `json:"cleanStreak"`
	GraduatedReason string             `json:"graduatedReason,omitempty"`
	Logs            []QuizReviewLogDTO `json:"logs"`

	// FirstWrongAt / FirstWrongGrade are the first time this question was answered at or below
	// "partial", and the grade it got then. They are written once and never overwritten, which is
	// what makes them a stable head for the trajectory.
	//
	// FlashbackCount is the lifetime number of same-sitting re-flashes, as opposed to a card's
	// per-day budget.
	//
	// FirstWrongAt / FirstWrongGrade 是这道题第一次被答到「部分会」及以下的时间与当时的档位。它们只写
	// 一次、后续不覆盖，这正是它们能作为轨迹头部的原因。
	//
	// FlashbackCount 是终身回闪次数，与卡片的按日额度相对。
	FirstWrongAt    int64 `json:"firstWrongAt,omitempty"`
	FirstWrongGrade int   `json:"firstWrongGrade,omitempty"`
	FlashbackCount  int   `json:"flashbackCount,omitempty"`

	// MisclickCount is the lifetime number of answers the reader retracted as a mis-tap
	// ("I clicked the wrong row / misread the stem"). It is separate from every other counter
	// because a retracted answer is not a wrong answer: it never happened, and the counters it
	// had already moved are rolled back by UndoWrongAttempt.
	//
	// MisclickCount 是读者以「点错 / 看错」撤回的作答次数（终身）。它刻意与其它计数分开：
	// 被撤回的作答不是错答——它没有发生过，而它已经推动过的计数由 UndoWrongAttempt 回滚。
	MisclickCount int `json:"misclickCount,omitempty"`
}

// QuizPlanDeferReq pushes today's overflow to tomorrow. Keep is how many cards the reader wants
// to keep for today; nil means "keep the plan's daily review quota".
//
// QuizPlanDeferReq 把今日溢出的复习顺延到明天。Keep 是读者想留在今天处理的张数；
// 为 nil 表示「保留计划里的每日复习配额」。
type QuizPlanDeferReq struct {
	Keep *int `json:"keep,omitempty"`
}

// QuizPlanDeferResp reports the deferral and returns the refreshed plan in the same round trip,
// so the home screen never has to re-fetch to redraw its counters.
//
// QuizPlanDeferResp 报告顺延结果，并在同一次往返里返回刷新后的计划，
// 首页因此无需再请求一次就能重绘计数。
type QuizPlanDeferResp struct {
	PlanID        string      `json:"planId"`
	DeferredCount int         `json:"deferredCount"`
	NextRefresh   int64       `json:"nextRefresh"`
	Plan          QuizPlanDTO `json:"plan"`
}

// QuizPlanForecastDayDTO is one day of the plan forecast: how many cards fall due that day and
// how many new questions the scope could still offer.
//
// QuizPlanForecastDayDTO 是计划预测中的一天：当天到期多少张卡片，以及范围内还能提供多少新题。
type QuizPlanForecastDayDTO struct {
	DayYmd   string `json:"dayYmd"`
	DueCount int    `json:"dueCount"`
	NewAvail int    `json:"newAvail,omitempty"`
}

// QuizPlanForecastResp is the whole horizon plus the backlog already overdue today, which is
// what makes the first bar of the chart taller than the rest.
//
// QuizPlanForecastResp 是整个预测区间，外加今天已经逾期的积压量——正是它使图表第一根柱子
// 比其余的高。
type QuizPlanForecastResp struct {
	PlanID       string                   `json:"planId"`
	Days         int                      `json:"days"`
	OverdueCount int                      `json:"overdueCount"`
	Items        []QuizPlanForecastDayDTO `json:"items"`

	// HorizonDays is the simulation window the three branches were run over. It equals Days when
	// the caller asked for an explicit width, and is what the service chose (the deadline, or 60
	// days) when it was left to decide.
	//
	// HorizonDays 是三条分支实际推演的窗口。调用方显式给出宽度时它等于 Days；由服务层决定时，它是
	// 服务层选中的窗口（截止日，或 60 天）。
	HorizonDays int `json:"horizonDays"`

	// InObservationPeriod reports that the profile has fewer than 14 active days, so the branches
	// are driven by the preset the reader picked instead of by their own history. Nothing is
	// interpolated to fake a personal curve.
	//
	// InObservationPeriod 表示该档案的活跃日不足 14 天，因此分支由读者选中的预设驱动，而不是由他自己
	// 的历史驱动。这里绝不插值伪造一条个人曲线。
	InObservationPeriod bool `json:"inObservationPeriod"`

	// Presets are the three cold-start baselines (easy 80% / standard 65% / stress 50%). Exactly one
	// of them is marked Selected: the one the branches were actually run with.
	//
	// Presets 是三条冷启动基准（轻松 80% / 标准 65% / 承压 50%）。其中恰好一条被标记 Selected：
	// 即分支实际使用的那一条。
	Presets []QuizForecastPresetDTO `json:"presets,omitempty"`

	// Branches are the three forward curves. They are a preview and a recommendation, never a
	// quota: nothing here writes to the database.
	//
	// Branches 是三条前向曲线。它们是预览与建议，绝不是配额：这里没有任何东西写库。
	Branches *QuizForecastBranchesDTO `json:"branches,omitempty"`

	// Backpressure is the time-budget advice, present only when the last three active days show
	// pressure. It never changes a quota by itself; the reader confirms it through
	// POST /plans/:id/quota/apply.
	//
	// Backpressure 是时间预算建议，仅在最近三个活跃日都显示压力时出现。它自己绝不改配额；读者通过
	// POST /plans/:id/quota/apply 确认它。
	Backpressure *QuizBackpressureAdviceDTO `json:"backpressure,omitempty"`
}

// QuizForecastPresetDTO is one cold-start baseline. Key is the stable identifier the client sends
// back (easy|standard|stress); CorrectRate is the first-learn clean-correct rate it stands for.
//
// QuizForecastPresetDTO 是一条冷启动基准。Key 是客户端回传的稳定标识（easy|standard|stress）；
// CorrectRate 是它所代表的首学干净答对率。
type QuizForecastPresetDTO struct {
	Key         string  `json:"key"`
	Label       string  `json:"label"`
	CorrectRate float64 `json:"correctRate"`
	Selected    bool    `json:"selected"`
}

// QuizForecastBranchesDTO is the optimistic / base / stress triple. Each branch is a full day-by-day
// series over the same horizon, so the client can draw three curves without re-deriving anything.
//
// QuizForecastBranchesDTO 是乐观 / 基准 / 承压三条分支。每条都是同一窗口上的完整逐日序列，
// 客户端因此无需自己推导就能画出三条曲线。
type QuizForecastBranchesDTO struct {
	Optimistic []QuizPlanForecastDayDTO `json:"optimistic"`
	Base       []QuizPlanForecastDayDTO `json:"base"`
	Stress     []QuizPlanForecastDayDTO `json:"stress"`
}

// QuizBackpressureAdviceDTO is the time-budget back-pressure suggestion (M10). DeltaNew is how many
// new questions to give up today, DeltaReview how many reviews the freed time buys (Lambda is the
// equal-time exchange ratio), and the averages are the Tukey-winsorized per-question costs the
// advice was computed from.
//
// Reason is a ready-to-render sentence: the confirmation bar must explain itself, because a quota
// change the reader cannot understand is a quota change they cannot trust.
//
// QuizBackpressureAdviceDTO 是时间预算反压建议（M10）。DeltaNew 是今天要让出的新题数，DeltaReview
// 是让出的时间换来的复习数（Lambda 是等时长置换比），两个均值是算出该建议的 Tukey 截尾单题耗时。
//
// Reason 是一句可直接渲染的话：确认条必须能自我解释，因为读者看不懂的配额变更就是读者无法信任的
// 配额变更。
type QuizBackpressureAdviceDTO struct {
	DeltaNew         int     `json:"deltaNew"`
	DeltaReview      int     `json:"deltaReview"`
	Lambda           float64 `json:"lambda"`
	AvgNewMs         int64   `json:"avgNewMs"`
	AvgRevMs         int64   `json:"avgRevMs"`
	DailyBudgetP50Ms int64   `json:"dailyBudgetP50Ms"`
	DailyBudgetP75Ms int64   `json:"dailyBudgetP75Ms"`
	Reason           string  `json:"reason"`
}

// QuizQuotaApplyReq confirms one back-pressure adjustment. DeltaNew is the number of new questions
// to give up and DeltaReview the number of reviews to add; Reason is stored with the snapshot so an
// undo can say what it is undoing.
//
// QuizQuotaApplyReq 确认一次反压调整。DeltaNew 是让出的新题数，DeltaReview 是增加的复习数；
// Reason 随快照一起保存，使撤销能说明它撤销的是什么。
type QuizQuotaApplyReq struct {
	DeltaNew    int    `json:"deltaNew"`
	DeltaReview int    `json:"deltaReview"`
	Reason      string `json:"reason,omitempty"`
}

// QuizQuotaApplyResp answers a quota change or its undo with the refreshed plan, so the plan page
// redraws its counters from this one round trip. Undone reports that the previous quota was put
// back; PrevQuota is the snapshot that is now stored (nil once it has been consumed).
//
// QuizQuotaApplyResp 用刷新后的计划回答一次配额变更或它的撤销，计划页因此用这一次往返就能重绘计数。
// Undone 表示上一份配额已被放回；PrevQuota 是当前存着的快照（被消费掉后为 nil）。
type QuizQuotaApplyResp struct {
	Plan      QuizPlanDTO               `json:"plan"`
	Undone    bool                      `json:"undone,omitempty"`
	PrevQuota *QuizPlanQuotaSnapshotDTO `json:"prevQuota,omitempty"`
}

// QuizAIDiagnosisReq asks for the personal wrong-answer diagnosis of one attempt (M11/A1 layer 2).
// AttemptID may be empty, in which case the newest attempt of that question is diagnosed.
//
// QuizAIDiagnosisReq 请求某一次作答的个人错因诊断（M11/A1 第二层）。AttemptID 可为空，此时诊断该题
// 最近一次作答。
type QuizAIDiagnosisReq struct {
	QID       string `json:"qid"`
	AttemptID string `json:"attemptId,omitempty"`

	// StuckPoint is the reader's own description of where they got stuck.
	//
	// StuckPoint 是读者自己描述的卡点。
	StuckPoint string `json:"stuckPoint,omitempty"`

	// OptionOrder is the order the client had shuffled the options into when this attempt was
	// made. It is informational only: the server speaks the bank's own letters and answers with
	// {{OPT:X}} placeholders, so the reader's current screen order is resolved by the client that
	// knows it — including on a later review, where the shuffle is a different one.
	//
	// OptionOrder 是这次作答时客户端把选项打乱成的顺序。它只作参考：服务端只问题库自己的字母，
	// 并以 {{OPT:X}} 占位符作答，读者此刻屏幕上的顺序由知道它的客户端还原——包括在下一次复习时，
	// 那时打乱的结果又是另一套。
	OptionOrder []string `json:"optionOrder,omitempty"`
}

// QuizAIDiagnosisResp is the personal diagnosis. It is visible to its owner only and is stored in
// quiz_question_ai_diagnosis, never in the shared quiz_question_ai_explain cache.
//
// Features lists the objective process facts that were actually injected into the prompt (empty
// when none applied), so the reader can see what the model was told rather than guessing.
//
// IsTwoChoiceMiss / ConfusedChoice / CorrectChoice report the single-choice near-miss: the reader
// had excluded every other option and then lost the 1v1. The three are empty/false for every other
// question type, because N_opt-2 is not a meaningful rule for a multi-select or a true/false item.
//
// QuizAIDiagnosisResp 是个人错因诊断。它只对本人可见，存放在 quiz_question_ai_diagnosis，绝不写进
// 共享的 quiz_question_ai_explain 缓存。
//
// Features 列出真正被注入 Prompt 的客观过程事实（一条都不适用时为空），读者因此能看见模型被告知了
// 什么，而不是去猜。
//
// IsTwoChoiceMiss / ConfusedChoice / CorrectChoice 报告单选「二选一惜败」：读者已排除其余所有选项，
// 却在 1v1 中失手。其它题型这三项恒为空/false，因为 N_opt-2 对多选或判断题不是一条有意义的规则。
type QuizAIDiagnosisResp struct {
	QID             string   `json:"qid"`
	AttemptID       string   `json:"attemptId,omitempty"`
	Content         string   `json:"content"`
	Model           string   `json:"model,omitempty"`
	CreatedAt       int64    `json:"createdAt,omitempty"`
	Cached          bool     `json:"cached"`
	Features        []string `json:"features,omitempty"`
	IsTwoChoiceMiss bool     `json:"isTwoChoiceMiss,omitempty"`
	ConfusedChoice  string   `json:"confusedChoice,omitempty"`
	CorrectChoice   string   `json:"correctChoice,omitempty"`
}

// QuizRelatedNoteDTO represents one related note or textbook slice for a question.
//
// QuizRelatedNoteDTO 表示与一道题关联的一条站内笔记或课本切片。
type QuizRelatedNoteDTO struct {
	Title       string `json:"title"`
	Heading     string `json:"headingTitle"`
	SnippetHtml string `json:"snippetHtml"`
	TargetURL   string `json:"targetUrl"`
}

// QuizRelatedNotesResp is the payload returned by GET /api/blog/quiz/questions/:qid/related-notes.
// Items is always initialized as an empty slice rather than null.
//
// QuizRelatedNotesResp 是 GET /api/blog/quiz/questions/:qid/related-notes 的响应体。
// Items 在为空时永远初始化为空切片而非 null。
type QuizRelatedNotesResp struct {
	QID     string               `json:"qid"`
	Enabled bool                 `json:"enabled"`
	Items   []QuizRelatedNoteDTO `json:"items"`
}

// QuizCustomImportPreviewReq is the first half of a custom-bank import: the raw payload is
// parsed once, and the browser shows what would land in the bank before committing.
//
// Source is "file" | "text" | "fojiao". ChunkSize 0 keeps the source's own chapters; a positive
// value splits a chapter-less source into 第N章 (a-b) blocks of that many questions.
// StripLeadNumber nil/true removes a leading "1." / "1、" / "(1)" from every stem.
//
// QuizCustomImportPreviewReq 是自定义题库导入的前半程：原始载荷只解析一次，浏览器先看到入库结果，
// 再由读者决定是否提交。
//
// Source 为 "file" | "text" | "fojiao"。ChunkSize 为 0 时保留源文件自带章节；正数则把无章节的题库
// 按每 N 题拆成「第N章 (a-b)」。StripLeadNumber 为 nil/true 时清理每题题干开头的「1.」「1、」「(1)」。
type QuizCustomImportPreviewReq struct {
	Source          string `json:"source"` // file | text | fojiao
	Filename        string `json:"filename,omitempty"`
	Name            string `json:"name,omitempty"`
	RawText         string `json:"rawText,omitempty"`
	FojiaoCode      string `json:"fojiaoCode,omitempty"`
	ChunkSize       int    `json:"chunkSize,omitempty"`       // 0=不强制按题数分章，50/100 等=无章节时按N题自动拆章
	StripLeadNumber *bool  `json:"stripLeadNumber,omitempty"` // nil/true 清理题干前 "1." 等原始序号
}

// QuizCustomTypeCountDTO is one row of a custom import's per-type breakdown.
//
// QuizCustomTypeCountDTO 是自定义导入按题型的统计行。
type QuizCustomTypeCountDTO struct {
	QMode   int    `json:"qMode"`
	TypeStr string `json:"typeStr"`
	Count   int    `json:"count"`
}

// QuizCustomImportPreviewResp is what a preview returns: the detected shape, the quota impact and
// a couple of real question cards per type so the reader sees the actual result, not a summary.
//
// PreviewToken carries the parsed payload to the commit call, so committing never re-downloads or
// re-parses the source.
//
// QuizCustomImportPreviewResp 是预览结果：识别出的格式、配额影响，以及每种题型最多两道真实题目卡片，
// 读者看到的是实际结果而不是摘要。
//
// PreviewToken 把解析结果带到提交调用，因此提交时绝不重新下载或重新解析原始载荷。
type QuizCustomImportPreviewResp struct {
	PreviewToken   string                   `json:"previewToken"`
	DetectedFormat string                   `json:"detectedFormat"`
	SuggestedName  string                   `json:"suggestedName"`
	SourceType     string                   `json:"sourceType"`
	SourceRef      string                   `json:"sourceRef,omitempty"`
	TotalParsed    int                      `json:"totalParsed"`
	ValidCount     int                      `json:"validCount"`
	SkippedCount   int                      `json:"skippedCount"`
	Warnings       []string                 `json:"warnings"`
	TypeBreakdown  []QuizCustomTypeCountDTO `json:"typeBreakdown"`
	Samples        []QuizQuestionDTO        `json:"samples"`
	Quota          QuizCustomBankQuotaDTO   `json:"quota"`
	WouldExceed    bool                     `json:"wouldExceed"`
}

// QuizCustomImportCommitReq commits a previewed import. Name and ChunkSize may be changed here
// without another fetch: the token already holds the parsed questions and is simply re-laid out.
//
// QuizCustomImportCommitReq 提交一次已预览的导入。Name 与 ChunkSize 可在此修改而无需再次拉取：
// token 已持有解析结果，只需重新排版。
type QuizCustomImportCommitReq struct {
	PreviewToken    string `json:"previewToken"`
	Name            string `json:"name,omitempty"`
	ChunkSize       int    `json:"chunkSize,omitempty"`
	StripLeadNumber *bool  `json:"stripLeadNumber,omitempty"`
}

// QuizCustomImportCommitResp is the committed bank plus the quota after the write.
//
// QuizCustomImportCommitResp 是提交后的题库与写入后的配额。
type QuizCustomImportCommitResp struct {
	Bank          QuizBankSummaryDTO     `json:"bank"`
	ImportedCount int                    `json:"importedCount"`
	Quota         QuizCustomBankQuotaDTO `json:"quota"`
}

// QuizCustomBankListResp is the reader's own banks plus the quota they consume.
//
// QuizCustomBankListResp 是读者自己的题库列表及所占配额。
type QuizCustomBankListResp struct {
	Banks []QuizBankSummaryDTO   `json:"banks"`
	Quota QuizCustomBankQuotaDTO `json:"quota"`
}

// QuizCustomBankDeleteResp reports what a delete freed.
//
// QuizCustomBankDeleteResp 报告删除释放了多少配额。
type QuizCustomBankDeleteResp struct {
	DeletedBankKey string                 `json:"deletedBankKey"`
	FreedCount     int                    `json:"freedCount"`
	Quota          QuizCustomBankQuotaDTO `json:"quota"`
}

// QuizCustomBankRenameReq carries the new name for one imported bank.
//
// QuizCustomBankRenameReq 携带一个已导入题库的新名称。
type QuizCustomBankRenameReq struct {
	Name string `json:"name"`
}

// QuizCustomBankRenameResp is the renamed bank as the picker will show it.
//
// QuizCustomBankRenameResp 是重命名后的题库，也就是选择器接下来要显示的那一行。
type QuizCustomBankRenameResp struct {
	Bank QuizBankSummaryDTO `json:"bank"`
}

// ── Wave 1A: quota modes, weekly smart schedule, draw modes, retraction ────────────────

// QuizTypeCountDTO is one row of a scope's per-type breakdown (#3/#21): how many questions of
// one (qMode, typeStr) pair the scope holds. It answers "why is this plan so small" — a type
// filter that matches nothing shows up as an empty breakdown instead of a silent zero.
//
// QuizTypeCountDTO 是范围按题型细分的一行（#3/#21）：范围里某个（qMode, typeStr）组合有多少题。
// 它回答「这个计划为什么这么小」——匹配不到任何题的题型筛选会表现为空细分，而不是一个沉默的 0。
type QuizTypeCountDTO struct {
	QMode   int    `json:"qMode"`
	TypeStr string `json:"typeStr"`
	Count   int    `json:"count"`
}

// QuizFacetNodeDTO is one subject or chapter entry in the question facets response.
//
// QuizFacetNodeDTO 是题目分面响应中的一条学科或章节项。
type QuizFacetNodeDTO struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Count int    `json:"count"`
}

// QuizQuestionFacetsReq asks for the available subject/chapter/type facets of a question list.
//
// QuizQuestionFacetsReq 请求一个题目列表可用的学科、章节与题型分面。
type QuizQuestionFacetsReq struct {
	Mode      string `json:"mode"`
	Bank      string `json:"bank"`
	SubjectID string `json:"subjectId"`
	ChapterID string `json:"chapterId"`
}

// QuizQuestionFacetsResp is the facet set returned for the current filter.
//
// QuizQuestionFacetsResp 是当前筛选条件下返回的分面集合。
type QuizQuestionFacetsResp struct {
	Subjects []QuizFacetNodeDTO `json:"subjects"`
	Chapters []QuizFacetNodeDTO `json:"chapters"`
	Types    []QuizTypeCountDTO `json:"types"`
}

// QuizPlanStartPoint is the reader's chosen starting question of one subject (#10). It is only
// honoured by the order/reverse draw modes: a random mode has no "before" to align on.
//
// Bank/Subject are the namespace the point belongs to, QID is the exact question, and SortOrder
// is the bank's own order used when the client knows the position but not the qid. Direction is
// "asc" (walk forward) or "desc" (walk backward); BeforeAction is "master" (pre-graduate the
// completely unlearned questions before it), "defer" (hand them out after the rest of the round)
// or "" (leave them alone).
//
// QuizPlanStartPoint 是读者为一个学科选定的起始题（#10）。只有 order/reverse 抽题模式会采纳它：
// 随机模式没有可对齐的「之前」。
//
// Bank/Subject 是该点所属的命名空间，QID 是确切的题目，SortOrder 是题库自己的顺序（客户端知道位置
// 但不知道 qid 时使用）。Direction 为 "asc"（向后走）或 "desc"（向前走）；BeforeAction 为
// "master"（把前置且完全未学的题预置已掌握）、"defer"（在整轮其余部分之后再发它们）或 ""（不动）。
type QuizPlanStartPoint struct {
	Bank         string `json:"bank,omitempty"`
	Subject      string `json:"subject,omitempty"`
	Chapter      string `json:"chapter,omitempty"`
	QID          string `json:"qid,omitempty"`
	SortOrder    int    `json:"sortOrder,omitempty"`
	Direction    string `json:"direction,omitempty"`
	BeforeAction string `json:"beforeAction,omitempty"`
}

// QuizPlanPreviewStartReq asks the server to align a start point to the reading order (#10). The
// client sends either a qid or a sort position; the answer is always the exact question the
// reader would begin at, snapped to its shared-stem group head so a case cluster is never entered
// in the middle.
//
// QuizPlanPreviewStartReq 请求服务端把一个起始点对齐到阅读顺序（#10）。客户端发 qid 或一个题序位置；
// 回答永远是读者真正会开始的那道题，并吸附到共用题干题组的组首，使病例串绝不会从中间进入。
type QuizPlanPreviewStartReq struct {
	Scope     QuizPlanScope `json:"scope"`
	QModes    []int         `json:"qModes"`
	TypeStrs  []string      `json:"typeStrs"`
	DrawMode  string        `json:"drawMode,omitempty"`
	SubjectID string        `json:"subjectId,omitempty"`
	ChapterID string        `json:"chapterId,omitempty"`
	QID       string        `json:"qid,omitempty"`
	SortOrder int           `json:"sortOrder,omitempty"`
	Direction string        `json:"direction,omitempty"`
}

// QuizPlanPreviewStartResp is the aligned point plus what lies before it.
//
// StemHead holds the first two lines of the stem, which is what the editor shows so the reader can
// recognise the question; PriorCount is how many questions of the same subject precede it, which is
// what the "master the earlier ones" rule would pre-graduate.
//
// QuizPlanPreviewStartResp 是对齐后的起始点及其前面有什么。
//
// StemHead 是题干的前两行，编辑器用它让读者认出这道题；PriorCount 是同一学科里排在它前面的题数，
// 也就是「前置预置已掌握」规则会预先毕业的数量。
type QuizPlanPreviewStartResp struct {
	QID            string `json:"qid"`
	BankKey        string `json:"bankKey"`
	SubjectID      string `json:"subjectId"`
	SubjectName    string `json:"subjectName,omitempty"`
	ChapterID      string `json:"chapterId"`
	ChapterName    string `json:"chapterName,omitempty"`
	GroupKey       string `json:"groupKey,omitempty"`
	StemHead       string `json:"stemHead"`
	SortOrder      int    `json:"sortOrder"`
	PriorCount     int    `json:"priorCount"`
	AlignedToGroup bool   `json:"alignedToGroup,omitempty"`
	Direction      string `json:"direction"`
}

// QuizWeeklySmartDayDTO is one weekday's line of the seven-day smart schedule (#14): how many
// study days of that weekday the profile has, the average study minutes, the resulting weight and
// the resulting quota.
//
// QuizWeeklySmartDayDTO 是七日智能课表（#14）中某个星期几的一行：该档案在这个星期几有多少个学习日、
// 平均学习分钟数、由此得到的权重与配额。
type QuizWeeklySmartDayDTO struct {
	Weekday    int     `json:"weekday"`
	ActiveDays int     `json:"activeDays"`
	TotalDays  int     `json:"totalDays"`
	AvgMinutes float64 `json:"avgMinutes"`
	Weight     float64 `json:"weight"`
	Quota      int     `json:"quota"`
}

// QuizWeeklySmartDTO is the seven-day smart schedule of one plan.
//
// Unlocked is the cold-start gate: the feature only means something once the profile has studied
// on at least 21 distinct days, because before that a "whose weekday is heavier" split is noise.
// Weights are normalised to sum exactly 7.0 so multiplying today's base quota by
// weight[today] keeps the weekly total intact.
//
// QuizWeeklySmartDTO 是一个计划的七日智能课表。
//
// Unlocked 是冷启动门：只有当档案在至少 21 个不同的日子学过，这个功能才有意义，因为在此之前
// 「哪个星期几更重」的划分只是噪声。Weights 归一化到总和恰为 7.0，使「今日基础配额 × 今日权重」
// 保持每周总量不变。
type QuizWeeklySmartDTO struct {
	Unlocked     bool                    `json:"unlocked"`
	ActiveDays   int                     `json:"activeDays"`
	RequiredDays int                     `json:"requiredDays"`
	Enabled      bool                    `json:"enabled"`
	Manual       bool                    `json:"manual"`
	Weights      []float64               `json:"weights"`
	Quotas       []int                   `json:"quotas"`
	Weekday      int                     `json:"weekday"`
	TodayWeight  float64                 `json:"todayWeight"`
	TodayQuota   int                     `json:"todayQuota"`
	Days         []QuizWeeklySmartDayDTO `json:"days"`
}

// QuizWeeklySmartReq writes the seven-day smart schedule (#14).
//
// When both weeklyWeights and weeklyQuotas arrive while weeklyManual is true, weeklyQuotas is
// authoritative and the weights are derived from it (normalised to 7.0), because the reader edited
// the numbers they see. A nil Enabled keeps the plan's current flag.
//
// QuizWeeklySmartReq 写入七日智能课表（#14）。
//
// 当 weeklyWeights 与 weeklyQuotas 同时到达且 weeklyManual 为真时，以 weeklyQuotas 为准并由它反推
// 归一化（总和 7.0）的权重，因为读者编辑的是他们看到的那些数字。Enabled 为 nil 时保留计划当前开关。
type QuizWeeklySmartReq struct {
	WeeklyWeights []float64 `json:"weeklyWeights,omitempty"`
	WeeklyQuotas  []int     `json:"weeklyQuotas,omitempty"`
	WeeklyManual  *bool     `json:"weeklyManual,omitempty"`
	Enabled       *bool     `json:"enabled,omitempty"`
}

// QuizBackpressureStreakDTO is the #13 warning state: consecutive full study days whose done
// count stayed under 80% of that day's own quota, plus when the reader last dismissed it.
//
// Trigger is the JSON body of POST /plans/:id/backpressure: Ratio is the cut the reader accepts
// (0.1..0.9 of the current quota) and Dismiss closes the warning for seven days without changing
// anything.
//
// QuizBackpressureStreakDTO 是 #13 的提醒状态：连续若干个完整学习日的完成量都没达到当日配额 80%，
// 以及读者上次关掉它的时刻。
//
// Trigger 是 POST /plans/:id/backpressure 的请求体：Ratio 是读者接受的削减比例（当前配额的 0.1..0.9），
// Dismiss 则在什么都不改的前提下把提醒关闭七天。
type QuizBackpressureStreakDTO struct {
	ConsecutiveDays int   `json:"consecutiveDays"`
	DismissedAt     int64 `json:"dismissedAt,omitempty"`
	Active          bool  `json:"active"`
}

// QuizPlanRampRestartReq starts or cancels a ramp plan restart.
//
// QuizPlanRampRestartReq 启动或取消缓坡计划重启。
type QuizPlanRampRestartReq struct {
	Days           int  `json:"days"`
	DailyReviewCap int  `json:"dailyReviewCap,omitempty"`
	Cancel         bool `json:"cancel,omitempty"`
}

// QuizPlanRampRestartResp reports the redistributed backlog and the refreshed plan.
//
// QuizPlanRampRestartResp 报告重分摊的积压与刷新后的计划。
type QuizPlanRampRestartResp struct {
	Plan          QuizPlanDTO `json:"plan"`
	Redistributed int         `json:"redistributed"`
	PerDay        []int       `json:"perDay,omitempty"`
}

// QuizBackpressureTriggerReq is the body of POST /plans/:id/backpressure.
//
// QuizBackpressureTriggerReq 是 POST /plans/:id/backpressure 的请求体。
type QuizBackpressureTriggerReq struct {
	Ratio   float64 `json:"ratio,omitempty"`
	Dismiss bool    `json:"dismiss,omitempty"`
}

// QuizBackpressureTriggerResp reports what the confirmed adjustment did.
//
// QuizBackpressureTriggerResp 报告已确认的调整做了什么。
type QuizBackpressureTriggerResp struct {
	OK              bool        `json:"ok"`
	Ratio           float64     `json:"ratio"`
	ConsecutiveDays int         `json:"consecutiveDays"`
	DismissedAt     int64       `json:"dismissedAt"`
	Plan            QuizPlanDTO `json:"plan"`
}

// QuizDailyStatsSummaryDTO is the #15 de-duplicated daily summary. Both counts are
// COUNT(DISTINCT qid) over quiz_review_log for the current study day with retracted = 0, so
// re-answering the same question ten times still counts once.
//
// QuizDailyStatsSummaryDTO 是 #15 的去重日汇总。两个计数都是对当前学习日 quiz_review_log 的
// COUNT(DISTINCT qid) 且 retracted = 0，因此同一道题答十次仍然只算一次。
type QuizDailyStatsSummaryDTO struct {
	DayYmd                 string `json:"dayYmd"`
	PlanID                 string `json:"planId,omitempty"`
	PlanTodayUniqueDone    int    `json:"planTodayUniqueDone"`
	ProfileTodayUniqueDone int    `json:"profileTodayUniqueDone"`
	PlanTodayDone          int    `json:"planTodayDone"`
	ProfileTodayDone       int    `json:"profileTodayDone"`
}

// QuizRetractReq retracts one recorded answer (Ops-1 + #12).
//
// Reason is "misclick" (the wrong row was tapped) or "undo_learned" (the reader pressed 「已会」 by
// mistake). Both restore the exact pre-answer snapshot; the difference is only what the log row
// and the counters are labelled, which is why one endpoint serves both.
//
// QuizRetractReq 撤回一次已记录的作答（Ops-1 + #12）。
//
// Reason 为 "misclick"（点错了行）或 "undo_learned"（误按「已会」）。两者都精确还原作答前的快照，
// 差别只在日志行与计数的标签，因此同一个端点同时服务两者。
type QuizRetractReq struct {
	QID       string `json:"qid"`
	AttemptID string `json:"attemptId,omitempty"`
	Reason    string `json:"reason,omitempty"`
	PlanID    string `json:"planId,omitempty"`
}

// QuizRetractResp is the fully restored state after a retraction.
//
// OK is false when there was nothing to retract (an already-retracted attempt, or a newest attempt
// that is a correct answer), and the two restored snapshots are then simply the current ones.
//
// QuizRetractResp 是撤回后完全还原的状态。
//
// OK 为假表示没有可撤回的东西（已被撤回的作答，或最新一次是答对的），此时两个还原快照就是当前值。
type QuizRetractResp struct {
	OK                bool                      `json:"ok"`
	QID               string                    `json:"qid"`
	Reverted          bool                      `json:"reverted"`
	Reason            string                    `json:"reason,omitempty"`
	RestoredSRS       *QuizSRSCardDTO           `json:"restoredSrs,omitempty"`
	RestoredUserState QuizUserStateDTO          `json:"restoredUserState"`
	DailyStats        *QuizDailyStatsSummaryDTO `json:"dailyStats,omitempty"`
}

// QuizPlanEstimateReq is the plan editor's live scope report request (#3/#21).
//
// QuizPlanEstimateReq 是计划编辑器的范围实时报告请求（#3/#21）。
type QuizPlanEstimateReq struct {
	Scope    QuizPlanScope `json:"scope"`
	QModes   []int         `json:"qModes"`
	TypeStrs []string      `json:"typeStrs"`
}

// QuizPlanEstimateResp is the scope report itself: what the scope holds, how much of it is already
// learned, and why the number is small when it is.
//
// ScopeHintCode is "low_scope_volume" (the scope really is tiny), "filtered_by_type" (a type
// filter removed most of it) or "exhausted" (everything in it is already learned).
//
// QuizPlanEstimateResp 是范围报告本身：范围内有多少题、其中多少已学，以及数字偏小时的原因。
//
// ScopeHintCode 为 "low_scope_volume"（范围本身很小）、"filtered_by_type"（题型筛选滤掉了大部分）
// 或 "exhausted"（范围内全部已学）。
type QuizPlanEstimateResp struct {
	Count           int                `json:"count"`
	TotalInScope    int                `json:"totalInScope"`
	LearnedInScope  int                `json:"learnedInScope"`
	Unlearned       int                `json:"unlearned"`
	ByTypeBreakdown []QuizTypeCountDTO `json:"byTypeBreakdown"`
	ScopeHintCode   string             `json:"scopeHintCode,omitempty"`
}

// QuizFeedbackReq files one question-report (#2). BankID is the bank the question belongs to;
// a private c_* bank is refused so the admin inbox never holds another reader's import.
//
// QuizFeedbackReq 提交一条题目反馈（#2）。BankID 是题目所属题库；私有 c_* 题库会被拒绝，
// 使站主收件箱永远不会装着另一位读者导入的内容。
type QuizFeedbackReq struct {
	QID      string `json:"qid"`
	BankID   string `json:"bankId,omitempty"`
	Category string `json:"category"`
	Detail   string `json:"detail,omitempty"`
}

// QuizFeedbackPatchReq resolves or reopens one report (#2).
//
// QuizFeedbackPatchReq 解决或重新打开一条反馈（#2）。
type QuizFeedbackPatchReq struct {
	Status       string `json:"status,omitempty"`
	ResolvedNote string `json:"resolvedNote,omitempty"`
}

// QuizFeedbackDTO is one filed report with the question snapshots taken when it was filed, so the
// inbox still shows what the reader saw after the bank is replaced.
//
// QuizFeedbackDTO 是一条已提交的反馈，附带提交时刻抓取的题目快照，使题库被替换之后收件箱仍能显示
// 读者当时看到的内容。
type QuizFeedbackDTO struct {
	ID           int64  `json:"id"`
	QID          string `json:"qid"`
	BankID       string `json:"bankId"`
	Category     string `json:"category"`
	Detail       string `json:"detail"`
	StemSnap     string `json:"stemSnap,omitempty"`
	OptionsSnap  string `json:"optionsSnap,omitempty"`
	AnswerSnap   string `json:"answerSnap,omitempty"`
	Status       string `json:"status"`
	ResolvedBy   string `json:"resolvedBy,omitempty"`
	ResolvedNote string `json:"resolvedNote,omitempty"`
	CreatedAt    int64  `json:"createdAt"`
	UpdatedAt    int64  `json:"updatedAt"`
}

// QuizFeedbackListResp is one page of the inbox plus the totals the header prints.
//
// QuizFeedbackListResp 是收件箱的一页，以及表头要打印的合计。
type QuizFeedbackListResp struct {
	Items     []QuizFeedbackDTO `json:"items"`
	Total     int               `json:"total"`
	OpenCount int               `json:"openCount"`
}

// QuizAnnotationDTO is one anchored note on a question's rendered field
// (quiz_question_annotations). The anchor is (field, line, startRune, endRune) inside anchorKey
// plus the quote and the tail that follow it, so a re-rendered stem can re-find its note instead
// of silently attaching it to the wrong words.
//
// This type and the table behind it are the contract Wave 1B's /annotations routes are written
// against; the service methods live with the routes that own them.
//
// QuizAnnotationDTO 是题目某个渲染字段上的一条锚定批注（quiz_question_annotations）。锚点是
// anchorKey 内的 (field, line, startRune, endRune) 加上紧随其后的 quote 与 tail，因此题干重新渲染后
// 仍能找到自己的批注，而不是悄悄挂到错误的字上。
//
// 这个类型与它背后的表正是 Wave 1B 的 /annotations 路由所要对接的契约；服务方法随拥有这些路由的
// 文件一起实现。
type QuizAnnotationDTO struct {
	ID        int64  `json:"id"`
	AnchorKey string `json:"anchorKey"`
	QID       string `json:"qid,omitempty"`
	GroupKey  string `json:"groupKey,omitempty"`
	Field     string `json:"field"`
	Line      int    `json:"line"`
	StartRune int    `json:"startRune"`
	EndRune   int    `json:"endRune"`
	Quote     string `json:"quote"`
	Tail      string `json:"tail,omitempty"`
	Color     string `json:"color"`
	Note      string `json:"note"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

// QuizAnnotationUpsertReq creates (ID == 0) or updates one annotation.
//
// QuizAnnotationUpsertReq 新建（ID == 0）或更新一条批注。
type QuizAnnotationUpsertReq struct {
	ID        int64  `json:"id,omitempty"`
	AnchorKey string `json:"anchorKey"`
	QID       string `json:"qid,omitempty"`
	GroupKey  string `json:"groupKey,omitempty"`
	Field     string `json:"field"`
	Line      int    `json:"line,omitempty"`
	StartRune int    `json:"startRune,omitempty"`
	EndRune   int    `json:"endRune,omitempty"`
	Quote     string `json:"quote,omitempty"`
	Tail      string `json:"tail,omitempty"`
	Color     string `json:"color,omitempty"`
	Note      string `json:"note,omitempty"`
}

// QuizAnnotationsResp is every annotation anchored on one key.
//
// QuizAnnotationsResp 是锚定在同一个键上的全部批注。
type QuizAnnotationsResp struct {
	AnchorKey string              `json:"anchorKey"`
	Items     []QuizAnnotationDTO `json:"items"`
}
