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
}

// QuizSRSAdjustReq re-grades one card without answering it again ("I actually knew this").
//
// QuizSRSAdjustReq 在不重新作答的情况下重判一张卡片（"其实我会"）。
type QuizSRSAdjustReq struct {
	QID    string `json:"qid"`
	PlanID string `json:"planId"`
	Rating int    `json:"rating"`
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
