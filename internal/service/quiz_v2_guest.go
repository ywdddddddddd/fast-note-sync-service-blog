package service

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/haierkeys/fast-note-sync-service/internal/dto"
)

// QuizGuestAllowedBanks 是游客模式允许访问的公开题库白名单。
// 后续若开放新题库，只需在此处增加一行。
var QuizGuestAllowedBanks = []string{"kaoyan", "practitioner"}

// ErrGuestForbidden 在请求访问非白名单题库或题目时返回。
var ErrGuestForbidden = errors.New("guest: bank not allowed")

const (
	qv2GuestDefaultQueueSize = 20
	qv2GuestMaxQueueSize     = 100
	qv2GuestMaxExclude       = 100
	qv2GuestMaxFetchCards    = 100
	qv2GuestGroupSoftExtra   = 8
	qv2GuestImportMaxItems   = 50000
	qv2GuestMaxElapsedMs     = int64(300000)
	qv2GuestMaxCounter       = 100000
	qv2GuestMaxUnix          = int64(4102444800) // 2100-01-01T00:00:00Z，避免加减 10 年溢出
	qv2GuestMaxNoteBytes     = 20000
	qv2GuestProfileID        = "guest"
)

// IsQuizGuestAllowedBank 校验题库键是否在游客白名单内。
func IsQuizGuestAllowedBank(bank string) bool {
	b := strings.TrimSpace(bank)
	for _, allowed := range QuizGuestAllowedBanks {
		if b == allowed {
			return true
		}
	}
	return false
}

// ── 纯函数判分与调度核心（SubmitAnswer 与 GuestEvalAnswer 共用） ────────────────────────

type qv2EvalClass struct {
	Mode        string
	Action      string
	Objective   bool
	NeedsRating bool
	Learned     bool
	Correct     bool
	Grade       int
	Rating      int
}

// qv2EvalClassify 负责题型判定、主观未评分识别与动作/评分归一化，不触碰任何 DB。
func qv2EvalClassify(q *qv2QuestionRow, choice, rawMode, rawAction string, rawRating int) qv2EvalClass {
	rating := rawRating
	if rating < FSRSRatingAgain || rating > FSRSRatingMastered {
		rating = 0
	}
	action := strings.ToLower(strings.TrimSpace(rawAction))
	mode := strings.ToLower(strings.TrimSpace(rawMode))
	recite := mode == "recite"
	objective := !recite && !qv2IsSubjective(q.QMode, q.TypeStr)

	if !objective && action == "" && rating == 0 {
		return qv2EvalClass{
			Mode:        mode,
			Action:      action,
			Objective:   false,
			NeedsRating: true,
		}
	}

	var correct bool
	var grade int
	learned := action == "learned"
	switch action {
	case "learned":
		correct = true
		grade = GradeGood
		rating = FSRSRatingGood
	case "dont_know":
		correct = false
		grade = GradeAgain
		rating = FSRSRatingAgain
	case "partial":
		correct = false
		grade = GradePartial
		rating = FSRSRatingHard
	default:
		action = ""
		if objective {
			correct = qv2JudgeChoice(q.TypeStr, q.Answer, choice)
			if rating == 0 {
				if correct {
					rating = FSRSRatingGood
				} else {
					rating = FSRSRatingAgain
				}
			}
		} else {
			if rating == 0 {
				rating = FSRSRatingGood
			}
			correct = rating >= FSRSRatingGood
		}
		grade = qv2GradeFromRating(rating)
	}

	return qv2EvalClass{
		Mode:      mode,
		Action:    action,
		Objective: objective,
		Learned:   learned,
		Correct:   correct,
		Grade:     grade,
		Rating:    rating,
	}
}

// qv2EvalQuickSlashCandidate 判断本次作答是否满足快斩毕业候选条件（不含防作弊 paused）。
func qv2EvalQuickSlashCandidate(q *qv2QuestionRow, mode, action string, isFlashback bool,
	prefs qv2SchedulePrefs, attemptCount int, cardExisted, correct bool, rawElapsedMs int64) bool {
	return prefs.QuickSlashEnabled &&
		(mode == "plan" || mode == "chapter") &&
		!isFlashback && action == "" &&
		q.QMode >= QuizQModeSingle && q.QMode <= QuizQModeJudge &&
		!qv2IsSubjective(q.QMode, q.TypeStr) &&
		attemptCount == 0 && !cardExisted &&
		correct && rawElapsedMs >= qv2VeryFastMs && rawElapsedMs <= 5000
}

type qv2EvalAnswerInput struct {
	ProfileID    string
	QID          string
	Question     *qv2QuestionRow
	Choice       string
	Mode         string
	Action       string
	Rating       int
	IsFlashback  bool
	FlashbackSeq int
	ElapsedMs    int64
	Card         FSRSCard
	Day          qv2CardDay
	State        dto.QuizUserStateDTO
	Prefs        qv2SchedulePrefs
	Now          int64
	DayYmd       string
	NextRefresh  int64
	AlgoVersion  int
	SkipTomorrow bool
	GuardFlags   int
	GuardPaused  bool
}

type qv2EvalAnswerOutput struct {
	Class               qv2EvalClass
	Correct             bool
	Grade               int
	Rating              int
	Flags               int
	StoredElapsedMs     int64
	QuickSlashed        bool
	GraduatedByStreak   bool
	NeedsRating         bool
	FlashbackRejected   bool
	FlashbackCapReached bool
	Source              string
	NextCard            FSRSCard
	NextDay             qv2CardDay
	NextState           dto.QuizUserStateDTO
	Trace               ScheduleTraceV2
}

// qv2ScheduleForDayPure 是无服务实例依赖的调度分发纯函数。
func qv2ScheduleForDayPure(algoVersion int, profileID, qid string, card FSRSCard, day qv2CardDay,
	q *qv2QuestionRow, grade, rating int, now, nextRefresh int64, prefs qv2SchedulePrefs,
	st dto.QuizUserStateDTO, isFlashback bool) qv2ScheduleResult {
	if algoVersion == 1 {
		next := qv2ScheduleV1(card, rating, st.LastCorrect, now, nextRefresh, st, isFlashback)
		return qv2ScheduleResult{
			Card: next,
			Day:  day,
			Trace: ScheduleTraceV2{
				TPlanned: lastIntervalDays(card),
				Days:     lastIntervalDays(next),
				H:        fsrs5H(grade),
				Factors:  []string{"v1 应急回滚调度"},
			},
		}
	}
	return FSRSScheduleV2Day(profileID, qid, card, day, grade, now, nextRefresh,
		prefs.RTarget, q.Difficulty, isFlashback, prefs.FuzzEnabled)
}

// qv2EvalAnswerCore 封装判分、action（learned/dont_know/partial）、同日回闪上限/序号校验、
// 快斩、FSRS-5 调度与 CleanStreak 连对毕业，零 DB 依赖，由 SubmitAnswer 与 GuestEvalAnswer 共用。
func qv2EvalAnswerCore(in qv2EvalAnswerInput) qv2EvalAnswerOutput {
	q := in.Question
	cls := qv2EvalClassify(q, in.Choice, in.Mode, in.Action, in.Rating)
	st := in.State
	st.QID = in.QID
	card := in.Card
	day := in.Day

	if cls.NeedsRating {
		return qv2EvalAnswerOutput{
			Class:       cls,
			NeedsRating: true,
			NextCard:    card,
			NextDay:     day,
			NextState:   st,
		}
	}

	cardExisted := qv2CardExists(card)
	qv2RolloverCardDay(&card, &day, in.DayYmd)

	if in.IsFlashback {
		if in.FlashbackSeq > 0 && in.FlashbackSeq != day.FlashbackSeq+1 {
			return qv2EvalAnswerOutput{
				Class:             cls,
				Correct:           cls.Correct,
				Grade:             cls.Grade,
				Rating:            cls.Rating,
				FlashbackRejected: true,
				NextCard:          card,
				NextDay:           day,
				NextState:         st,
			}
		}
		if card.DayReps >= qv2MaxSameDayFlashbacks {
			return qv2EvalAnswerOutput{
				Class:               cls,
				Correct:             cls.Correct,
				Grade:               cls.Grade,
				Rating:              cls.Rating,
				FlashbackRejected:   true,
				FlashbackCapReached: true,
				NextCard:            card,
				NextDay:             day,
				NextState:           st,
			}
		}
	}

	correct := cls.Correct
	grade := cls.Grade
	rating := cls.Rating
	action := cls.Action
	mode := cls.Mode
	learned := cls.Learned

	rawElapsedMs := in.ElapsedMs
	capMs := qv2MaxElapsedMsForType(q)
	quickSlashCandidate := qv2EvalQuickSlashCandidate(q, mode, action, in.IsFlashback,
		in.Prefs, st.AttemptCount, cardExisted, correct, rawElapsedMs)
	flags := in.GuardFlags
	paused := in.GuardPaused
	quickSlash := quickSlashCandidate && !paused
	if quickSlash {
		grade = GradeMastered
		rating = FSRSRatingMastered
		flags |= qv2FlagQuickSlash
	}
	storedElapsedMs := rawElapsedMs
	if rawElapsedMs > capMs {
		storedElapsedMs = capMs
		flags |= qv2FlagElapsedCapped
	}

	now := in.Now
	nextRefresh := in.NextRefresh
	dayYmd := in.DayYmd

	// 同日回闪隔离分支：不抬高 attempt_count / streak_correct / 每日配额。
	if in.IsFlashback {
		st.LastChoice = in.Choice
		st.LastCorrect = correct
		st.UpdatedAt = now
		st.FlashbackCount++
		qv2MarkFirstWrong(&st, grade, now)
		if !correct {
			st.StreakCorrect = 0
			st.IsWrongBook = true
			switch action {
			case "dont_know":
				st.DontKnowCount++
				st.Status = QuizStatusWrong
			case "partial":
				st.PartialCount++
				st.Status = QuizStatusFuzzy
			default:
				if grade == GradeGuess {
					st.Status = QuizStatusFuzzy
				} else {
					st.Status = QuizStatusWrong
				}
			}
		}
		if grade == GradeAgain {
			st.CleanStreak = 0
			st.LastCleanAt = 0
			st.GraduatedReason = ""
		}
		res := qv2ScheduleForDayPure(in.AlgoVersion, in.ProfileID, in.QID, card, day, q, grade, rating,
			now, nextRefresh, in.Prefs, st, true)
		if learned {
			res = qv2LearnedDay(res, dayYmd)
			qv2CapStabilityForDay(&res.Card, card.StabilityBeforeDay, in.Prefs.RTarget, nextRefresh)
			st.IsWrongBook = false
			st.Status = QuizStatusMastered
			st.GraduatedReason = ""
			flags |= qv2FlagUserKnownSkip
		}
		nextCard, nextDay, trace := res.Card, res.Day, res.Trace
		if nextCard.DueAt <= now {
			nextCard.DueAt = nextRefresh
			nextCard.LastInterval = 1
		}
		nextCard.DayYmd = dayYmd
		nextCard.Explain = trace.Factors
		source := "flashback"
		if learned {
			source = "learned"
		}
		return qv2EvalAnswerOutput{
			Class:               cls,
			Correct:             correct,
			Grade:               grade,
			Rating:              rating,
			Flags:               flags,
			StoredElapsedMs:     storedElapsedMs,
			FlashbackCapReached: res.FlashbackCapReached,
			Source:              source,
			NextCard:            nextCard,
			NextDay:             nextDay,
			NextState:           st,
			Trace:               trace,
		}
	}

	// 常规作答分支
	cleanAnswer := correct && action == "" && grade >= GradeGood
	firstAttempt := st.AttemptCount == 0
	st.AttemptCount++
	st.LastChoice = in.Choice
	st.LastCorrect = correct
	st.UpdatedAt = now
	switch action {
	case "dont_know":
		st.DontKnowCount++
	case "partial":
		st.PartialCount++
	}
	switch {
	case correct && grade >= GradeGood:
		st.Status = QuizStatusMastered
		st.StreakCorrect++
		st.IsWrongBook = false
	case grade == GradeGuess || grade == GradePartial:
		st.Status = QuizStatusFuzzy
		st.StreakCorrect = 0
		st.IsWrongBook = true
		if !correct {
			st.WrongCount++
		}
	default:
		st.Status = QuizStatusWrong
		st.StreakCorrect = 0
		st.WrongCount++
		st.IsWrongBook = true
	}
	if correct && grade >= GradeGood {
		if st.StreakCorrect > st.BestStreak {
			st.BestStreak = st.StreakCorrect
		}
		st.LastStreakDay = dayYmd
	}
	if quickSlash {
		st.DirectMasterCount++
		st.GraduatedReason = "quick"
	}
	qv2MarkFirstWrong(&st, grade, now)

	if correct && grade == GradeGood && firstAttempt && in.SkipTomorrow {
		grade = GradeEasy
		rating = FSRSRatingEasy
	}

	if !quickSlash {
		if cleanAnswer {
			if (mode == "plan" || mode == "chapter") && storedElapsedMs >= qv2FastAnswerMs {
				if st.LastCleanAt == 0 || now-st.LastCleanAt >= 2*fsrsDaySeconds {
					st.CleanStreak++
					st.LastCleanAt = now
				}
			}
		} else {
			st.CleanStreak = 0
			st.LastCleanAt = 0
		}
	}

	res := qv2ScheduleForDayPure(in.AlgoVersion, in.ProfileID, in.QID, card, day, q, grade, rating,
		now, nextRefresh, in.Prefs, st, false)
	if learned {
		res = qv2LearnedDay(res, dayYmd)
		qv2CapStabilityForDay(&res.Card, card.StabilityBeforeDay, in.Prefs.RTarget, nextRefresh)
		if res.Card.DueAt <= now {
			res.Card.DueAt = nextRefresh
			res.Card.LastInterval = 1
		}
		flags |= qv2FlagUserKnownSkip
		st.IsWrongBook = false
		st.Status = QuizStatusMastered
		st.GraduatedReason = ""
	}
	nextCard, nextDay, trace := res.Card, res.Day, res.Trace
	if quickSlash {
		nextCard.State = FSRSStateReview
		nextCard.Stability = fsrs5MaxS
		nextCard.DueAt = now + int64(fsrs5MaxS)*fsrsDaySeconds
		nextCard.LastInterval = int(fsrs5MaxS)
		nextCard.Grade = GradeMastered
		nextCard.FuzzPct = 0
		nextCard.GraduatedReason = "quick"
		st.GraduatedReason = "quick"
		st.Status = QuizStatusMastered
		st.IsWrongBook = false
	}

	graduatedByStreak := false
	if !quickSlash && cleanAnswer && (mode == "plan" || mode == "chapter") && storedElapsedMs >= qv2FastAnswerMs &&
		st.CleanStreak >= in.Prefs.MasterStreak && nextCard.Stability >= 7.0 {
		if paused {
			flags |= qv2FlagGraduationPaused
		} else {
			nextCard.Stability = fsrs5MaxS
			nextCard.DueAt = now + int64(fsrs5MaxS)*fsrsDaySeconds
			nextCard.State = FSRSStateReview
			nextCard.Grade = GradeMastered
			nextCard.LastInterval = int(fsrs5MaxS)
			nextCard.FuzzPct = 0
			nextCard.GraduatedReason = "streak"
			st.GraduatedReason = "streak"
			st.Status = QuizStatusMastered
			st.IsWrongBook = false
			graduatedByStreak = true
		}
	}

	nextCard.DayYmd = dayYmd
	nextCard.Explain = trace.Factors
	source := "answer"
	if learned {
		source = "learned"
	}
	return qv2EvalAnswerOutput{
		Class:               cls,
		Correct:             correct,
		Grade:               grade,
		Rating:              rating,
		Flags:               flags,
		StoredElapsedMs:     storedElapsedMs,
		QuickSlashed:        quickSlash,
		GraduatedByStreak:   graduatedByStreak,
		FlashbackCapReached: res.FlashbackCapReached,
		Source:              source,
		NextCard:            nextCard,
		NextDay:             nextDay,
		NextState:           st,
		Trace:               trace,
	}
}

// ── 外部输入消毒与转换 ────────────────────────────────────────────────────────────────────

func qv2ClampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func qv2SanitizeFloat(v, lo, hi, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fallback
	}
	return fsrsClamp(v, lo, hi)
}

func qv2SanitizeYmd(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) != len(qv2DayLayout) {
		return ""
	}
	if _, err := time.Parse(qv2DayLayout, s); err != nil {
		return ""
	}
	return s
}

func qv2TruncateBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}

func qv2SanitizeDifficulty(v float64, exists bool) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		if exists {
			return 5.0
		}
		return 0
	}
	if v == 0 && !exists {
		return 0
	}
	return fsrsClamp(v, 1.0, 10.0)
}

// qv2SanitizeGuestCard 对游客传入的卡片做 NaN/Inf 拦截与区间夹取。
func qv2SanitizeGuestCard(in *dto.QuizGuestCardDTO) (FSRSCard, qv2CardDay) {
	if in == nil {
		return FSRSCard{}, qv2CardDay{}
	}
	state := qv2ClampInt(in.State, FSRSStateNew, FSRSStateRelearning)
	stability := qv2SanitizeFloat(in.Stability, 0, fsrs5MaxS, 0)
	reps := qv2ClampInt(in.Reps, 0, qv2GuestMaxCounter)
	lastReviewAt := qv2ClampInt64(in.LastReviewAt, 0, qv2GuestMaxUnix)
	exists := state != FSRSStateNew || reps > 0 || lastReviewAt > 0 || stability > 0

	card := FSRSCard{
		State:              state,
		Stability:          stability,
		Difficulty:         qv2SanitizeDifficulty(in.Difficulty, exists),
		Reps:               reps,
		Lapses:             qv2ClampInt(in.Lapses, 0, qv2GuestMaxCounter),
		DueAt:              qv2ClampInt64(in.DueAt, 0, qv2GuestMaxUnix),
		LastReviewAt:       lastReviewAt,
		Grade:              qv2ClampInt(in.Grade, 0, 6),
		DayReps:            qv2ClampInt(in.DayReps, 0, 1000),
		DayRecovered:       qv2ClampInt(in.DayRecovered, 0, 1000),
		DayYmd:             qv2SanitizeYmd(in.DayYmd),
		DayFailed:          qv2ClampInt(in.DayFailed, 0, 1000),
		LastInterval:       qv2ClampInt(in.LastInterval, 0, 36500),
		OverdueDays:        qv2ClampInt(in.OverdueDays, 0, 36500),
		FuzzPct:            qv2SanitizeFloat(in.FuzzPct, -0.25, 0.25, 0),
		LastR:              qv2SanitizeFloat(in.LastR, 0, 10, 0),
		LastH:              qv2SanitizeFloat(in.LastH, 0, 10, 0),
		AlgoVer:            qv2ClampInt(in.AlgoVer, 0, 10),
		StabilityBeforeDay: qv2SanitizeFloat(in.StabilityBeforeDay, 0, fsrs5MaxS, 0),
	}
	day := qv2CardDay{
		DayStreak:       qv2ClampInt(in.DayStreak, 0, 10),
		DayDDrop:        qv2SanitizeFloat(in.DayDDrop, 0, qv2DayDDropCap, 0),
		FlashbackSeq:    qv2ClampInt(in.FlashbackSeq, 0, 100),
		WrongClearedYmd: qv2SanitizeYmd(in.WrongClearedYmd),
	}
	return card, day
}

// qv2SanitizeGuestState 对游客传入的单题状态做字段夹取，并强制使用经核验的 qid。
func qv2SanitizeGuestState(qid string, in *dto.QuizGuestStateDTO) dto.QuizUserStateDTO {
	if in == nil {
		return dto.QuizUserStateDTO{QID: qid}
	}
	return dto.QuizUserStateDTO{
		QID:               qid,
		Status:            qv2ClampInt(in.Status, QuizStatusUndone, QuizStatusWrong),
		LastChoice:        qv2TruncateBytes(strings.TrimSpace(in.LastChoice), 64),
		LastCorrect:       in.LastCorrect,
		AttemptCount:      qv2ClampInt(in.AttemptCount, 0, qv2GuestMaxCounter),
		WrongCount:        qv2ClampInt(in.WrongCount, 0, qv2GuestMaxCounter),
		StreakCorrect:     qv2ClampInt(in.StreakCorrect, 0, qv2GuestMaxCounter),
		DontKnowCount:     qv2ClampInt(in.DontKnowCount, 0, qv2GuestMaxCounter),
		PartialCount:      qv2ClampInt(in.PartialCount, 0, qv2GuestMaxCounter),
		GuessedCount:      qv2ClampInt(in.GuessedCount, 0, qv2GuestMaxCounter),
		DirectMasterCount: qv2ClampInt(in.DirectMasterCount, 0, qv2GuestMaxCounter),
		IsWrongBook:       in.IsWrongBook,
		IsFavorite:        in.IsFavorite,
		IsDup:             qv2ClampInt(in.IsDup, -1, 1),
		DupOf:             qv2TruncateBytes(strings.TrimSpace(in.DupOf), 128),
		NoteText:          qv2TruncateBytes(in.NoteText, qv2GuestMaxNoteBytes),
		UpdatedAt:         qv2ClampInt64(in.UpdatedAt, 0, qv2GuestMaxUnix),
		BestStreak:        qv2ClampInt(in.BestStreak, 0, qv2GuestMaxCounter),
		LastStreakDay:     qv2SanitizeYmd(in.LastStreakDay),
		GraduatedReason:   qv2TruncateBytes(strings.TrimSpace(in.GraduatedReason), 32),
		CleanStreak:       qv2ClampInt(in.CleanStreak, 0, qv2GuestMaxCounter),
		LastCleanAt:       qv2ClampInt64(in.LastCleanAt, 0, qv2GuestMaxUnix),
		MisclickCount:     qv2ClampInt(in.MisclickCount, 0, qv2GuestMaxCounter),
		FirstWrongAt:      qv2ClampInt64(in.FirstWrongAt, 0, qv2GuestMaxUnix),
		FirstWrongGrade:   qv2ClampInt(in.FirstWrongGrade, 0, 6),
		FlashbackCount:    qv2ClampInt(in.FlashbackCount, 0, qv2GuestMaxCounter),
	}
}

func qv2GuestLoadLocation(tz string) *time.Location {
	if name := strings.TrimSpace(tz); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

// qv2GuestStudyDayBounds 计算游客学习日边界；refreshHour 夹取 0..23，空/非法时区回退 time.Local。
func qv2GuestStudyDayBounds(nowUnix int64, refreshHour int, tz string) (dayYmd string, dayStart int64, nextRefresh int64) {
	refreshHour = qv2ClampInt(refreshHour, 0, 23)
	loc := qv2GuestLoadLocation(tz)
	t := time.Unix(nowUnix, 0).In(loc)
	shifted := t.Add(-time.Duration(refreshHour) * time.Hour)
	dayYmd = shifted.Format(qv2DayLayout)
	dayStart = time.Date(shifted.Year(), shifted.Month(), shifted.Day(), refreshHour, 0, 0, 0, loc).Unix()
	nextRefresh = time.Date(shifted.Year(), shifted.Month(), shifted.Day()+1, refreshHour, 0, 0, 0, loc).Unix()
	return dayYmd, dayStart, nextRefresh
}

// qv2SanitizeGuestPrefs 对游客传入的调度偏好做安全消毒与默认值回填。
func qv2SanitizeGuestPrefs(in *dto.QuizGuestEvalPrefsDTO) qv2SchedulePrefs {
	out := qv2SchedulePrefs{
		RefreshHour:       2,
		MasterStreak:      4,
		RTarget:           0.90,
		FuzzEnabled:       true,
		Timezone:          "",
		QuickSlashEnabled: false,
	}
	if in == nil {
		return out
	}
	if in.RefreshHour != nil {
		out.RefreshHour = qv2ClampInt(*in.RefreshHour, 0, 23)
	}
	if in.MasterStreakAfterWrong != 0 {
		out.MasterStreak = qv2ClampInt(in.MasterStreakAfterWrong, 2, 10)
	}
	if !math.IsNaN(in.RTarget) && !math.IsInf(in.RTarget, 0) && in.RTarget != 0 {
		out.RTarget = fsrsClamp(in.RTarget, 0.70, 0.98)
	}
	out.FuzzEnabled = in.FuzzEnabled == nil || *in.FuzzEnabled
	out.QuickSlashEnabled = in.QuickSlashEnabled
	if name := strings.TrimSpace(in.Timezone); name != "" {
		if _, err := time.LoadLocation(name); err == nil {
			out.Timezone = name
		}
	}
	return out
}

func qv2CardToGuestDTO(c FSRSCard, day qv2CardDay) dto.QuizGuestCardDTO {
	return dto.QuizGuestCardDTO{
		State:              c.State,
		Stability:          qv2Round2(c.Stability),
		Difficulty:         qv2Round2(c.Difficulty),
		Reps:               c.Reps,
		Lapses:             c.Lapses,
		DueAt:              c.DueAt,
		LastReviewAt:       c.LastReviewAt,
		Grade:              c.Grade,
		DayReps:            c.DayReps,
		DayRecovered:       c.DayRecovered,
		DayYmd:             c.DayYmd,
		DayFailed:          c.DayFailed,
		LastInterval:       c.LastInterval,
		OverdueDays:        c.OverdueDays,
		FuzzPct:            qv2Round2(c.FuzzPct),
		LastR:              qv2Round2(c.LastR),
		LastH:              qv2Round2(c.LastH),
		AlgoVer:            c.AlgoVer,
		DayStreak:          day.DayStreak,
		DayDDrop:           qv2Round2(day.DayDDrop),
		FlashbackSeq:       day.FlashbackSeq,
		WrongClearedYmd:    day.WrongClearedYmd,
		StabilityBeforeDay: qv2Round2(c.StabilityBeforeDay),
	}
}

func qv2StateToGuestDTO(st dto.QuizUserStateDTO, bank, chapter string) dto.QuizGuestStateDTO {
	return dto.QuizGuestStateDTO{
		QID:               st.QID,
		Bank:              bank,
		Chapter:           chapter,
		Status:            st.Status,
		LastChoice:        st.LastChoice,
		LastCorrect:       st.LastCorrect,
		AttemptCount:      st.AttemptCount,
		WrongCount:        st.WrongCount,
		StreakCorrect:     st.StreakCorrect,
		DontKnowCount:     st.DontKnowCount,
		PartialCount:      st.PartialCount,
		GuessedCount:      st.GuessedCount,
		DirectMasterCount: st.DirectMasterCount,
		IsWrongBook:       st.IsWrongBook,
		IsFavorite:        st.IsFavorite,
		IsDup:             st.IsDup,
		DupOf:             st.DupOf,
		NoteText:          st.NoteText,
		UpdatedAt:         st.UpdatedAt,
		BestStreak:        st.BestStreak,
		LastStreakDay:     st.LastStreakDay,
		GraduatedReason:   st.GraduatedReason,
		CleanStreak:       st.CleanStreak,
		LastCleanAt:       st.LastCleanAt,
		MisclickCount:     st.MisclickCount,
		FirstWrongAt:      st.FirstWrongAt,
		FirstWrongGrade:   st.FirstWrongGrade,
		FlashbackCount:    st.FlashbackCount,
	}
}

// qv2StripGuestQuestion 仅清空结构化年份与院校字段，严禁修改题干/解析正文。
func qv2StripGuestQuestion(q *dto.QuizQuestionDTO) {
	q.ExamYear = ""
	q.SchoolName = ""
	q.DupSchools = []string{}
}

// ── 游客游标编解码 ────────────────────────────────────────────────────────────────────────

type qv2GuestCursor struct {
	ChapterID string `json:"ChapterID"`
	SortOrder int    `json:"SortOrder"`
	QID       string `json:"QID"`
}

func qv2EncodeGuestCursor(c qv2GuestCursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func qv2DecodeGuestCursor(raw string) (*qv2GuestCursor, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		data, err = base64.URLEncoding.DecodeString(s)
		if err != nil {
			return nil, err
		}
	}
	var c qv2GuestCursor
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// ── 游客只读与无状态接口（严禁触碰 s.user() / quiz-user.sqlite3） ──────────────────────

// GuestQueue 按 idx_q_chapter 索引顺序做确定性游标分页，遇共用题干组自动收齐兄弟题（软上限 size+8）。
func (s *QuizV2Service) GuestQueue(ctx context.Context, bank, chapterID, cursor string,
	size int, exclude []string) (*dto.QuizGuestQueueResp, error) {
	bank = strings.TrimSpace(bank)
	if !IsQuizGuestAllowedBank(bank) {
		return nil, ErrGuestForbidden
	}
	chapterID = strings.TrimSpace(chapterID)
	if size <= 0 {
		size = qv2GuestDefaultQueueSize
	}
	size = qv2ClampInt(size, 1, qv2GuestMaxQueueSize)

	cur, err := qv2DecodeGuestCursor(cursor)
	if err != nil {
		return nil, fmt.Errorf("guest: invalid cursor: %w", err)
	}

	excludeSet := make(map[string]struct{}, min(len(exclude), qv2GuestMaxExclude))
	for _, raw := range exclude {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, exists := excludeSet[id]; exists {
			continue
		}
		excludeSet[id] = struct{}{}
		if len(excludeSet) >= qv2GuestMaxExclude {
			break
		}
	}

	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}

	softCap := size + qv2GuestGroupSoftExtra
	fetchLimit := softCap + len(excludeSet) + 1

	var query string
	var args []any
	switch {
	case chapterID != "" && cur != nil:
		query = `SELECT ` + qv2QuestionCols + ` FROM quiz_questions
		          WHERE bank_key = ? AND chapter_id = ? AND (sort_order, qid) > (?, ?)
		          ORDER BY chapter_id, sort_order, qid LIMIT ?`
		args = []any{bank, chapterID, cur.SortOrder, cur.QID, fetchLimit}
	case chapterID != "":
		query = `SELECT ` + qv2QuestionCols + ` FROM quiz_questions
		          WHERE bank_key = ? AND chapter_id = ?
		          ORDER BY chapter_id, sort_order, qid LIMIT ?`
		args = []any{bank, chapterID, fetchLimit}
	case cur != nil:
		query = `SELECT ` + qv2QuestionCols + ` FROM quiz_questions
		          WHERE bank_key = ? AND (chapter_id, sort_order, qid) > (?, ?, ?)
		          ORDER BY chapter_id, sort_order, qid LIMIT ?`
		args = []any{bank, cur.ChapterID, cur.SortOrder, cur.QID, fetchLimit}
	default:
		query = `SELECT ` + qv2QuestionCols + ` FROM quiz_questions
		          WHERE bank_key = ?
		          ORDER BY chapter_id, sort_order, qid LIMIT ?`
		args = []any{bank, fetchLimit}
	}

	rows, err := bankDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	selected := make([]qv2QuestionRow, 0, size+qv2GuestGroupSoftExtra)
	hasMore := false
	lastGroup := ""
	for rows.Next() {
		r, scanErr := qv2ScanQuestion(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if !IsQuizGuestAllowedBank(r.BankKey) {
			continue
		}
		if _, skip := excludeSet[r.QID]; skip {
			continue
		}
		if len(selected) < size {
			selected = append(selected, r)
			lastGroup = strings.TrimSpace(r.GroupKey)
			continue
		}
		if lastGroup != "" && strings.TrimSpace(r.GroupKey) == lastGroup && len(selected) < softCap {
			selected = append(selected, r)
			continue
		}
		hasMore = true
		break
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	questions, err := qv2GuestDecorateRows(ctx, bankDB, selected)
	if err != nil {
		return nil, err
	}
	nextCursor := ""
	if len(selected) > 0 {
		last := selected[len(selected)-1]
		nextCursor = qv2EncodeGuestCursor(qv2GuestCursor{
			ChapterID: last.ChapterID,
			SortOrder: last.SortOrder,
			QID:       last.QID,
		})
	}
	return &dto.QuizGuestQueueResp{
		Bank:       bank,
		Questions:  questions,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// GuestFetchCards 批量拉取游客题目卡片（上限 100），严格按题库真实 bank_key 过滤白名单并剥离结构化年份/院校。
func (s *QuizV2Service) GuestFetchCards(ctx context.Context, qids []string) ([]dto.QuizQuestionDTO, error) {
	seen := make(map[string]struct{}, min(len(qids), qv2GuestMaxFetchCards))
	clean := make([]string, 0, min(len(qids), qv2GuestMaxFetchCards))
	for _, raw := range qids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
		if len(clean) >= qv2GuestMaxFetchCards {
			break
		}
	}
	if len(clean) == 0 {
		return []dto.QuizQuestionDTO{}, nil
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}
	rows, err := qv2LoadQuestionsByQIDs(ctx, bankDB, clean)
	if err != nil {
		return nil, err
	}
	allowed := make([]qv2QuestionRow, 0, len(rows))
	for _, r := range rows {
		if !IsQuizGuestAllowedBank(r.BankKey) {
			continue
		}
		allowed = append(allowed, r)
	}
	return qv2GuestDecorateRows(ctx, bankDB, allowed)
}

func qv2GuestDecorateRows(ctx context.Context, bankDB *sql.DB, rows []qv2QuestionRow) ([]dto.QuizQuestionDTO, error) {
	if len(rows) == 0 {
		return []dto.QuizQuestionDTO{}, nil
	}
	seenGroup := make(map[string]struct{}, 8)
	groupKeys := make([]string, 0, 8)
	for _, r := range rows {
		gk := strings.TrimSpace(r.GroupKey)
		if gk == "" {
			continue
		}
		if _, ok := seenGroup[gk]; ok {
			continue
		}
		seenGroup[gk] = struct{}{}
		groupKeys = append(groupKeys, gk)
	}
	groups, err := qv2LoadGroups(ctx, bankDB, groupKeys)
	if err != nil {
		return nil, err
	}
	out := make([]dto.QuizQuestionDTO, 0, len(rows))
	for _, r := range rows {
		q := qv2QuestionDTO(r, groups)
		qv2StripGuestQuestion(&q)
		out = append(out, q)
	}
	return out, nil
}

// GuestGetTree 只读返回白名单公开题库的章节目录树（零用户库接触）。
func (s *QuizV2Service) GuestGetTree(ctx context.Context, bank string) (*dto.QuizGuestTreeResp, error) {
	bank = strings.TrimSpace(bank)
	if !IsQuizGuestAllowedBank(bank) {
		return nil, ErrGuestForbidden
	}
	bankDB, err := s.bank()
	if err != nil {
		return nil, err
	}

	var name string
	var total int
	err = bankDB.QueryRowContext(ctx,
		`SELECT COALESCE(name, ''), COALESCE(question_count, 0)
		   FROM quiz_banks WHERE bank_key = ? LIMIT 1`, bank).
		Scan(&name, &total)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("quiz v2: bank %q not found", bank)
	}
	if err != nil {
		return nil, err
	}

	var nodes []dto.QuizNodeDTO
	rows, err := bankDB.QueryContext(ctx,
		`SELECT node_id, COALESCE(bank_key, ''), COALESCE(parent_id, ''), COALESCE(level, 0),
		        COALESCE(title, ''), COALESCE(sort_order, 0), COALESCE(question_count, 0),
		        COALESCE(identity_id, '')
		   FROM quiz_nodes WHERE bank_key = ?
		  ORDER BY COALESCE(level, 0), COALESCE(sort_order, 0), node_id`, bank)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n dto.QuizNodeDTO
		if err := rows.Scan(&n.NodeID, &n.BankKey, &n.ParentID, &n.Level, &n.Title,
			&n.SortOrder, &n.QuestionCount, &n.IdentityID); err != nil {
			rows.Close()
			return nil, err
		}
		nodes = append(nodes, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		index[n.NodeID] = i
	}
	parentOf := make([]int, len(nodes))
	childOf := make([][]int, len(nodes))
	roots := make([]int, 0, len(nodes))
	for i := range nodes {
		parentOf[i] = -1
		pid := nodes[i].ParentID
		if pid == "" {
			roots = append(roots, i)
			continue
		}
		if pi, ok := index[pid]; ok {
			parentOf[i] = pi
			childOf[pi] = append(childOf[pi], i)
			continue
		}
		roots = append(roots, i)
	}
	byIdentity := make(map[string][]int, len(nodes))
	for i, n := range nodes {
		if id := strings.TrimSpace(n.IdentityID); id != "" {
			byIdentity[id] = append(byIdentity[id], i)
		}
	}
	breakdowns := s.qv2SystemTreeTypeBreakdown(ctx, bankDB, bank, nodes, index, parentOf, byIdentity)
	for i := range nodes {
		if list := breakdowns[nodes[i].NodeID]; len(list) > 0 {
			nodes[i].TypeBreakdown = list
		}
	}

	var build func(i int) dto.QuizNodeDTO
	build = func(i int) dto.QuizNodeDTO {
		n := nodes[i]
		if len(childOf[i]) > 0 {
			n.Children = make([]dto.QuizNodeDTO, 0, len(childOf[i]))
			for _, ci := range childOf[i] {
				n.Children = append(n.Children, build(ci))
			}
		}
		return n
	}
	outNodes := make([]dto.QuizNodeDTO, 0, len(roots))
	for _, ri := range roots {
		outNodes = append(outNodes, build(ri))
	}
	return &dto.QuizGuestTreeResp{
		Bank:  bank,
		Name:  name,
		Total: total,
		Nodes: outNodes,
	}, nil
}

// GuestGetFacets 只读返回白名单公开题库的分面信息，且强制 Years 为空切片（零用户库接触）。
func (s *QuizV2Service) GuestGetFacets(ctx context.Context, bank, subjectID, chapterID string) (*dto.QuizGuestFacetsResp, error) {
	bank = strings.TrimSpace(bank)
	if !IsQuizGuestAllowedBank(bank) {
		return nil, ErrGuestForbidden
	}
	bankDB, idx, gen, err := s.bankAndIndexGen()
	if err != nil {
		return nil, err
	}
	subjectID = strings.TrimSpace(subjectID)
	chapterID = strings.TrimSpace(chapterID)
	key := fmt.Sprintf("guestfacets|%d|%s|%s|%s", gen, bank, subjectID, chapterID)
	val, err := s.sysAggGetOrLoad(ctx, key, gen, qv2SysAggCacheTTL, func(loadCtx context.Context) (any, error) {
		banks := &qv2Banks{sys: bankDB, bankGen: gen}
		wBank := &qv2Where{}
		wBank.add("bank_key = ?", bank)
		subjects, err := qv2QueryFacetGroups(loadCtx, banks, wBank, "subject_id", "subject_name")
		if err != nil {
			return nil, err
		}
		wSubject := wBank.clone()
		qv2NodeFilter(wSubject, "subject_id", subjectID, idx)
		chapters, err := qv2QueryFacetGroups(loadCtx, banks, wSubject, "chapter_id", "chapter_name")
		if err != nil {
			return nil, err
		}
		wAll := wSubject.clone()
		qv2NodeFilter(wAll, "chapter_id", chapterID, idx)
		types, err := s.qv2ScopeTypeBreakdown(loadCtx, banks, wAll)
		if err != nil {
			return nil, err
		}
		return &dto.QuizGuestFacetsResp{
			QuizQuestionFacetsResp: dto.QuizQuestionFacetsResp{
				Subjects: subjects,
				Chapters: chapters,
				Types:    types,
			},
			Years: []string{},
		}, nil
	})
	if err != nil {
		return nil, err
	}
	resp, _ := val.(*dto.QuizGuestFacetsResp)
	if resp == nil {
		return &dto.QuizGuestFacetsResp{
			QuizQuestionFacetsResp: *qv2EmptyQuestionFacets(),
			Years:                  []string{},
		}, nil
	}
	cp := *resp
	cp.Subjects = append([]dto.QuizFacetNodeDTO{}, resp.Subjects...)
	cp.Chapters = append([]dto.QuizFacetNodeDTO{}, resp.Chapters...)
	cp.Types = append([]dto.QuizTypeCountDTO{}, resp.Types...)
	cp.Years = append([]string{}, resp.Years...)
	return &cp, nil
}

// GuestEvalAnswer 无状态执行游客判分与 FSRS-5 调度。
// 严格以 quiz-bank.sqlite3 查出的真实 bank_key 做白名单校验，零用户库读写。
func (s *QuizV2Service) GuestEvalAnswer(ctx context.Context, req dto.QuizGuestEvalReq) (*dto.QuizGuestEvalResp, error) {
	qid := strings.TrimSpace(req.QID)
	if qid == "" {
		return nil, errors.New("quiz v2: qid required")
	}
	q, err := s.qv2BankQuestion(ctx, qid)
	if err != nil {
		return nil, err
	}
	if !IsQuizGuestAllowedBank(q.BankKey) {
		return nil, ErrGuestForbidden
	}

	prefs := qv2SanitizeGuestPrefs(req.Prefs)
	card, day := qv2SanitizeGuestCard(req.Card)
	st := qv2SanitizeGuestState(qid, req.State)
	elapsedMs := qv2ClampInt64(req.ElapsedMs, 0, qv2GuestMaxElapsedMs)
	flashbackSeq := qv2ClampInt(req.FlashbackSeq, 0, 100)
	choice := qv2TruncateBytes(req.Choice, 64)

	now := time.Now().Unix()
	dayYmd, _, nextRefresh := qv2GuestStudyDayBounds(now, prefs.RefreshHour, prefs.Timezone)
	cardExisted := qv2CardExists(card)

	algoVer := 2
	if s.cfg != nil {
		algoVer = s.cfg.EffectiveQuizAlgoVersion()
	}

	out := qv2EvalAnswerCore(qv2EvalAnswerInput{
		ProfileID:    qv2GuestProfileID,
		QID:          qid,
		Question:     q,
		Choice:       choice,
		Mode:         req.Mode,
		Action:       req.Action,
		Rating:       req.Rating,
		IsFlashback:  req.IsFlashback,
		FlashbackSeq: flashbackSeq,
		ElapsedMs:    elapsedMs,
		Card:         card,
		Day:          day,
		State:        st,
		Prefs:        prefs,
		Now:          now,
		DayYmd:       dayYmd,
		NextRefresh:  nextRefresh,
		AlgoVersion:  algoVer,
	})

	if out.NeedsRating {
		return &dto.QuizGuestEvalResp{
			QID:           qid,
			Bank:          q.BankKey,
			CorrectAnswer: q.Answer,
			DayYmd:        dayYmd,
			NextCard:      qv2CardToGuestDTO(out.NextCard, out.NextDay),
			NextState:     qv2StateToGuestDTO(out.NextState, q.BankKey, q.ChapterID),
			NeedsRating:   true,
		}, nil
	}
	if out.FlashbackRejected {
		return &dto.QuizGuestEvalResp{
			QID:                 qid,
			Bank:                q.BankKey,
			CorrectAnswer:       q.Answer,
			DayYmd:              dayYmd,
			NextCard:            qv2CardToGuestDTO(out.NextCard, out.NextDay),
			NextState:           qv2StateToGuestDTO(out.NextState, q.BankKey, q.ChapterID),
			FlashbackRejected:   true,
			FlashbackCapReached: out.FlashbackCapReached,
		}, nil
	}

	label := FormatNextIntervalV2(now, out.NextCard.DueAt, nextRefresh)
	if out.GraduatedByStreak {
		label = fmt.Sprintf("连续答对 %d 次已掌握，不再推送", out.NextState.CleanStreak)
	}
	return &dto.QuizGuestEvalResp{
		QID:                 qid,
		Bank:                q.BankKey,
		Correct:             out.Correct,
		CorrectAnswer:       q.Answer,
		DayYmd:              dayYmd,
		IsNewLearned:        !cardExisted && !req.IsFlashback,
		QuickSlashed:        out.QuickSlashed,
		NextCard:            qv2CardToGuestDTO(out.NextCard, out.NextDay),
		NextState:           qv2StateToGuestDTO(out.NextState, q.BankKey, q.ChapterID),
		FlashbackCapReached: out.FlashbackCapReached,
		NextIntervalDays:    float64(out.NextCard.LastInterval),
		NextIntervalLabel:   label,
	}, nil
}

// ── P2 游客进度导入正式账号 ───────────────────────────────────────────────────────────────

// ImportGuestProgress 将游客本地记忆卡片与状态安全合并进正式账号。
// 护栏：
//   - 单次上限 50,000 张卡片 + 50,000 条状态；
//   - 按 400 一批回查 quiz-bank.sqlite3 真实 bank_key，非白名单或不存在的 qid 计入 RejectedBank 并跳过；
//   - 所有数值经 qv2SanitizeGuestCard / qv2SanitizeGuestState 消毒（防 NaN/Inf）；
//   - 写入 quiz-user.sqlite3 采用 400 条独立事务 + INSERT OR IGNORE，绝不覆盖已有卡片、笔记、批注与 is_dup；
//   - 严禁写入 quiz_profile_daily_stats / quiz_plan_daily_logs / quiz_review_log。
func (s *QuizV2Service) ImportGuestProgress(ctx context.Context, profileID string,
	req dto.QuizGuestImportReq) (*dto.QuizGuestImportResp, error) {
	profileID = strings.TrimSpace(profileID)
	if profileID == "" {
		return nil, errors.New("quiz v2: profile id required")
	}
	if len(req.Cards) > qv2GuestImportMaxItems || len(req.States) > qv2GuestImportMaxItems {
		return nil, fmt.Errorf("guest: import exceeds limit (%d cards / %d states)", qv2GuestImportMaxItems, qv2GuestImportMaxItems)
	}

	resp := &dto.QuizGuestImportResp{}
	if len(req.Cards) == 0 && len(req.States) == 0 {
		return resp, nil
	}

	allQIDSet := make(map[string]struct{}, len(req.Cards)+len(req.States))
	for _, c := range req.Cards {
		if qid := strings.TrimSpace(c.QID); qid != "" {
			allQIDSet[qid] = struct{}{}
		}
	}
	for _, st := range req.States {
		if qid := strings.TrimSpace(st.QID); qid != "" {
			allQIDSet[qid] = struct{}{}
		}
	}

	allowedQIDs := make(map[string]struct{}, len(allQIDSet))
	if len(allQIDSet) > 0 {
		allQIDs := make([]string, 0, len(allQIDSet))
		for qid := range allQIDSet {
			allQIDs = append(allQIDs, qid)
		}
		bankDB, err := s.bank()
		if err != nil {
			return nil, err
		}
		for _, chunk := range qv2Chunks(allQIDs, qv2ChunkSize) {
			rows, err := bankDB.QueryContext(ctx,
				`SELECT qid, COALESCE(bank_key, '') FROM quiz_questions WHERE qid IN `+qv2In(len(chunk)),
				qv2AnyStrings(chunk)...)
			if err != nil {
				return nil, err
			}
			for rows.Next() {
				var qid, bankKey string
				if err := rows.Scan(&qid, &bankKey); err != nil {
					rows.Close()
					return nil, err
				}
				if IsQuizGuestAllowedBank(bankKey) {
					allowedQIDs[qid] = struct{}{}
				}
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return nil, err
			}
			rows.Close()
		}
	}

	type cardItem struct {
		qid  string
		card FSRSCard
		day  qv2CardDay
	}
	validCards := make([]cardItem, 0, len(req.Cards))
	for i := range req.Cards {
		qid := strings.TrimSpace(req.Cards[i].QID)
		if qid == "" {
			resp.SkippedCards++
			continue
		}
		if _, ok := allowedQIDs[qid]; !ok {
			resp.RejectedBank++
			continue
		}
		card, day := qv2SanitizeGuestCard(&req.Cards[i].QuizGuestCardDTO)
		validCards = append(validCards, cardItem{qid: qid, card: card, day: day})
	}

	validStates := make([]dto.QuizUserStateDTO, 0, len(req.States))
	for i := range req.States {
		qid := strings.TrimSpace(req.States[i].QID)
		if qid == "" {
			resp.SkippedStates++
			continue
		}
		if _, ok := allowedQIDs[qid]; !ok {
			resp.RejectedBank++
			continue
		}
		validStates = append(validStates, qv2SanitizeGuestState(qid, &req.States[i]))
	}

	if len(validCards) == 0 && len(validStates) == 0 {
		return resp, nil
	}

	userDB, err := s.writeDB()
	if err != nil {
		return nil, err
	}

	for start := 0; start < len(validCards); start += qv2ChunkSize {
		end := min(start+qv2ChunkSize, len(validCards))
		tx, err := userDB.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		stmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO quiz_srs_cards
			   (profile_id, qid, state, stability, difficulty, reps, lapses, due_at, last_review_at,
			    grade, day_reps, day_recovered, day_ymd, day_failed, last_interval, overdue_days,
			    fuzz_pct, last_r, last_h, algo_ver, stability_before_day,
			    day_streak, day_d_drop, flashback_seq, wrong_cleared_ymd)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		for _, item := range validCards[start:end] {
			c := item.card
			d := item.day
			res, execErr := stmt.ExecContext(ctx,
				profileID, item.qid, c.State, c.Stability, c.Difficulty, c.Reps, c.Lapses,
				c.DueAt, c.LastReviewAt, c.Grade, c.DayReps, c.DayRecovered, c.DayYmd, c.DayFailed,
				c.LastInterval, c.OverdueDays, c.FuzzPct, c.LastR, c.LastH, c.AlgoVer, c.StabilityBeforeDay,
				d.DayStreak, d.DayDDrop, d.FlashbackSeq, d.WrongClearedYmd)
			if execErr != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return nil, execErr
			}
			if n, raErr := res.RowsAffected(); raErr == nil && n > 0 {
				resp.ImportedCards++
			} else {
				resp.SkippedCards++
			}
		}
		if err := stmt.Close(); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		s.bumpProfileVersion(profileID)
	}

	for start := 0; start < len(validStates); start += qv2ChunkSize {
		end := min(start+qv2ChunkSize, len(validStates))
		tx, err := userDB.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		stmt, err := tx.PrepareContext(ctx,
			`INSERT OR IGNORE INTO quiz_user_state
			   (profile_id, qid, status, last_choice, last_correct, attempt_count, wrong_count,
			    streak_correct, dont_know_count, partial_count, guessed_count, direct_master_count,
			    is_wrong_book, is_favorite, note_text, updated_at,
			    best_streak, last_streak_day, graduated_reason, clean_streak, last_clean_at,
			    first_wrong_at, first_wrong_grade, flashback_count, misclick_count, is_dup, dup_of)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		for _, st := range validStates[start:end] {
			res, execErr := stmt.ExecContext(ctx,
				profileID, st.QID, st.Status, st.LastChoice, qv2BoolToInt(st.LastCorrect),
				st.AttemptCount, st.WrongCount, st.StreakCorrect,
				st.DontKnowCount, st.PartialCount, st.GuessedCount, st.DirectMasterCount,
				qv2BoolToInt(st.IsWrongBook), qv2BoolToInt(st.IsFavorite), st.NoteText, st.UpdatedAt,
				st.BestStreak, st.LastStreakDay, st.GraduatedReason, st.CleanStreak, st.LastCleanAt,
				st.FirstWrongAt, st.FirstWrongGrade, st.FlashbackCount, st.MisclickCount, st.IsDup, st.DupOf)
			if execErr != nil {
				_ = stmt.Close()
				_ = tx.Rollback()
				return nil, execErr
			}
			if n, raErr := res.RowsAffected(); raErr == nil && n > 0 {
				resp.ImportedStates++
			} else {
				resp.SkippedStates++
			}
		}
		if err := stmt.Close(); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		s.bumpProfileVersion(profileID)
	}

	return resp, nil
}
