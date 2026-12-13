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
}

// QuizNodeDTO is one node of a bank's chapter tree. Children is nested rather than flat so the
// browser can render the tree without rebuilding it.
//
// QuizNodeDTO 是题库章节目录树的一个节点。Children 直接嵌套而不是平铺，
// 浏览器因此无需自己重建树。
type QuizNodeDTO struct {
	NodeID        string        `json:"nodeId"`
	BankKey       string        `json:"bankKey"`
	ParentID      string        `json:"parentId"`
	Title         string        `json:"title"`
	IdentityID    string        `json:"identityId"`
	Level         int           `json:"level"`
	SortOrder     int           `json:"sortOrder"`
	QuestionCount int           `json:"questionCount"`
	DoneCount     int           `json:"doneCount"`
	CorrectCount  int           `json:"correctCount"`
	WrongCount    int           `json:"wrongCount"`
	Children      []QuizNodeDTO `json:"children,omitempty"`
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

	// TotalDueInScope is every card due in the scope, before DailyReview truncates the queue;
	// OverflowDueCount is what is left over for tomorrow, i.e. max(0, TotalDueInScope - remReview).
	// The pair is what lets the home screen say "还有 37 张顺延到明天" instead of hiding the backlog.
	//
	// TotalDueInScope 是范围内全部到期卡片，未经过 DailyReview 截断；OverflowDueCount 是顺延到
	// 明天的数量，即 max(0, TotalDueInScope - remReview)。这一对数字让首页能说「还有 37 张顺延到
	// 明天」，而不是把积压藏起来。
	TotalDueInScope  int `json:"totalDueInScope"`
	OverflowDueCount int `json:"overflowDueCount"`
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
}

// QuizPlanQueueResp is today's queue: how many reviews and new questions it holds, and the
// interleaved questions themselves.
//
// QuizPlanQueueResp 是今日队列：其中有多少复习题与新题，以及穿插好的题目本身。
type QuizPlanQueueResp struct {
	Plan        QuizPlanDTO       `json:"plan"`
	ReviewCount int               `json:"reviewCount"`
	NewCount    int               `json:"newCount"`
	Questions   []QuizQuestionDTO `json:"questions"`
}

// QuizBootstrapDTO is everything the quiz page needs on first paint.
//
// QuizBootstrapDTO 是刷题页首屏需要的全部内容。
type QuizBootstrapDTO struct {
	Available      bool                 `json:"available"`
	GateEnabled    bool                 `json:"gateEnabled"`
	ProfileHint    string               `json:"profileHint"`
	Banks          []QuizBankSummaryDTO `json:"banks"`
	Prefs          QuizUserPrefs        `json:"prefs"`
	Plans          []QuizPlanDTO        `json:"plans"`
	WrongBookCount int                  `json:"wrongBookCount"`
	FavoriteCount  int                  `json:"favoriteCount"`
	TotalDone      int                  `json:"totalDone"`
	TotalCorrect   int                  `json:"totalCorrect"`
	TodayDone      int                  `json:"todayDone"`
	TodayCorrect   int                  `json:"todayCorrect"`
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
}

// QuizSRSAdjustReq re-grades one card without answering it again ("I actually knew this").
//
// QuizSRSAdjustReq 在不重新作答的情况下重判一张卡片（"其实我会"）。
type QuizSRSAdjustReq struct {
	QID    string `json:"qid"`
	PlanID string `json:"planId"`
	Rating int    `json:"rating"`

	// Action is the semantic shortcut the workbench's buttons send: "master", "partial",
	// "guess" or "easy". Rating stays for older clients; when both arrive, Action wins because
	// it carries the reader's intent rather than a number the client derived itself.
	//
	// Action 是工作台按钮发出的语义快捷方式："master"、"partial"、"guess" 或 "easy"。
	// Rating 为旧客户端保留；两者同时到达时以 Action 为准，因为它携带的是读者的意图，
	// 而不是客户端自己推导出的数字。
	Action string `json:"action,omitempty"`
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
}

// QuizExamStartReq assembles a mock exam. Count and DurationMin are clamped server-side.
//
// QuizExamStartReq 组装一次模考。Count 与 DurationMin 由服务端夹取。
type QuizExamStartReq struct {
	Title       string `json:"title"`
	Mode        string `json:"mode"`
	Bank        string `json:"bank"`
	SubjectID   string `json:"subjectId"`
	ChapterID   string `json:"chapterId"`
	QModes      []int  `json:"qModes"`
	Count       int    `json:"count"`
	DurationMin int    `json:"durationMin"`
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
	ID               string  `json:"id"`
	At               int64   `json:"at"`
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
}
