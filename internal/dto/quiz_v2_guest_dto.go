package dto

// 本文件定义游客本地模式的传输契约（DTO）。
// 游客模式仅允许访问白名单公开题库，所有结构化院校/年份字段均在服务端剥离；
// 记忆卡片与学习状态由浏览器本地保存，需要计算或导入时经由本契约往返。

// QuizGuestTreeResp 是游客版题库章节目录树响应（不含院校、年份及用户进度）。
type QuizGuestTreeResp struct {
	Bank  string        `json:"bank"`
	Name  string        `json:"name"`
	Total int           `json:"total"`
	Nodes []QuizNodeDTO `json:"nodes"`
}

// QuizGuestFacetsResp 复用正式版 QuizQuestionFacetsResp，并显式携带恒为空切片的 Years，
// 确保游客端不会展示年份筛选器。
type QuizGuestFacetsResp struct {
	QuizQuestionFacetsResp
	Years []string `json:"years"`
}

// QuizGuestQueueResp 是游客版确定性游标队列响应。
// 保留 Answer / Explanation / RestoreText / OutlineText 以支持游客背题与自查；
// 服务端强制清空 ExamYear / SchoolName / DupSchools。
type QuizGuestQueueResp struct {
	Bank       string            `json:"bank"`
	Questions  []QuizQuestionDTO `json:"questions"`
	NextCursor string            `json:"nextCursor"`
	HasMore    bool              `json:"hasMore"`
}

// QuizGuestCardsFetchReq 按 qid 批量拉取游客题目卡片（单次最多 100 题）。
type QuizGuestCardsFetchReq struct {
	QIDs []string `json:"qids"`
}

// QuizGuestCardDTO 是游客本地持有的 FSRS-5 记忆卡片字段（json camelCase 与正式版对齐）。
type QuizGuestCardDTO struct {
	State              int     `json:"state"`
	Stability          float64 `json:"stability"`
	Difficulty         float64 `json:"difficulty"`
	Reps               int     `json:"reps"`
	Lapses             int     `json:"lapses"`
	DueAt              int64   `json:"dueAt"`
	LastReviewAt       int64   `json:"lastReviewAt"`
	Grade              int     `json:"grade,omitempty"`
	DayReps            int     `json:"dayReps,omitempty"`
	DayRecovered       int     `json:"dayRecovered,omitempty"`
	DayYmd             string  `json:"dayYmd,omitempty"`
	DayFailed          int     `json:"dayFailed,omitempty"`
	LastInterval       int     `json:"lastInterval,omitempty"`
	OverdueDays        int     `json:"overdueDays,omitempty"`
	FuzzPct            float64 `json:"fuzzPct,omitempty"`
	LastR              float64 `json:"lastR,omitempty"`
	LastH              float64 `json:"lastH,omitempty"`
	AlgoVer            int     `json:"algoVer,omitempty"`
	DayStreak          int     `json:"dayStreak,omitempty"`
	DayDDrop           float64 `json:"dayDDrop,omitempty"`
	FlashbackSeq       int     `json:"flashbackSeq,omitempty"`
	WrongClearedYmd    string  `json:"wrongClearedYmd,omitempty"`
	StabilityBeforeDay float64 `json:"stabilityBeforeDay,omitempty"`
}

// QuizGuestStateDTO 是游客本地持有的单题学习状态。
type QuizGuestStateDTO struct {
	QID               string `json:"qid"`
	Bank              string `json:"bank,omitempty"`
	Chapter           string `json:"chapter,omitempty"`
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
	IsDup             int    `json:"isDup,omitempty"`
	DupOf             string `json:"dupOf,omitempty"`
	NoteText          string `json:"noteText"`
	UpdatedAt         int64  `json:"updatedAt"`
	BestStreak        int    `json:"bestStreak"`
	LastStreakDay     string `json:"lastStreakDay,omitempty"`
	GraduatedReason   string `json:"graduatedReason,omitempty"`
	CleanStreak       int    `json:"cleanStreak"`
	LastCleanAt       int64  `json:"lastCleanAt"`
	MisclickCount     int    `json:"misclickCount,omitempty"`
	FirstWrongAt      int64  `json:"firstWrongAt,omitempty"`
	FirstWrongGrade   int    `json:"firstWrongGrade,omitempty"`
	FlashbackCount    int    `json:"flashbackCount,omitempty"`
}

// QuizGuestEvalPrefsDTO 是游客端传入的调度偏好（服务端会消毒并夹取到安全区间）。
type QuizGuestEvalPrefsDTO struct {
	RefreshHour            *int    `json:"refreshHour,omitempty"`
	Timezone               string  `json:"timezone,omitempty"`
	QuickSlashEnabled      bool    `json:"quickSlashEnabled,omitempty"`
	MasterStreakAfterWrong int     `json:"masterStreakAfterWrong,omitempty"`
	RTarget                float64 `json:"rTarget,omitempty"`
	FuzzEnabled            *bool   `json:"fuzzEnabled,omitempty"`
}

// QuizGuestEvalReq 是游客无状态判分与 FSRS-5 调度请求。
type QuizGuestEvalReq struct {
	QID          string                 `json:"qid"`
	Choice       string                 `json:"choice"`
	Mode         string                 `json:"mode"`
	Rating       int                    `json:"rating"`
	Action       string                 `json:"action"`
	IsFlashback  bool                   `json:"isFlashback"`
	FlashbackSeq int                    `json:"flashbackSeq"`
	ElapsedMs    int64                  `json:"elapsedMs"`
	Card         *QuizGuestCardDTO      `json:"card,omitempty"`
	State        *QuizGuestStateDTO     `json:"state,omitempty"`
	Prefs        *QuizGuestEvalPrefsDTO `json:"prefs,omitempty"`
}

// QuizGuestEvalResp 是游客无状态判分与 FSRS-5 调度响应。
type QuizGuestEvalResp struct {
	QID                 string            `json:"qid"`
	Bank                string            `json:"bank"`
	Correct             bool              `json:"correct"`
	CorrectAnswer       string            `json:"correctAnswer"`
	DayYmd              string            `json:"dayYmd"`
	IsNewLearned        bool              `json:"isNewLearned"`
	QuickSlashed        bool              `json:"quickSlashed"`
	NextCard            QuizGuestCardDTO  `json:"nextCard"`
	NextState           QuizGuestStateDTO `json:"nextState"`
	FlashbackRejected   bool              `json:"flashbackRejected,omitempty"`
	NeedsRating         bool              `json:"needsRating,omitempty"`
	FlashbackCapReached bool              `json:"flashbackCapReached,omitempty"`
	NextIntervalDays    float64           `json:"nextIntervalDays"`
	NextIntervalLabel   string            `json:"nextIntervalLabel"`
}

// QuizGuestCardImportDTO 是游客进度导入时的单张记忆卡片条目。
type QuizGuestCardImportDTO struct {
	QID string `json:"qid"`
	QuizGuestCardDTO
}

// QuizGuestImportReq 是将游客本地进度安全导入正式账号的请求。
type QuizGuestImportReq struct {
	Cards  []QuizGuestCardImportDTO `json:"cards"`
	States []QuizGuestStateDTO      `json:"states"`
}

// QuizGuestImportResp 汇总游客进度导入结果（已导入/跳过/因非白名单题库被拒）。
type QuizGuestImportResp struct {
	ImportedCards  int `json:"importedCards"`
	SkippedCards   int `json:"skippedCards"`
	ImportedStates int `json:"importedStates"`
	SkippedStates  int `json:"skippedStates"`
	RejectedBank   int `json:"rejectedBank"`
}
