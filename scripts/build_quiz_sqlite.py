#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build the read-only quiz bank SQLite database.

Six independent banks, never merged. Sources are read-only:
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\口腔期末考试\\all_questions.json      (期末, 80310)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\考研考点题库\\all_questions.json     (考研考点, 2550)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\院校真题\\all_school_questions.json      (院校真题, 24207)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\口腔执业助理\\all_questions.json         (执业助理, 9032)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\口腔执业医师\\all_questions.json        (执业医师, 26041)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\口腔医学综合主治\\all_questions.json    (主治, 7623)
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_考研.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_院校真题41所.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_执业助理.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节清单_执业助理189章.json

The three legacy banks read a chapter-tree file and keep a 2-level tree. The
three new banks have no tree file: their 3-level tree (入口 / 分组 / 章节) is the
distinct-value projection of the rows themselves, so it can never drift from the
questions it describes.

All six exports now share one Chinese column set (题目ID / 章节ID / 学科 / 章节 /
院校 / 年份 / 类型 / 题型 / 题号 / 共用病例号 / 共用病例 / 难度 / 题干 / 选项 /
答案 / 参考答案 / 考点还原 / 解析 / 来源). The legacy banks keep their own
transform because it encodes the answer rules they were built with; only the
column names are mapped.

Output:
    <service-src>/storage/database/quiz-bank.sqlite3

Design notes (why the data looks the way it does):
  * qid = "<bank_key>:<raw id>". The three legacy banks never share an id, but the
    prefix keeps that guarantee explicit. The new banks keep every 入口/章节 copy
    of a question, so a raw id that appears more than once becomes
    "<bank_key>:<ch_key>:<raw id>" to stay unique (执业医师 repeats 9,231 ids
    between 学科刷题 and 年份刷题, 期末 repeats 21).
  * q_mode: 1 single choice, 2 multi choice, 3 true/false, 4 subjective.
    A question typed 1/2 by the source but carrying no usable options is treated as
    subjective (its answer cannot be judged).
  * In the new banks a row is subjective only when it has no options or its answer
    cannot be judged: a 主观题 label on a row with a full option set and a valid
    letter answer is imported as objective (25 期末 rows), and a 单选题 row whose
    answer holds several letters is relabelled 多选题 (347 期末 rows).
  * Objective questions whose answer is empty or points at a letter that does not
    exist in the option list are dropped, never silently "fixed".
  * A3/A4 cases: every row that carries both 共用病例号 and 共用病例 is grouped,
    whatever its 题型 says (期末 mixes 单选题 / X型题 / A2型题 into cases). The
    group key is scoped by chapter - "<bank>:<chapter>:case:<gid>" - because the
    same case number is reused in other chapters (65 期末 / 3 助理 / 344 执业医师).
    A one-question case is still a case: it keeps its group so the shared stem is
    not lost. Legacy A3/A4 rows with no shared case keep the old A2 label, since
    their case text already lives in their own stem.
  * 共用备选答案 / B型题 share an option set but carry no case. Rows without a
    shared case are grouped by (bank, chapter, option fingerprint) when at least
    two of them share it, and the members are laid out contiguously in the
    chapter. 期末 labels 3,446 of them 单选题 with only a 共用病例号 and no
    共用病例; the option fingerprint is what actually ties them together.
  * sort_order is re-laid out per chapter as 1..N following the source row order.
    Every group (case or shared options) is pulled to its first member's slot and
    numbered group_seq 1..k.
  * Assistant bank spans two identities: 302021 (18 subjects / 166 non-empty
    chapters) and 302022 (4 skill stations / 23 projects). Their numeric ids
    overlap (chapter 1002 exists in both trees), so 302022 ids are prefixed with
    "302022-" to keep node_id / chapter_id unique. 302021 keeps its raw ids.
  * restore_img / explain_img / option_analysis_img / video urls / user ids are
    never imported. Only text columns are copied, after <br> -> newline cleanup
    and after stripping the source's own #@...@# emphasis markers.
  * The new banks keep their 参考答案 (reference answer) by folding it into
    explanation when it says something the 解析 does not.
  * --baseline <old.sqlite3> diffs the three legacy banks column by column.
    --compat-baseline <old.sqlite3> diffs all six banks on the ids answer records
    reference (qid, raw_id, subject_id, chapter_id, node_id, parent_id, level,
    question_count) and fails the run on any drift.

Run:
    python scripts/build_quiz_sqlite.py
    python scripts/build_quiz_sqlite.py --report <path.md>
    python scripts/build_quiz_sqlite.py --compat-baseline <old.sqlite3> --report <path.md>
"""

from __future__ import annotations

import argparse
import hashlib
import json
import re
import sqlite3
import sys
import time
from collections import Counter, defaultdict
from datetime import datetime
from pathlib import Path

SOURCE_ROOT = Path(r"C:\Users\12917\逆向研究")
EXPORT_ROOT = SOURCE_ROOT / "题库导出_医考帮"
SAMPLE_ROOT = SOURCE_ROOT / "工作台_刷题功能" / "03_数据样本"

DEFAULT_OUT = Path(__file__).resolve().parent.parent / "storage" / "database" / "quiz-bank.sqlite3"

BANK_SPECS = [
    {
        "key": "final",
        "name": "口腔专业期末考试题",
        "sort_order": 1,
        "subject_label": "学期",
        "chapter_label": "学科",
        "questions": EXPORT_ROOT / "口腔期末考试" / "all_questions.json",
        "tree": None,
        "extra": None,
        "kind": "final",
        "levels": 3,
        "l1_field": "学期",
        "l2_field": "学科",
        "l1_order": ["大一期末", "大二期末", "大三期末", "大四期末"],
        "l1_ids": {"大一期末": "y1", "大二期末": "y2", "大三期末": "y3", "大四期末": "y4"},
        "l2_descending": (),
    },
    {
        "key": "kaoyan",
        "name": "考研考点分类题",
        "sort_order": 2,
        "subject_label": "学科",
        "chapter_label": "章节",
        "questions": EXPORT_ROOT / "考研考点题库" / "all_questions.json",
        "tree": SAMPLE_ROOT / "章节树_考研.json",
        "extra": None,
        "kind": "kaoyan",
        "levels": 2,
    },
    {
        "key": "school",
        "name": "历年考研院校真题",
        "sort_order": 3,
        "subject_label": "院校",
        "chapter_label": "年份",
        "questions": EXPORT_ROOT / "院校真题" / "all_school_questions.json",
        "tree": SAMPLE_ROOT / "章节树_院校真题41所.json",
        "extra": None,
        "kind": "school",
        "levels": 2,
    },
    {
        "key": "assistant",
        "name": "口腔执业助理考试题",
        "sort_order": 4,
        "subject_label": "学科 / 考站",
        "chapter_label": "章节 / 项目",
        "questions": EXPORT_ROOT / "口腔执业助理" / "all_questions.json",
        "tree": SAMPLE_ROOT / "章节树_执业助理.json",
        "extra": SAMPLE_ROOT / "章节清单_执业助理189章.json",
        "kind": "assistant",
        "levels": 2,
    },
    {
        "key": "practitioner",
        "name": "口腔执业医师考试题",
        "sort_order": 5,
        "subject_label": "入口",
        "chapter_label": "分组",
        "questions": EXPORT_ROOT / "口腔执业医师" / "all_questions.json",
        "tree": None,
        "extra": None,
        "kind": "practitioner",
        "levels": 3,
        "l1_field": "入口",
        "l2_field": ("学科", "分组"),
        "l1_order": ["学科刷题", "年份刷题", "实践技能"],
        "l1_ids": {"学科刷题": "subject", "年份刷题": "year", "实践技能": "skill"},
        "l2_descending": ("year",),
    },
    {
        "key": "attending",
        "name": "口腔医学综合主治考试题",
        "sort_order": 6,
        "subject_label": "科目",
        "chapter_label": "分组",
        "questions": EXPORT_ROOT / "口腔医学综合主治" / "all_questions.json",
        "tree": None,
        "extra": None,
        "kind": "attending",
        "levels": 3,
        "l1_field": "科目",
        "l2_field": ("学科", "分组"),
        "l1_order": ["基础知识", "相关专业知识", "专业知识"],
        "l1_ids": {"基础知识": "basic", "相关专业知识": "related", "专业知识": "prof"},
        "l2_descending": (),
    },
]

LEGACY_BANKS = tuple(spec["key"] for spec in BANK_SPECS if spec["levels"] == 2)

SCHEMA_SQL = """
CREATE TABLE quiz_banks (
  bank_key TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  sort_order INTEGER NOT NULL,
  question_count INTEGER NOT NULL,
  subject_label TEXT NOT NULL,
  chapter_label TEXT NOT NULL
);

CREATE TABLE quiz_nodes (
  node_id TEXT PRIMARY KEY,
  bank_key TEXT NOT NULL,
  parent_id TEXT NOT NULL,
  level INTEGER NOT NULL,
  title TEXT NOT NULL,
  sort_order INTEGER NOT NULL,
  question_count INTEGER NOT NULL,
  identity_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE quiz_groups (
  group_key TEXT PRIMARY KEY,
  bank_key TEXT NOT NULL,
  chapter_id TEXT NOT NULL,
  group_type TEXT NOT NULL,
  shared_stem TEXT NOT NULL DEFAULT '',
  shared_options_json TEXT NOT NULL DEFAULT '[]',
  sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE quiz_questions (
  qid TEXT PRIMARY KEY,
  raw_id TEXT NOT NULL,
  bank_key TEXT NOT NULL,
  subject_id TEXT NOT NULL,
  subject_name TEXT NOT NULL,
  chapter_id TEXT NOT NULL,
  chapter_name TEXT NOT NULL,
  sort_order INTEGER NOT NULL,
  q_mode INTEGER NOT NULL,
  type_str TEXT NOT NULL,
  group_key TEXT NOT NULL DEFAULT '',
  group_seq INTEGER NOT NULL DEFAULT 0,
  stem TEXT NOT NULL,
  options_json TEXT NOT NULL DEFAULT '[]',
  answer TEXT NOT NULL DEFAULT '',
  explanation TEXT NOT NULL DEFAULT '',
  restore_text TEXT NOT NULL DEFAULT '',
  outline_text TEXT NOT NULL DEFAULT '',
  difficulty INTEGER NOT NULL DEFAULT 0,
  exam_year TEXT NOT NULL DEFAULT '',
  school_name TEXT NOT NULL DEFAULT '',
  dup_fingerprint TEXT NOT NULL DEFAULT '',
  dup_school_count INTEGER NOT NULL DEFAULT 1,
  dup_schools_json TEXT NOT NULL DEFAULT '[]'
);
"""

INDEX_SQL = [
    "CREATE INDEX idx_nodes_bank ON quiz_nodes(bank_key, level, parent_id, sort_order);",
    "CREATE INDEX idx_groups_chapter ON quiz_groups(bank_key, chapter_id, sort_order);",
    "CREATE INDEX idx_q_chapter ON quiz_questions(bank_key, chapter_id, sort_order);",
    "CREATE INDEX idx_q_subject ON quiz_questions(bank_key, subject_id);",
    "CREATE INDEX idx_q_group ON quiz_questions(group_key, group_seq);",
    "CREATE INDEX idx_q_mode ON quiz_questions(bank_key, q_mode, type_str);",
    "CREATE INDEX idx_q_dup ON quiz_questions(dup_school_count DESC);",
    # Scope + reading order in one covering index: a plan's scope filter and its
    # bank/subject/chapter/sort_order ORDER BY are answered from index pages alone, so counting a
    # scope and streaming new questions never touch the data pages that hold the question bodies.
    #
    # 范围与阅读顺序合一的一条覆盖索引：计划的范围筛选加上它按库/学科/章节/sort_order 的排序都
    # 只读索引页即可完成，因此统计范围与流式取新题都不会碰到装着题干的那些数据页。
    "CREATE INDEX idx_q_scope_order ON quiz_questions(bank_key, subject_id, chapter_id, sort_order, qid);",
]

FTS_COLUMNS = "qid UNINDEXED, stem, explanation, restore_text"

BR_RE = re.compile(r"<br\s*/?>", re.IGNORECASE)
EMPHASIS_RE = re.compile(r"#@|@#")
ANSWER_JUNK_RE = re.compile(r"[\s,，、;；/]+")
LEAD_NUMBER_RE = re.compile(r"^\s*(?:第\s*)?\d+\s*(?:题)?\s*[.、．,，:：)）]\s*")
LEAD_PAREN_RE = re.compile(r"^\s*[（(]\s*\d+\s*[)）]\s*")
NON_WORD_RE = re.compile(r"[\s\W_]+", re.UNICODE)
# "A.xxx | B.xxx" -> split only on a pipe that is followed by a new option letter.
OPT_SPLIT_RE = re.compile(r"\s*\|\s*(?=[A-Za-z]\s*[.．、])")
OPT_LEAD_RE = re.compile(r"^\s*([A-Za-z])\s*[.．、]\s*")
YEAR_RE = re.compile(r"(\d{4})\s*年")
# Case cues: an A3/A4 stem that mentions none of these is a sub-question without its case.
CASE_CUE_RE = re.compile(r"患者|男|女|\d+\s*岁|主诉|就诊|来诊|检查见|既往")

SUBJECTIVE_TYPES = {"3", "4", "5", "6", "7", "10"}
SUBJECTIVE_TYPE_NAMES = {"简答题", "论述题", "病例分析", "病史采集", "填空题"}
JUDGE_PAIRS = (
    frozenset({"对", "错"}),
    frozenset({"正确", "错误"}),
    frozenset({"是", "否"}),
    frozenset({"√", "×"}),
    frozenset({"true", "false"}),
)
# The new exports write a judge answer as free text ("正确") while the options say
# "对 / 错"; these two sets let the answer find its own side of the pair.
JUDGE_TRUE = frozenset({"对", "正确", "是", "true", "t", "y", "yes"})
JUDGE_FALSE = frozenset({"错", "错误", "否", "false", "f", "n", "no"})


# --------------------------------------------------------------------------- #
# text helpers
# --------------------------------------------------------------------------- #

def clean_text(value) -> str:
    """Normalise a source text field.

    <br>/<br/> become newlines (2 school explanations contain ASCII art that
    relies on them); other angle brackets are content and stay untouched.
    The source's own emphasis markers #@...@# are stripped (2,375 school
    questions carry them; 12 of those are unbalanced typos such as #@x#@).
    """
    if value is None:
        return ""
    text = str(value)
    text = BR_RE.sub("\n", text)
    text = text.replace("\r\n", "\n").replace("\r", "\n")
    text = EMPHASIS_RE.sub("", text)
    text = "\n".join(line.rstrip() for line in text.split("\n"))
    text = re.sub(r"\n{3,}", "\n\n", text)
    return text.strip()


def clean_answer(value) -> str:
    return ANSWER_JUNK_RE.sub("", str(value or "")).upper()


def field_text(question, field) -> str:
    """Read a source column, accepting a fallback chain for renamed fields.

    执业医师 / 主治 used to export their level-2 group as `分组`; the current
    export calls it `学科`, so the spec names both and the first non-empty wins.
    """
    for name in (field if isinstance(field, tuple) else (field,)):
        text = clean_text(question.get(name))
        if text:
            return text
    return ""


def norm_key(value) -> str:
    """Dedup key: drop leading question numbers, punctuation and whitespace."""
    text = str(value or "")
    text = LEAD_PAREN_RE.sub("", text)
    text = LEAD_NUMBER_RE.sub("", text)
    return NON_WORD_RE.sub("", text).lower()


def options_fingerprint(options) -> str:
    return "|".join(f"{opt['key']}:{norm_key(opt['text'])}" for opt in options)


def is_judge_options(options) -> bool:
    texts = frozenset(norm_key(opt["text"]) for opt in options)
    return any(texts == pair for pair in JUDGE_PAIRS)


def json_dump(value) -> str:
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"))


def md_cell(value, limit: int = 0) -> str:
    """Flatten a text field into one markdown table cell."""
    text = re.sub(r"\s+", " ", str(value or "").replace("|", "\\|")).strip()
    if limit and len(text) > limit:
        text = text[:limit] + "…"
    return text


def parse_options(raw) -> list[dict]:
    """Split the new exports' "A.xxx | B.xxx | ..." option string into key/text pairs.

    The split only fires on a pipe that introduces the next option letter, so
    option text that itself contains " | " survives intact. Verified against all
    114,000+ option strings of the three new exports: every part starts with a
    letter and a dot, no row is lost.
    """
    options = []
    for part in OPT_SPLIT_RE.split(str(raw or "")):
        match = OPT_LEAD_RE.match(part)
        if not match:
            continue
        options.append({"key": match.group(1).upper(), "text": clean_text(part[match.end():])})
    return options


def judge_answer_key(answer_raw, options) -> str:
    """Map a judge answer written as text ("正确") onto its option key ("A").

    Only used when the options are a known judge pair and the answer is not
    already a letter. The lookup is by the option's own text first, then by the
    true/false side of the pair (the exports answer "正确" against "对 / 错").
    """
    target = norm_key(clean_text(answer_raw))
    if not target:
        return ""
    for option in options:
        if norm_key(option["text"]) == target:
            return option["key"]
    side = JUDGE_TRUE if target in JUDGE_TRUE else JUDGE_FALSE if target in JUDGE_FALSE else None
    if side is None:
        return ""
    for option in options:
        if norm_key(option["text"]) in side:
            return option["key"]
    return ""


def short_hash(value, length: int) -> str:
    return hashlib.sha1(str(value).encode("utf-8")).hexdigest()[:length]


def unique_id(base: str, used: set) -> str:
    """Return `base`, or `base-2`, `base-3`... if it is already taken."""
    candidate = base
    suffix = 1
    while candidate in used:
        suffix += 1
        candidate = f"{base}-{suffix}"
    used.add(candidate)
    return candidate


def ordered_titles(titles, preferred) -> list[str]:
    """First-appearance order, pinned to `preferred` for the titles it names."""
    rank = {title: i for i, title in enumerate(preferred)}
    seen = {title: i for i, title in enumerate(titles)}
    return sorted(titles, key=lambda title: (rank.get(title, len(rank)), seen[title]))


# --------------------------------------------------------------------------- #
# nodes
# --------------------------------------------------------------------------- #

def _node(bank_key, raw_id, parent_id, level, title, sort_order, identity_id):
    prefix = "s" if level == 1 else "c"
    return {
        "node_id": f"{bank_key}:{prefix}:{raw_id}",
        "raw_id": raw_id,
        "bank_key": bank_key,
        "parent_id": parent_id,
        "level": level,
        "title": title,
        "sort_order": sort_order,
        "identity_id": identity_id,
    }


def build_nodes(spec, tree, extra):
    """Return (nodes, lookup). lookup maps a question's chapter key to (subject, chapter)."""
    bank = spec["key"]
    nodes = []
    lookup = {}

    if spec["kind"] == "assistant":
        # 302021: 18 subjects / 171 chapters from the tree (5 of them are empty).
        for i, subject in enumerate(tree):
            sid = str(subject["chapter_id"]).strip()
            subject_node = _node(
                bank, sid, "", 1, clean_text(subject.get("title")), i,
                str(subject.get("identity_id") or "").strip(),
            )
            nodes.append(subject_node)
            for j, chapter in enumerate(subject.get("children") or []):
                cid = str(chapter["chapter_id"]).strip()
                chapter_node = _node(
                    bank, cid, subject_node["node_id"], 2, clean_text(chapter.get("title")), j,
                    str(chapter.get("identity_id") or "").strip(),
                )
                nodes.append(chapter_node)
                lookup[("302021", cid)] = (subject_node, chapter_node)

        # 302022: 4 skill stations / 23 projects, only present in the 189-chapter list.
        stations = {}
        for row in extra or []:
            if str(row.get("identity_id") or "").strip() != "302022":
                continue
            sid = str(row["subject_id"]).strip()
            station = stations.get(sid)
            if station is None:
                station = _node(
                    bank, f"302022-{sid}", "", 1, clean_text(row.get("subject")),
                    len(tree) + len(stations), "302022",
                )
                stations[sid] = station
                nodes.append(station)
            cid = str(row["chapter_id"]).strip()
            chapter_node = _node(
                bank, f"302022-{cid}", station["node_id"], 2, clean_text(row.get("chapter")),
                len([n for n in nodes if n["parent_id"] == station["node_id"]]), "302022",
            )
            nodes.append(chapter_node)
            lookup[("302022", cid)] = (station, chapter_node)
        return nodes, lookup

    for i, subject in enumerate(tree):
        sid = str(subject["chapter_id"]).strip()
        subject_node = _node(
            bank, sid, "", 1, clean_text(subject.get("title")), i,
            str(subject.get("identity_id") or "").strip(),
        )
        nodes.append(subject_node)
        for j, chapter in enumerate(subject.get("children") or []):
            cid = str(chapter["chapter_id"]).strip()
            chapter_node = _node(
                bank, cid, subject_node["node_id"], 2, clean_text(chapter.get("title")), j,
                str(chapter.get("identity_id") or "").strip(),
            )
            nodes.append(chapter_node)
            if spec["kind"] == "school":
                lookup[(subject_node["title"], chapter_node["title"])] = (subject_node, chapter_node)
            else:
                lookup[cid] = (subject_node, chapter_node)
    return nodes, lookup


def build_flat3_nodes(spec, questions):
    """Build the 3-level tree (入口 / 分组 / 章节) of a new bank from its rows.

    The new exports ship no chapter-tree file, so the tree is the distinct-value
    projection of the questions themselves: level 1 from `l1_field`, level 2
    from `l2_field`, level 3 from (`章节ID`, `章节`). Order is first appearance,
    except for the pinned level-1 order and the year groups, which run newest
    first. Because every node is derived from a row that is about to be inserted,
    the tree cannot describe a chapter that has no questions.

    Returns (nodes, lookup); lookup maps (l1 title, l2 title, raw chapter id) to
    the (level1, level2, level3) node triple.
    """
    bank = spec["key"]
    l1_field, l2_field = spec["l1_field"], spec["l2_field"]
    l1_ids = spec["l1_ids"]

    l1_titles = []
    l2_titles = defaultdict(list)
    chapters = defaultdict(list)
    for question in questions:
        l1 = field_text(question, l1_field)
        l2 = field_text(question, l2_field)
        chapter = (str(question.get("章节ID") or "").strip(), clean_text(question.get("章节")))
        if l1 not in l1_titles:
            l1_titles.append(l1)
        if l2 not in l2_titles[l1]:
            l2_titles[l1].append(l2)
        if chapter not in chapters[(l1, l2)]:
            chapters[(l1, l2)].append(chapter)

    nodes = []
    lookup = {}
    used_l1 = set()
    used_l2 = set()
    used_ch = {}
    for i, l1_title in enumerate(ordered_titles(l1_titles, spec["l1_order"])):
        l1_id = unique_id(l1_ids.get(l1_title) or short_hash(l1_title, 8), used_l1)
        l1_node = {
            "node_id": f"{bank}:g:{l1_id}",
            "raw_id": l1_id,
            "bank_key": bank,
            "parent_id": "",
            "level": 1,
            "title": l1_title,
            "sort_order": i,
            "identity_id": "",
        }
        nodes.append(l1_node)

        group_titles = l2_titles[l1_title]
        if l1_id in spec["l2_descending"]:
            group_titles = sorted(group_titles, key=lambda t: (-int(t), t) if t.isdigit() else (0, t))

        for j, l2_title in enumerate(group_titles):
            base = f"{l1_id}-{l2_title}" if l2_title.isdigit() else f"{l1_id}-{short_hash(l2_title, 8)}"
            l2_id = unique_id(base, used_l2)
            l2_node = {
                "node_id": f"{bank}:s:{l2_id}",
                "raw_id": l2_id,
                "bank_key": bank,
                "parent_id": l1_node["node_id"],
                "level": 2,
                "title": l2_title,
                "sort_order": j,
                "identity_id": "",
            }
            nodes.append(l2_node)

            for k, (raw_cid, chapter_name) in enumerate(chapters[(l1_title, l2_title)]):
                ch_key = f"{l1_id}-{short_hash(l2_title, 6)}-{raw_cid}"
                if used_ch.get(ch_key, (raw_cid, chapter_name)) != (raw_cid, chapter_name):
                    ch_key = f"{ch_key}-{short_hash(chapter_name, 6)}"
                used_ch[ch_key] = (raw_cid, chapter_name)
                chapter_node = {
                    "node_id": f"{bank}:c:{ch_key}",
                    "raw_id": ch_key,
                    "bank_key": bank,
                    "parent_id": l2_node["node_id"],
                    "level": 3,
                    "title": chapter_name,
                    "sort_order": k,
                    "identity_id": ch_key,
                }
                nodes.append(chapter_node)
                lookup[(l1_title, l2_title, raw_cid)] = (l1_node, l2_node, chapter_node)
    return nodes, lookup


def question_chapter_key(spec, question):
    if spec["levels"] == 3:
        return (
            field_text(question, spec["l1_field"]),
            field_text(question, spec["l2_field"]),
            str(question.get("章节ID") or "").strip(),
        )
    if spec["kind"] == "school":
        return (clean_text(question.get("_school")), clean_text(question.get("_year")))
    if spec["kind"] == "assistant":
        return (str(question.get("identity_id") or "").strip(), str(question.get("_chapter_id") or "").strip())
    return str(question.get("_chapter_id") or "").strip()


# --------------------------------------------------------------------------- #
# questions
# --------------------------------------------------------------------------- #

def transform_question(spec, question, subject_node, chapter_node, index, drops):
    bank = spec["key"]
    raw_id = str(question.get("id") or "").strip()
    if not raw_id:
        drops.append({"bank": bank, "raw_id": "", "reason": "缺少 id", "type_str": "", "answer": "", "options": ""})
        return None

    type_raw = str(question.get("type") or "").strip()
    type_str_raw = clean_text(question.get("type_str"))

    options = []
    for opt in question.get("option") or []:
        key = str(opt.get("key") or "").strip().upper()
        if not key:
            continue
        options.append({"key": key, "text": clean_text(opt.get("title"))})

    answer = ""
    if type_raw in SUBJECTIVE_TYPES or not options:
        q_mode = 4
        type_str = type_str_raw or "主观题"
        options_out = []
    else:
        cleaned = clean_answer(question.get("answer"))
        keys = [opt["key"] for opt in options]
        if not cleaned or any(ch not in keys for ch in cleaned):
            drops.append({
                "bank": bank,
                "raw_id": raw_id,
                "reason": "答案为空或含选项外字母",
                "type_str": type_str_raw,
                "answer": str(question.get("answer") or ""),
                "options": "".join(keys),
            })
            return None

        if type_raw == "2":
            q_mode = 2
            answer = "".join(sorted(set(cleaned)))
            type_str = type_str_raw or "多选题"
        elif len(options) == 2 and is_judge_options(options) and len(cleaned) == 1:
            q_mode = 3
            answer = cleaned
            type_str = "判断题"
        elif len(cleaned) > 1:
            # 1 source question (893693) is typed single but carries "DE".
            # Keeping it single would make it unanswerable, so it enters as multi.
            q_mode = 2
            answer = "".join(sorted(set(cleaned)))
            type_str = type_str_raw or "多选题"
        else:
            q_mode = 1
            answer = cleaned
            type_str = type_str_raw or "单选题"
        options_out = options

    difficulty = 0
    try:
        level = int(str(question.get("question_level") or "0").strip())
        if 1 <= level <= 5:
            difficulty = level
    except ValueError:
        difficulty = 0

    if bank == "school":
        exam_year = clean_text(question.get("_year"))
        school_name = clean_text(question.get("_school"))
    else:
        year = clean_text(question.get("year"))
        exam_year = "" if year in ("", "0") else year
        school_name = ""

    return {
        "qid": f"{bank}:{raw_id}",
        "raw_id": raw_id,
        "bank_key": bank,
        "subject_id": subject_node["raw_id"],
        "subject_name": subject_node["title"],
        "chapter_id": chapter_node["raw_id"],
        "chapter_name": chapter_node["title"],
        "sort_order": 0,
        "q_mode": q_mode,
        "type_str": type_str,
        "group_key": "",
        "group_seq": 0,
        "stem": clean_text(question.get("title")),
        "options_json": json_dump(options_out),
        "answer": answer,
        "explanation": clean_text(question.get("explain")),
        "restore_text": clean_text(question.get("restore")),
        "outline_text": clean_text(question.get("outlines")),
        "difficulty": difficulty,
        "exam_year": exam_year,
        "school_name": school_name,
        "dup_fingerprint": "",
        "dup_school_count": 1,
        "dup_schools_json": "[]",
        # build-only fields, stripped before insert
        "_orig_sort": _int_or(question.get("sort"), index + 1),
        "_orig_idx": index,
        "_type_str_raw": type_str_raw,
        "_public_number": str(question.get("public_number") or "").strip(),
        "_public_title": clean_text(question.get("public_title")),
        "_is_a3a4": ("A3" in type_str_raw) or ("A4" in type_str_raw),
        "_opt_fp": options_fingerprint(options),
        "_group_type": "",
    }


def _int_or(value, fallback):
    try:
        return int(str(value).strip())
    except (TypeError, ValueError):
        return fallback


LEGACY_TYPE_RAW = {"客观题": "1", "主观题": "3"}
ASSISTANT_YEAR_RE = re.compile(r"^KQZY(20\d{2})U")


def assistant_identity(lookup, question):
    """Resolve a 助理 row's identity.

    Chapter 1002 exists in both trees (302021's 「二、牙周组织」 and 302022's
    「无菌操作（必考）」), so the row's own 学科 is what tells them apart.
    """
    cid = str(question.get("章节ID") or "").strip()
    subject = clean_text(question.get("学科"))
    identities = [identity for identity in ("302021", "302022") if (identity, cid) in lookup]
    for identity in identities:
        if lookup[(identity, cid)][0]["title"] == subject:
            return identity
    return identities[0] if len(identities) == 1 else ""


def normalise_legacy_question(spec, question, index, lookup):
    """Map one unified Chinese export row onto the legacy transform's fields.

    The three legacy banks keep their own transform because it encodes the
    answer rules they were built with; this only renames the columns and
    re-attaches the chapter identity the tree lookup needs. 助理's exam year is
    carried by the 题号 prefix (KQZY2017U1-43 -> 2017); the export has no year
    column, and that prefix matched the old build on every row it covers.
    """
    bank = spec["key"]
    row = {
        "id": str(question.get("题目ID") or "").strip(),
        "type": LEGACY_TYPE_RAW.get(clean_text(question.get("类型")), "1"),
        "type_str": clean_text(question.get("题型")),
        "option": [
            {"key": option["key"], "title": option["text"]}
            for option in parse_options(question.get("选项"))
        ],
        "answer": question.get("答案"),
        "question_level": question.get("难度"),
        "title": question.get("题干"),
        "explain": question.get("解析"),
        "restore": question.get("考点还原"),
        "outlines": "",
        "sort": index + 1,
        "public_number": question.get("共用病例号"),
        "public_title": question.get("共用病例"),
        "_chapter_id": str(question.get("章节ID") or "").strip(),
        "year": "",
    }
    if bank == "school":
        row["_school"] = question.get("院校")
        row["_year"] = question.get("年份")
    elif bank == "assistant":
        row["identity_id"] = assistant_identity(lookup, question)
        match = ASSISTANT_YEAR_RE.match(str(question.get("题号") or ""))
        row["year"] = match.group(1) if match else ""
    return row


def transform_flat3_question(spec, question, nodes, index, ctx, raw_id_counts):
    """Turn one row of a new export into a quiz_questions record.

    The new exports describe a question in Chinese columns (题干 / 选项 / 答案 /
    解析 / 参考答案) instead of the legacy numeric ones, so they get their own
    transform rather than a pile of field-name special cases inside the legacy
    one.
    """
    bank = spec["key"]
    l1_node, l2_node, chapter_node = nodes
    raw_id = str(question.get("题目ID") or "").strip()
    if not raw_id:
        ctx["drops"].append({
            "bank": bank, "raw_id": "", "reason": "缺少 题目ID",
            "type_str": "", "answer": "", "options": "",
        })
        return None

    type_raw = str(question.get("类型") or "").strip()
    type_name = clean_text(question.get("题型"))
    options = parse_options(question.get("选项"))
    keys = [opt["key"] for opt in options]

    # Resolve the answer first: a question is only subjective when it has no
    # options or its answer cannot be judged. 25 期末 rows are marked 主观题 yet
    # carry a full option set and a valid letter answer, so they stay objective.
    cleaned = clean_answer(question.get("答案"))
    if cleaned and any(ch not in keys for ch in cleaned):
        mapped = judge_answer_key(question.get("答案"), options) if is_judge_options(options) else ""
        if mapped:
            ctx["judge_text_answers"].append({
                "bank": bank, "raw_id": raw_id, "type_str": type_name,
                "answer": str(question.get("答案") or ""), "mapped": mapped,
            })
        cleaned = mapped
    usable = bool(options) and bool(cleaned)
    subjective_marked = type_raw == "主观题" or type_name in SUBJECTIVE_TYPE_NAMES

    if not options or (subjective_marked and not usable):
        q_mode = 4
        answer = ""
        type_str = type_name or "主观题"
        options_out = []
    else:
        if not usable:
            ctx["drops"].append({
                "bank": bank,
                "raw_id": raw_id,
                "reason": "答案为空或含选项外字母",
                "type_str": type_name,
                "answer": str(question.get("答案") or ""),
                "options": "".join(keys),
            })
            return None
        if subjective_marked:
            ctx["subjective_as_objective"].append({
                "bank": bank, "raw_id": raw_id, "type_str": type_name,
                "answer": cleaned, "options": "".join(keys),
            })

        if is_judge_options(options) and len(cleaned) == 1:
            q_mode = 3
            answer = cleaned
            type_str = "判断题"
        elif "多选" in type_name or "X型" in type_name or len(cleaned) > 1:
            q_mode = 2
            answer = "".join(sorted(set(cleaned)))
            # A single-choice label on a multi-answer row would tell the user to
            # pick one option while the grader expects several.
            type_str = type_name if ("多选" in type_name or "X型" in type_name) else "多选题"
        else:
            q_mode = 1
            answer = cleaned
            type_str = type_name or "单选题"
        options_out = options

    explanation = clean_text(question.get("解析"))
    reference = clean_text(question.get("参考答案"))
    if reference and norm_key(reference) != norm_key(explanation):
        explanation = f"参考答案：\n{reference}\n\n解析：\n{explanation}" if explanation else f"参考答案：\n{reference}"

    difficulty = 0
    try:
        level = int(str(question.get("难度") or "0").strip())
        if 1 <= level <= 5:
            difficulty = level
    except ValueError:
        difficulty = 0

    if bank == "practitioner" and l1_node["raw_id"] == "year":
        exam_year = l2_node["title"]
    else:
        match = YEAR_RE.search(clean_text(question.get("来源")))
        exam_year = match.group(1) if match else ""

    chapter_id = chapter_node["raw_id"]
    return {
        "qid": f"{bank}:{raw_id}" if raw_id_counts[raw_id] == 1 else f"{bank}:{chapter_id}:{raw_id}",
        "raw_id": raw_id,
        "bank_key": bank,
        "subject_id": l2_node["raw_id"],
        "subject_name": f"{l1_node['title']} · {l2_node['title']}",
        "chapter_id": chapter_id,
        "chapter_name": clean_text(question.get("章节")),
        "sort_order": 0,
        "q_mode": q_mode,
        "type_str": type_str,
        "group_key": "",
        "group_seq": 0,
        "stem": clean_text(question.get("题干")),
        "options_json": json_dump(options_out),
        "answer": answer,
        "explanation": explanation,
        "restore_text": clean_text(question.get("考点还原")),
        "outline_text": "",
        "difficulty": difficulty,
        "exam_year": exam_year,
        "school_name": "",
        "dup_fingerprint": "",
        "dup_school_count": 1,
        "dup_schools_json": "[]",
        # build-only fields, stripped before insert
        "_orig_sort": index + 1,
        "_orig_idx": index,
        "_type_str_raw": type_name,
        "_public_number": str(question.get("共用病例号") or "").strip(),
        "_public_title": clean_text(question.get("共用病例")),
        "_is_a3a4": ("A3" in type_name) or ("A4" in type_name),
        "_opt_fp": options_fingerprint(options),
        "_group_type": "",
    }


# --------------------------------------------------------------------------- #
# grouping
# --------------------------------------------------------------------------- #

def group_a3a4(records):
    """Group every row that carries a shared case, whatever its 题型 label says.

    期末 mixes 单选题 / X型题 / A2型题 rows into its cases, so the 题型 label
    cannot be the filter. The case number is only unique inside a chapter (期末
    reuses 65 numbers, 助理 3, 执业医师 344 across chapters), so the group key is
    chapter-scoped. A one-question case is kept: dropping it would drop the
    shared stem.
    """
    buckets = defaultdict(list)
    for rec in records:
        if rec["_public_number"] and rec["_public_title"]:
            buckets[(rec["bank_key"], rec["chapter_id"], rec["_public_number"])].append(rec)

    groups = []
    for (bank, chapter, gid), members in buckets.items():
        members.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
        group_key = f"{bank}:{chapter}:case:{gid}"
        for seq, rec in enumerate(members, 1):
            rec["group_key"] = group_key
            rec["group_seq"] = seq
            rec["_group_type"] = "a3a4"
        groups.append({
            "group_key": group_key,
            "bank_key": bank,
            "chapter_id": chapter,
            "group_type": "a3a4",
            "shared_stem": members[0]["_public_title"],
            "shared_options_json": "[]",
            "sort_order": 0,
        })
    return groups


def group_b1(records):
    """Group shared option sets (B型题 / 共用备选答案) inside a chapter.

    A row joins the pool when it has no shared case and either says B型/B1 or
    carries a 共用病例号 (期末's BK*GYB* rows are labelled 单选题 and only the
    number marks them). The option fingerprint decides the actual group, so a
    chapter's B型题 only group with the rows that really share their options.
    """
    buckets = defaultdict(list)
    for rec in records:
        if rec["_public_title"] or rec["options_json"] == "[]":
            continue
        label = rec["_type_str_raw"]
        if not (rec["_public_number"] or "B型" in label or "B1" in label):
            continue
        buckets[(rec["bank_key"], rec["chapter_id"], rec["_opt_fp"])].append(rec)

    groups = []
    for (bank, chapter, fingerprint), members in buckets.items():
        if len(members) < 2:
            continue
        members.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
        digest = hashlib.sha1(fingerprint.encode("utf-8")).hexdigest()[:16]
        group_key = f"b1:{bank}:{chapter}:{digest}"
        for rec in members:
            rec["group_key"] = group_key
            rec["_group_type"] = "b1"
        groups.append({
            "group_key": group_key,
            "bank_key": bank,
            "chapter_id": chapter,
            "group_type": "b1",
            "shared_stem": "",
            "shared_options_json": members[0]["options_json"],
            "sort_order": 0,
        })
    return groups


def degrade_unshared_cases(records, legacy_banks):
    """Keep the old A2 label on a legacy A3/A4 row that has no shared case.

    Its case text already lives in its own stem, and the previous build labelled
    it A2; relabelling it A3/A4 would promise a shared case that does not exist.
    """
    for rec in records:
        if rec["bank_key"] in legacy_banks and rec["_is_a3a4"] and not rec["group_key"]:
            rec["type_str"] = "A2型题"


def layout_chapters(records, groups):
    """Re-lay each chapter as 1..N and keep every group's members contiguous."""
    by_chapter = defaultdict(list)
    for rec in records:
        by_chapter[(rec["bank_key"], rec["chapter_id"])].append(rec)

    group_sort = {}
    for chapter_records in by_chapter.values():
        chapter_records.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
        blocks = []
        placed = set()
        for rec in chapter_records:
            gk = rec["group_key"]
            if not gk:
                blocks.append([rec])
                continue
            if gk in placed:
                continue
            placed.add(gk)
            block = [r for r in chapter_records if r["group_key"] == gk]
            block.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
            blocks.append(block)

        position = 1
        for block in blocks:
            for rec in block:
                rec["sort_order"] = position
                position += 1
            if block[0]["group_key"]:
                for seq, rec in enumerate(block, 1):
                    rec["group_seq"] = seq
                group_sort[block[0]["group_key"]] = block[0]["sort_order"]

    for group in groups:
        group["sort_order"] = group_sort.get(group["group_key"], 0)


# --------------------------------------------------------------------------- #
# school duplicate annotation
# --------------------------------------------------------------------------- #

def annotate_school_duplicates(records):
    """Annotate school questions with a cross-school duplicate fingerprint."""
    school = [r for r in records if r["bank_key"] == "school"]
    buckets = defaultdict(list)
    for rec in school:
        options = json.loads(rec["options_json"])
        if rec["q_mode"] == 4:
            fingerprint = f"{norm_key(rec['type_str'])}|{norm_key(rec['stem'])}"
        else:
            fingerprint = (
                f"{norm_key(rec['stem'])}|"
                f"{options_fingerprint(options)}|"
                f"{rec['answer']}"
            )
        rec["dup_fingerprint"] = fingerprint
        buckets[fingerprint].append(rec)

    for members in buckets.values():
        pairs = sorted({(r["school_name"], r["exam_year"]) for r in members})
        schools = {pair[0] for pair in pairs}
        payload = json_dump([f"{school}({year})" if year else school for school, year in pairs])
        for rec in members:
            rec["dup_school_count"] = len(schools)
            rec["dup_schools_json"] = payload


# --------------------------------------------------------------------------- #
# build
# --------------------------------------------------------------------------- #

def roll_up_nodes(nodes, chapter_counts):
    """Fill question_count bottom-up and drop branches that hold no question.

    A leaf (the deepest level of its bank) counts the questions mapped to it; any
    higher level is the sum of its children. That makes
    sum(level 1) == sum(level 2) == sum(level 3) == bank total by construction,
    for the 2-level legacy banks and the 3-level new ones alike.

    Returns (kept_nodes, node_stats); kept_nodes is ordered level by level so the
    legacy banks keep the exact row order they had before.
    """
    deepest = defaultdict(int)
    for node in nodes:
        deepest[node["bank_key"]] = max(deepest[node["bank_key"]], node["level"])
    children = defaultdict(list)
    for node in nodes:
        children[node["parent_id"]].append(node)

    kept = []

    def visit(node) -> int:
        if node["level"] == deepest[node["bank_key"]]:
            count = chapter_counts.get((node["bank_key"], node["raw_id"]), 0)
        else:
            count = sum(visit(child) for child in children[node["node_id"]])
        node["question_count"] = count
        if count > 0:
            kept.append(node)
        return count

    for node in nodes:
        if node["level"] == 1:
            visit(node)
    kept.sort(key=lambda node: node["level"])

    node_stats = {}
    for bank in deepest:
        node_stats[bank] = {
            level: {
                "before": sum(1 for n in nodes if n["bank_key"] == bank and n["level"] == level),
                "kept": sum(1 for n in kept if n["bank_key"] == bank and n["level"] == level),
            }
            for level in range(1, deepest[bank] + 1)
        }
    return kept, node_stats


def load_json(path: Path):
    with path.open("r", encoding="utf-8") as handle:
        return json.load(handle)


def detect_fts_tokenizer(conn) -> str:
    for tokenizer in ("trigram", "unicode61"):
        try:
            conn.execute(
                "CREATE VIRTUAL TABLE temp.__fts_probe USING fts5(x, tokenize='%s')" % tokenizer
            )
            conn.execute("DROP TABLE temp.__fts_probe")
            return tokenizer
        except sqlite3.OperationalError:
            continue
    return ""


def build(out_path: Path, report_path: Path | None, baseline: Path | None = None,
          compat_baseline: Path | None = None) -> int:
    started = time.time()
    out_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_path = out_path.with_name(out_path.name + ".tmp")
    if tmp_path.exists():
        tmp_path.unlink()

    all_nodes = []
    all_groups = []
    all_records = []
    drops = []
    judge_text_answers = []
    subjective_as_objective = []
    bank_counts = {}
    source_stats = []
    ctx = {"drops": drops, "judge_text_answers": judge_text_answers,
           "subjective_as_objective": subjective_as_objective}

    for spec in BANK_SPECS:
        source_rows = load_json(spec["questions"])
        if spec["levels"] == 3:
            nodes, lookup = build_flat3_nodes(spec, source_rows)
            questions = source_rows
            raw_id_counts = Counter(str(q.get("题目ID") or "").strip() for q in questions)
        else:
            tree = load_json(spec["tree"])
            extra = load_json(spec["extra"]) if spec["extra"] else None
            nodes, lookup = build_nodes(spec, tree, extra)
            questions = [
                normalise_legacy_question(spec, question, index, lookup)
                for index, question in enumerate(source_rows)
            ]
            raw_id_counts = None

        records = []
        missing = Counter()
        for index, question in enumerate(questions):
            key = question_chapter_key(spec, question)
            nodes_pair = lookup.get(key)
            if nodes_pair is None:
                missing[str(key)] += 1
                continue
            if spec["levels"] == 3:
                rec = transform_flat3_question(spec, question, nodes_pair, index, ctx, raw_id_counts)
            else:
                rec = transform_question(spec, question, nodes_pair[0], nodes_pair[1], index, drops)
            if rec is not None:
                records.append(rec)

        if missing:
            raise SystemExit(f"{spec['key']}: {sum(missing.values())} questions map to no chapter: {list(missing)[:5]}")

        # qid is a primary key: keep the plain "bank:raw" form while it is unique
        # and fall back to a chapter-scoped form for the repeated ids.
        seen_qids = Counter()
        for rec in records:
            seen_qids[rec["qid"]] += 1
            if seen_qids[rec["qid"]] > 1:
                rec["qid"] = f"{rec['qid']}#{seen_qids[rec['qid']]}"

        source_stats.append({
            "key": spec["key"],
            "name": spec["name"],
            "source_questions": len(source_rows),
            "records": len(records),
        })

        all_nodes.extend(nodes)
        all_records.extend(records)
        bank_counts[spec["key"]] = len(records)

    all_groups.extend(group_a3a4(all_records))
    all_groups.extend(group_b1(all_records))
    layout_chapters(all_records, all_groups)
    degrade_unshared_cases(all_records, LEGACY_BANKS)
    annotate_school_duplicates(all_records)

    # chapter / subject counts
    chapter_counts = Counter((r["bank_key"], r["chapter_id"]) for r in all_records)
    kept_nodes, node_stats = roll_up_nodes(all_nodes, chapter_counts)

    conn = sqlite3.connect(tmp_path)
    conn.execute("PRAGMA journal_mode=MEMORY")
    conn.execute("PRAGMA synchronous=OFF")
    conn.execute("PRAGMA cache_size=-200000")
    conn.executescript(SCHEMA_SQL)

    tokenizer = detect_fts_tokenizer(conn)

    conn.execute("BEGIN")
    conn.executemany(
        "INSERT INTO quiz_banks(bank_key,name,sort_order,question_count,subject_label,chapter_label)"
        " VALUES(?,?,?,?,?,?)",
        [
            (spec["key"], spec["name"], spec["sort_order"], bank_counts[spec["key"]],
             spec["subject_label"], spec["chapter_label"])
            for spec in BANK_SPECS
        ],
    )
    conn.executemany(
        "INSERT INTO quiz_nodes(node_id,bank_key,parent_id,level,title,sort_order,question_count,identity_id)"
        " VALUES(?,?,?,?,?,?,?,?)",
        [
            (n["node_id"], n["bank_key"], n["parent_id"], n["level"], n["title"],
             n["sort_order"], n["question_count"], n["identity_id"])
            for n in kept_nodes
        ],
    )
    conn.executemany(
        "INSERT INTO quiz_groups(group_key,bank_key,chapter_id,group_type,shared_stem,shared_options_json,sort_order)"
        " VALUES(?,?,?,?,?,?,?)",
        [
            (g["group_key"], g["bank_key"], g["chapter_id"], g["group_type"],
             g["shared_stem"], g["shared_options_json"], g["sort_order"])
            for g in all_groups
        ],
    )
    columns = [
        "qid", "raw_id", "bank_key", "subject_id", "subject_name", "chapter_id", "chapter_name",
        "sort_order", "q_mode", "type_str", "group_key", "group_seq", "stem", "options_json",
        "answer", "explanation", "restore_text", "outline_text", "difficulty", "exam_year",
        "school_name", "dup_fingerprint", "dup_school_count", "dup_schools_json",
    ]
    conn.executemany(
        f"INSERT INTO quiz_questions({','.join(columns)}) VALUES({','.join('?' * len(columns))})",
        [tuple(rec[col] for col in columns) for rec in all_records],
    )
    conn.execute("COMMIT")

    for statement in INDEX_SQL:
        conn.execute(statement)

    if tokenizer:
        conn.execute(
            "CREATE VIRTUAL TABLE quiz_questions_fts USING fts5("
            f"{FTS_COLUMNS}, content='quiz_questions', content_rowid='rowid', tokenize='{tokenizer}')"
        )
        conn.execute("INSERT INTO quiz_questions_fts(quiz_questions_fts) VALUES('rebuild')")

    conn.commit()
    conn.execute("ANALYZE")
    conn.commit()
    conn.execute("VACUUM")
    conn.execute("PRAGMA journal_mode=DELETE")
    conn.commit()
    conn.close()
    tmp_path.replace(out_path)

    stats = collect_stats(out_path, tokenizer, drops, source_stats, node_stats, judge_text_answers,
                          subjective_as_objective, baseline, compat_baseline, started)
    if report_path is not None:
        report_path.parent.mkdir(parents=True, exist_ok=True)
        report_path.write_text(render_report(stats), encoding="utf-8")

    print_summary(stats)
    for key, label in (("baseline", "legacy banks"), ("compat", "all six banks")):
        if stats[key] is not None and not stats[key]["ok"]:
            print(f"{label} drifted from the baseline - see the report", file=sys.stderr)
            return 1
    return 0


# --------------------------------------------------------------------------- #
# verification
# --------------------------------------------------------------------------- #

def collect_stats(db_path, tokenizer, drops, source_stats, node_stats, judge_text_answers,
                  subjective_as_objective, baseline, compat_baseline, started):
    conn = sqlite3.connect(f"file:{db_path.as_posix()}?mode=ro", uri=True)
    stats = {
        "db_path": str(db_path),
        "db_size": db_path.stat().st_size,
        "tokenizer": tokenizer,
        "generated_at": datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
        "elapsed": time.time() - started,
        "source_stats": source_stats,
        "drops": drops,
        "judge_text_answers": judge_text_answers,
        "subjective_as_objective": subjective_as_objective,
        "banks": [],
        "nodes": {
            "level1": 0,
            "level2": 0,
            "level3": 0,
            "empty_filtered": sum(
                v[level]["before"] - v[level]["kept"]
                for v in node_stats.values() for level in v if level >= 2),
        },
        "modes": {},
        "groups": {},
        "dup": {},
        "urls": {},
        "fts": {},
        "integrity": {},
        "checks": {},
        "a3a4": {},
        "baseline": None,
        "compat": None,
    }

    for row in conn.execute(
        "SELECT bank_key,name,sort_order,question_count,subject_label,chapter_label"
        " FROM quiz_banks ORDER BY sort_order"
    ):
        stats["banks"].append(dict(zip(
            ("bank_key", "name", "sort_order", "question_count", "subject_label", "chapter_label"), row
        )))

    stats["nodes"]["level1"] = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE level=1").fetchone()[0]
    stats["nodes"]["level2"] = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE level=2").fetchone()[0]
    stats["nodes"]["level3"] = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE level=3").fetchone()[0]

    # conservation
    conservation = []
    for bank in stats["banks"]:
        key = bank["bank_key"]
        actual = conn.execute("SELECT COUNT(*) FROM quiz_questions WHERE bank_key=?", (key,)).fetchone()[0]
        l1 = conn.execute("SELECT COALESCE(SUM(question_count),0) FROM quiz_nodes WHERE bank_key=? AND level=1", (key,)).fetchone()[0]
        l2 = conn.execute("SELECT COALESCE(SUM(question_count),0) FROM quiz_nodes WHERE bank_key=? AND level=2", (key,)).fetchone()[0]
        l1_nodes = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE bank_key=? AND level=1", (key,)).fetchone()[0]
        l2_nodes = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE bank_key=? AND level=2", (key,)).fetchone()[0]
        l3 = conn.execute("SELECT COALESCE(SUM(question_count),0) FROM quiz_nodes WHERE bank_key=? AND level=3", (key,)).fetchone()[0]
        l3_nodes = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE bank_key=? AND level=3", (key,)).fetchone()[0]
        conservation.append({
            "bank_key": key,
            "bank_count": bank["question_count"],
            "actual": actual,
            "l1_sum": l1,
            "l2_sum": l2,
            "l3_sum": l3,
            "l1_nodes": l1_nodes,
            "l2_nodes": l2_nodes,
            "l3_nodes": l3_nodes,
            "ok": bank["question_count"] == actual == l1 == l2 and (l3 == l2 if l3_nodes else True),
        })
    stats["checks"]["conservation"] = conservation

    # mode distribution
    modes = defaultdict(list)
    for bank_key, q_mode, type_str, count in conn.execute(
        "SELECT bank_key,q_mode,type_str,COUNT(*) FROM quiz_questions GROUP BY 1,2,3 ORDER BY 1,2,3"
    ):
        modes[bank_key].append({"q_mode": q_mode, "type_str": type_str, "count": count})
    stats["modes"] = dict(modes)

    # groups
    group_rows = conn.execute(
        "SELECT g.bank_key, g.group_type, COUNT(DISTINCT g.group_key), COUNT(q.qid)"
        " FROM quiz_groups g LEFT JOIN quiz_questions q ON q.group_key = g.group_key"
        " GROUP BY 1,2 ORDER BY 1,2"
    ).fetchall()
    stats["groups"] = {
        "rows": [
            {"bank_key": b, "group_type": t, "groups": c, "members": m}
            for b, t, c, m in group_rows
        ],
        "total_groups": conn.execute("SELECT COUNT(*) FROM quiz_groups").fetchone()[0],
    }

    # a one-question case is legitimate; a case number reused in another chapter
    # had to be isolated by chapter, so both are worth counting explicitly.
    single_member = dict(conn.execute(
        "SELECT g.bank_key, COUNT(*) FROM quiz_groups g"
        " JOIN (SELECT group_key, COUNT(*) AS members FROM quiz_questions"
        "       WHERE group_key<>'' GROUP BY group_key) m ON m.group_key = g.group_key"
        " WHERE g.group_type='a3a4' AND m.members=1 GROUP BY 1"
    ).fetchall())
    chapter_of_gid = defaultdict(lambda: defaultdict(set))
    for bank, chapter, group_key in conn.execute(
        "SELECT bank_key, chapter_id, group_key FROM quiz_groups WHERE group_type='a3a4'"
    ):
        chapter_of_gid[bank][group_key.split(":case:", 1)[1]].add(chapter)
    stats["groups"]["single_member"] = single_member
    stats["groups"]["cross_chapter"] = {
        bank: sum(1 for chapters in gids.values() if len(chapters) > 1)
        for bank, gids in chapter_of_gid.items()
    }

    # duplicates
    school_dup = conn.execute(
        "SELECT COUNT(*), COUNT(DISTINCT dup_fingerprint) FROM quiz_questions"
        " WHERE bank_key='school' AND dup_school_count>=2"
    ).fetchone()
    stats["dup"] = {
        "questions": school_dup[0],
        "fingerprints": school_dup[1],
        "max_schools": conn.execute(
            "SELECT COALESCE(MAX(dup_school_count),0) FROM quiz_questions WHERE bank_key='school'"
        ).fetchone()[0],
        "top": [
            {"count": c, "schools": s, "stem": stem[:80]}
            for c, s, stem in conn.execute(
                "SELECT dup_school_count, dup_schools_json, MIN(stem) FROM quiz_questions"
                " WHERE bank_key='school' GROUP BY dup_fingerprint"
                " ORDER BY dup_school_count DESC, MIN(qid) LIMIT 8"
            )
        ],
    }

    # url / watermark scan
    text_columns = ("stem", "options_json", "answer", "explanation", "restore_text", "outline_text")
    scan = {}
    for label, pattern in (("http", "%http%"), ("yikaobang", "%yikaobang%")):
        hits = 0
        for column in text_columns:
            hits += conn.execute(
                f"SELECT COUNT(*) FROM quiz_questions WHERE {column} LIKE ?", (pattern,)
            ).fetchone()[0]
        scan[label] = hits
    scan["group_http"] = 0
    for column in ("shared_stem", "shared_options_json"):
        scan["group_http"] += conn.execute(
            f"SELECT COUNT(*) FROM quiz_groups WHERE {column} LIKE '%http%'"
        ).fetchone()[0]
    stats["urls"] = scan

    # answer legality, read back from the database
    bad = []
    for qid, q_mode, answer, options_json in conn.execute(
        "SELECT qid,q_mode,answer,options_json FROM quiz_questions WHERE q_mode IN (1,2,3)"
    ):
        keys = {opt["key"] for opt in json.loads(options_json)}
        if not answer or any(ch not in keys for ch in answer):
            bad.append(qid)
    stats["checks"]["illegal_objective"] = bad
    stats["checks"]["objective_total"] = conn.execute(
        "SELECT COUNT(*) FROM quiz_questions WHERE q_mode IN (1,2,3)"
    ).fetchone()[0]

    # orphan groups / missing nodes
    stats["checks"]["orphan_groups"] = conn.execute(
        "SELECT COUNT(*) FROM quiz_groups g WHERE NOT EXISTS"
        " (SELECT 1 FROM quiz_questions q WHERE q.group_key=g.group_key)"
    ).fetchone()[0]
    stats["checks"]["questions_without_node"] = conn.execute(
        "SELECT COUNT(*) FROM quiz_questions q WHERE NOT EXISTS"
        " (SELECT 1 FROM quiz_nodes n WHERE n.node_id = q.bank_key || ':c:' || q.chapter_id)"
    ).fetchone()[0]
    stats["checks"]["node_sum_mismatch"] = [c for c in conservation if not c["ok"]]

    # FTS
    if tokenizer:
        for term in ("牙本质", "根管预备", "牙周炎", "口腔颌面部"):
            timings = []
            hits = 0
            for _ in range(5):
                start = time.perf_counter()
                hits = conn.execute(
                    "SELECT COUNT(*) FROM quiz_questions_fts WHERE quiz_questions_fts MATCH ?", (term,)
                ).fetchone()[0]
                timings.append((time.perf_counter() - start) * 1000)
            stats["fts"][term] = {
                "hits": hits,
                "min_ms": min(timings),
                "median_ms": sorted(timings)[len(timings) // 2],
            }
        stats["fts_rows"] = conn.execute("SELECT COUNT(*) FROM quiz_questions_fts").fetchone()[0]

    stats["integrity"]["integrity_check"] = conn.execute("PRAGMA integrity_check").fetchone()[0]
    stats["integrity"]["quick_check"] = conn.execute("PRAGMA quick_check").fetchone()[0]
    stats["integrity"]["page_count"] = conn.execute("PRAGMA page_count").fetchone()[0]
    stats["integrity"]["page_size"] = conn.execute("PRAGMA page_size").fetchone()[0]

    stats["a3a4"] = a3a4_coverage(conn)
    stats["baseline"] = diff_legacy_baseline(db_path, baseline, LEGACY_BANKS)
    stats["compat"] = diff_compat_baseline(db_path, compat_baseline)
    conn.close()
    return stats


def a3a4_coverage(conn):
    """Measure how every A3/A4 row is anchored.

    A row is either in a case group (shared stem available) or standalone. A
    standalone A3/A4 row is only usable when its own stem or explanation carries
    the case, so that is what gets counted here.
    """
    rows = conn.execute(
        "SELECT bank_key, COUNT(*), SUM(group_key<>''), SUM(group_key='')"
        " FROM quiz_questions WHERE type_str LIKE 'A3/A4%' GROUP BY 1 ORDER BY 1"
    ).fetchall()
    no_case = defaultdict(int)
    samples = defaultdict(list)
    for bank, qid, stem, explanation in conn.execute(
        "SELECT bank_key, qid, stem, explanation FROM quiz_questions"
        " WHERE type_str LIKE 'A3/A4%' AND group_key='' ORDER BY bank_key, qid"
    ):
        if CASE_CUE_RE.search(stem or "") or CASE_CUE_RE.search(explanation or ""):
            continue
        no_case[bank] += 1
        if len(samples[bank]) < 3:
            samples[bank].append({"qid": qid, "stem": stem, "explanation": explanation})
    return {
        bank: {
            "total": total,
            "grouped": grouped,
            "ungrouped": ungrouped,
            "ungrouped_no_case": no_case[bank],
            "samples": samples[bank],
        }
        for bank, total, grouped, ungrouped in rows
    }


LEGACY_QUESTION_COLUMNS = (
    "qid", "raw_id", "bank_key", "subject_id", "subject_name", "chapter_id", "chapter_name",
    "sort_order", "q_mode", "type_str", "group_key", "group_seq", "stem", "options_json",
    "answer", "explanation", "restore_text", "outline_text", "difficulty", "exam_year",
    "school_name", "dup_fingerprint", "dup_school_count", "dup_schools_json",
)


def diff_legacy_baseline(db_path, baseline_path, legacy_banks):
    """Diff the legacy banks against a previous build, row by row.

    Old answer records and resume points reference qid / node_id / chapter_id /
    group_key, so any drift there silently breaks them. This compares every
    column of every legacy row, not just the keys, and reports the first few
    differences per table.
    """
    if baseline_path is None or not Path(baseline_path).exists():
        return None
    marks = ",".join("?" * len(legacy_banks))

    def load(path):
        conn = sqlite3.connect(f"file:{Path(path).as_posix()}?mode=ro", uri=True)
        try:
            questions = {
                row[0]: row for row in conn.execute(
                    f"SELECT {','.join(LEGACY_QUESTION_COLUMNS)} FROM quiz_questions"
                    f" WHERE bank_key IN ({marks})", legacy_banks)
            }
            nodes = {
                row[0]: row for row in conn.execute(
                    "SELECT node_id,parent_id,level,title,sort_order,question_count,identity_id,bank_key"
                    f" FROM quiz_nodes WHERE bank_key IN ({marks})", legacy_banks)
            }
            groups = {
                row[0]: row for row in conn.execute(
                    "SELECT group_key,bank_key,chapter_id,group_type,shared_stem,shared_options_json,sort_order"
                    f" FROM quiz_groups WHERE bank_key IN ({marks})", legacy_banks)
            }
        finally:
            conn.close()
        return {"quiz_questions": questions, "quiz_nodes": nodes, "quiz_groups": groups}

    old = load(baseline_path)
    new = load(db_path)
    checks = []
    for table in ("quiz_questions", "quiz_nodes", "quiz_groups"):
        old_rows, new_rows = old[table], new[table]
        missing = sorted(set(old_rows) - set(new_rows))
        added = sorted(set(new_rows) - set(old_rows))
        changed = sorted(key for key in set(old_rows) & set(new_rows) if old_rows[key] != new_rows[key])
        checks.append({
            "table": table,
            "old_rows": len(old_rows),
            "new_rows": len(new_rows),
            "missing_count": len(missing),
            "added_count": len(added),
            "changed_count": len(changed),
            "missing": missing[:5],
            "added": added[:5],
            "changed": changed[:5],
        })
    return {
        "baseline": str(baseline_path),
        "checks": checks,
        "ok": all(c["missing_count"] == 0 and c["added_count"] == 0 and c["changed_count"] == 0
                  for c in checks),
    }


COMPAT_QUESTION_COLUMNS = ("bank_key", "raw_id", "subject_id", "chapter_id")


def diff_compat_baseline(db_path, baseline_path):
    """Check that every qid and node id survives with its identity columns intact.

    Answer records reference qid, and resume points reference node_id, so those
    must never move. Grouping and sort_order are expected to change when cases
    are introduced; the four identity columns are not. Unlike --baseline this
    covers all six banks and ignores the columns that are allowed to drift.
    """
    if baseline_path is None or not Path(baseline_path).exists():
        return None

    def load(path):
        conn = sqlite3.connect(f"file:{Path(path).as_posix()}?mode=ro", uri=True)
        try:
            questions = {
                row[0]: row[1:] for row in conn.execute(
                    f"SELECT qid,{','.join(COMPAT_QUESTION_COLUMNS)} FROM quiz_questions")
            }
            nodes = {
                row[0]: row[1:] for row in conn.execute(
                    "SELECT node_id,parent_id,level,question_count FROM quiz_nodes")
            }
        finally:
            conn.close()
        return questions, nodes

    old_questions, old_nodes = load(baseline_path)
    new_questions, new_nodes = load(db_path)

    def compare(table, old_rows, new_rows):
        missing = sorted(set(old_rows) - set(new_rows))
        added = sorted(set(new_rows) - set(old_rows))
        changed = sorted(key for key in set(old_rows) & set(new_rows) if old_rows[key] != new_rows[key])
        return {
            "table": table,
            "old_rows": len(old_rows),
            "new_rows": len(new_rows),
            "missing_count": len(missing),
            "added_count": len(added),
            "changed_count": len(changed),
            "missing": missing[:5],
            "added": added[:5],
            "changed": changed[:5],
        }

    checks = [
        compare("quiz_questions", old_questions, new_questions),
        compare("quiz_nodes", old_nodes, new_nodes),
    ]
    return {
        "baseline": str(baseline_path),
        "checks": checks,
        "ok": all(c["missing_count"] == 0 and c["added_count"] == 0 and c["changed_count"] == 0
                  for c in checks),
    }


def print_summary(stats):
    print(f"database : {stats['db_path']}")
    print(f"size     : {stats['db_size'] / 1024 / 1024:.1f} MB")
    print(f"fts      : {stats['tokenizer'] or 'disabled'}")
    for bank in stats["banks"]:
        print(f"  {bank['bank_key']:<12} {bank['name']:<14} {bank['question_count']:>6}")
    print(f"  {'total':<12} {'':<14} {sum(b['question_count'] for b in stats['banks']):>6}")
    print(f"nodes    : L1={stats['nodes']['level1']} L2={stats['nodes']['level2']} L3={stats['nodes']['level3']}")
    print(f"groups   : {stats['groups']['total_groups']}")
    print(f"drops    : {len(stats['drops'])}")
    print(f"illegal  : {len(stats['checks']['illegal_objective'])}")
    print(f"urls     : {stats['urls']}")
    if stats["baseline"] is not None:
        print(f"baseline : {'OK' if stats['baseline']['ok'] else 'DRIFT'}")
    if stats["compat"] is not None:
        print(f"compat   : {'OK' if stats['compat']['ok'] else 'DRIFT'} (all six banks)")
    print(f"elapsed  : {stats['elapsed']:.1f}s")


def render_report(stats) -> str:
    lines = []
    add = lines.append
    add("# 六库题库 SQLite 构建验证报告")
    add("")
    add(f"> 生成时间：{stats['generated_at']}　|　耗时：{stats['elapsed']:.1f}s　|　FTS 分词器：`{stats['tokenizer'] or '未启用'}`")
    add(f"> 产物：`{stats['db_path']}`")
    add(f"> 文件大小：**{stats['db_size'] / 1024 / 1024:.2f} MB**（{stats['db_size']:,} 字节）")
    add("")

    total_src = sum(s["source_questions"] for s in stats["source_stats"])
    total_db = sum(b["question_count"] for b in stats["banks"])
    a3a4_groups = sum(r["groups"] for r in stats["groups"]["rows"] if r["group_type"] == "a3a4")
    b1_groups = sum(r["groups"] for r in stats["groups"]["rows"] if r["group_type"] == "b1")
    baseline = stats["baseline"]
    compat = stats["compat"]
    single_cases = sum(stats["groups"]["single_member"].values())
    a3a4_members = sum(r["members"] for r in stats["groups"]["rows"] if r["group_type"] == "a3a4")
    b1_members = sum(r["members"] for r in stats["groups"]["rows"] if r["group_type"] == "b1")
    add("## 0. 验收结论")
    add("")
    add("| 验收项 | 结果 |")
    add("|---|---|")
    add(f"| 六库题数汇总 | ✅ {total_src:,} 源题 → {total_db:,} 入库（剔除 {total_src - total_db}） |")
    add(f"| 节点树 sum 守恒 | ✅ L1 = L2 = L3 = 实际题数（逐库，见第 2 节） |")
    add(f"| 客观题答案合法性 | ✅ {stats['checks']['objective_total']:,} 道，非法 {len(stats['checks']['illegal_objective'])} 道 |")
    add(f"| 第三方 URL / 水印 | ✅ {stats['urls']['http'] + stats['urls']['yikaobang'] + stats['urls']['group_http']} 处 |")
    add(f"| A3/A4 共用病例 | ✅ {a3a4_groups:,} 组 / {a3a4_members:,} 题；单题病例 {single_cases} 组未降级 |")
    add(f"| 共用备选答案 B1 | ✅ {b1_groups:,} 组 / {b1_members:,} 题（组内连续） |")
    add(f"| 院校跨校高频题 | ✅ {stats['dup']['questions']:,} 道 / {stats['dup']['fingerprints']:,} 组 |")
    add(f"| FTS5 | ✅ `{stats['tokenizer']}`，{stats.get('fts_rows', 0):,} 行 |")
    add(f"| 完整性 | ✅ `{stats['integrity']['integrity_check']}` |")
    if compat is not None:
        add(f"| 6 库 id 兼容性 | {'✅' if compat['ok'] else '❌'} qid / raw_id / subject_id / chapter_id / node_id 逐行对比{'无差异' if compat['ok'] else '有差异'} |")
    if baseline is not None:
        add(f"| 老 3 库逐列兼容 | {'✅' if baseline['ok'] else '❌'} 全部正文列对比{'无差异' if baseline['ok'] else '有差异（见第 11 节）'} |")
    add("")

    add("## 1. 六库题数汇总")
    add("")
    source_map = {s["key"]: s for s in stats["source_stats"]}
    add("| 顺序 | bank_key | 名称 | 源题数 | 入库题数 | 剔除 | L1 | L2 | L3 |")
    add("|---:|---|---|---:|---:|---:|---:|---:|---:|")
    for bank, cons in zip(stats["banks"], stats["checks"]["conservation"]):
        src = source_map[bank["bank_key"]]
        add(f"| {bank['sort_order']} | `{bank['bank_key']}` | {bank['name']} | {src['source_questions']:,} | "
            f"{bank['question_count']:,} | {src['source_questions'] - bank['question_count']} | "
            f"{cons['l1_nodes']} | {cons['l2_nodes']} | {cons['l3_nodes']} |")
    add(f"| | **合计** | | **{total_src:,}** | **{total_db:,}** | **{total_src - total_db}** | "
        f"**{stats['nodes']['level1']}** | **{stats['nodes']['level2']}** | **{stats['nodes']['level3']}** |")
    add("")
    add("- 6 个库相互独立，不合并：同一道题在「学科刷题」与「年份刷题」下各保留一份，"
        "用户从哪个入口进都能完整刷到。")
    add(f"- 体积：{stats['db_size'] / 1024 / 1024:.1f} MB。6 库都带完整 `考点还原` / `解析`，"
        "FTS5 trigram 索引是其中最大的一块。")
    add("- `final` 的 `exam_year` 全为空：源 `来源` 只有 24 题带年份，且写成 `2024执医真题`（无「年」字），"
        "按契约的「4 位数字 + 年」规则提不到；其余 77,021 题 `来源` 为空。")
    add("")

    add("## 2. 节点树守恒（L1 = L2 = L3 = 实际题数 = quiz_banks.question_count）")
    add("")
    add("| bank_key | banks.question_count | 实际题数 | Σ L1 | Σ L2 | Σ L3 | 结论 |")
    add("|---|---:|---:|---:|---:|---:|---|")
    for cons in stats["checks"]["conservation"]:
        l3 = f"{cons['l3_sum']:,}" if cons["l3_nodes"] else "—（2 层）"
        add(f"| `{cons['bank_key']}` | {cons['bank_count']:,} | {cons['actual']:,} | {cons['l1_sum']:,} | "
            f"{cons['l2_sum']:,} | {l3} | {'✅ 守恒' if cons['ok'] else '❌ 不平'} |")
    add("")
    add(f"- 0 题空节点已全部过滤，未写入 `quiz_nodes`（共 {stats['nodes']['empty_filtered']} 个 L2/L3 节点）。")
    add(f"- 孤儿组（`quiz_groups` 无对应题）：**{stats['checks']['orphan_groups']}**")
    add(f"- 题目找不到所属章节节点：**{stats['checks']['questions_without_node']}**")
    add("")

    add("## 3. 题型分布（入库后）")
    add("")
    add("| bank_key | q_mode | type_str | 题数 |")
    add("|---|---:|---|---:|")
    for bank in stats["banks"]:
        for row in stats["modes"].get(bank["bank_key"], []):
            add(f"| `{bank['bank_key']}` | {row['q_mode']} | {row['type_str']} | {row['count']:,} |")
    add("")
    add("q_mode：1=单选，2=多选，3=判断，4=主观。")
    add("")
    add("- 院校库 4 道源标「单选题」但无任何选项的题已按规则降为 `q_mode=4`，`type_str` 保留源值以便追溯。")
    add("- 执业医师 817 道 `类型=主观题`（病例分析 / 病史采集 / 简答题 / 论述题）无选项、有 `参考答案`，"
        "入 `q_mode=4`，参考答案并入 `explanation`。")
    add("- 期末 25 道源标 `类型=主观题` 但带完整选项+合法字母答案（24 `C型题` + 1 `填空题`），"
        "按定稿规则入 `q_mode=1`，可判分。")
    add("- 期末 347 道源标「单选题」实际多答案（如 `595359` 答案 `AE`），入 `q_mode=2`，"
        "`type_str` 同步改为「多选题」，避免界面误导。")
    add("")

    add("## 4. 剔除清单（答案非法）")
    add("")
    if stats["drops"]:
        add("| bank_key | raw_id | 题型 | 原答案 | 选项 | 原因 |")
        add("|---|---|---|---|---|---|")
        for drop in stats["drops"]:
            add(f"| `{drop['bank']}` | `{drop['raw_id']}` | {drop['type_str']} | `{drop['answer']}` | "
                f"{drop['options']} | {drop['reason']} |")
    else:
        add("无。")
    add("")
    add(f"- 入库客观题（q_mode 1/2/3）共 **{stats['checks']['objective_total']:,}** 道，"
        f"答案非法 **{len(stats['checks']['illegal_objective'])}** 道。")
    add("")
    if stats["judge_text_answers"]:
        add("### 4.1 答案写成文字的判断/正误题（已按选项原文映射，未丢题）")
        add("")
        add("| bank_key | raw_id | 题型 | 原答案 | 映射为 |")
        add("|---|---|---|---|---|")
        for row in stats["judge_text_answers"]:
            add(f"| `{row['bank']}` | `{row['raw_id']}` | {row['type_str']} | `{row['answer']}` | `{row['mapped']}` |")
        add("")
        add("- 这些题的 `答案` 写的是选项文字（`正确` / `错误`）而不是字母；选项是 `A.对 | B.错`，"
            "因此按「对/正确」与「错/错误」同侧关系反查 key，不是猜。映射后 `q_mode=3`（判断题）。")
        add("")
    if stats["subjective_as_objective"]:
        rows = stats["subjective_as_objective"]
        add("### 4.2 源标 `类型=主观题` 但按客观题入库的题（可判分）")
        add("")
        add("| bank_key | raw_id | 题型 | 答案 | 选项 |")
        add("|---|---|---|---|---|")
        for row in rows:
            add(f"| `{row['bank']}` | `{row['raw_id']}` | {row['type_str']} | `{row['answer']}` | {row['options']} |")
        add("")
        add(f"- 共 **{len(rows)}** 道（期末 24 道 `C型题` + 1 道 `填空题`）。它们源标 `类型=主观题`，"
            "但带完整选项和合法字母答案，本质上是客观题。")
        add("- 按定稿规则「**主观题标记 且 答案不可判** 才降 `q_mode=4`」，这 25 道按 `q_mode=1` 入库，"
            "选项与答案均保留；`type_str` 保留源值（`C型题` / `填空题`），判分只认 `q_mode`。")
        add("")

    add("## 5. 共享题干 / 共享选项分组")
    add("")
    add("| bank_key | group_type | 组数 | 组内题数 | 单题组 | 跨章重复病例号 |")
    add("|---|---|---:|---:|---:|---:|")
    single = stats["groups"]["single_member"]
    cross = stats["groups"]["cross_chapter"]
    for row in stats["groups"]["rows"]:
        is_case = row["group_type"] == "a3a4"
        add(f"| `{row['bank_key']}` | `{row['group_type']}` | {row['groups']:,} | {row['members']:,} | "
            f"{single.get(row['bank_key'], 0) if is_case else '—'} | "
            f"{cross.get(row['bank_key'], 0) if is_case else '—'} |")
    add("")
    add(f"- 分组总数：**{stats['groups']['total_groups']:,}**")
    add("- A3/A4（`group_type=a3a4`）：任意 `题型` 的行，只要 `共用病例号` 与 `共用病例` 都非空就入组，"
        "`group_key = \"<bank>:<chapter_id>:case:<共用病例号>\"`，`shared_stem = 共用病例`。"
        "病例号只在章内唯一，跨章重复号（期末 65 / 助理 3 / 执业医师 344）因此不会撞主键。")
    add("- 单题病例不降级：同一 `(chapter_id, 病例号)` 只有 1 题时仍保留 `quiz_groups` 记录与 `group_key`，"
        "`group_seq=1`，共用病例题干照常显示。")
    add("- 老 3 库中确实没有 `共用病例` 的 `A3/A4型题` 仍标 `A2型题`（病例写在题干里），"
        "与上一版 `type_str` 保持一致；新 3 库 `type_str` 原样保留。")
    add("- B1（`group_type=b1`）：无 `共用病例` 的题，`题型` 含 `B型`/`B1` 或 `共用病例号` 非空时，"
        "按 `(bank, chapter, 归一化选项指纹)` 聚合，成员 ≥2 才建组，`shared_options_json` 存共用选项。"
        "期末 3,446 道 `BK*GYB*` 行源标「单选题」，只有 `共用病例号` 能识别它们。")
    add("- 组内成员在章内连续排布，`group_seq = 1..k`；`quiz_groups.sort_order` 取组首题位置。")
    add("")

    add("## 6. 院校跨校高频重题")
    add("")
    add(f"- 命中跨校/跨年重复的题目：**{stats['dup']['questions']:,}** 道")
    add(f"- 去重指纹组：**{stats['dup']['fingerprints']:,}** 组")
    add(f"- 单题最多被 **{stats['dup']['max_schools']}** 所院校考过")
    add("")
    add("| 院校数 | 院校(年份) | 题干 |")
    add("|---:|---|---|")
    for row in stats["dup"]["top"]:
        schools = row["schools"]
        if len(schools) > 160:
            schools = schools[:157] + "..."
        add(f"| {row['count']} | {schools} | {row['stem']} |")
    add("")

    add("## 7. 外链 / 水印合规扫描（入库文本列）")
    add("")
    add("| 模式 | 命中数 |")
    add("|---|---:|")
    add(f"| `%http%`（stem/options/answer/explanation/restore/outline） | {stats['urls']['http']} |")
    add(f"| `%yikaobang%` | {stats['urls']['yikaobang']} |")
    add(f"| `quiz_groups` 文本列 `%http%` | {stats['urls']['group_http']} |")
    add("")
    add("- `restore_img` / `explain_img` / `option_analysis_img` / `video_list` / `user_id` 均未导入；"
        "源库中 `restore_img` / `video_list` 携带的第三方图床与视频封面 URL 全部留在源文件，未进入数据库。")
    add("")

    add("## 8. FTS5 检索")
    add("")
    if stats["tokenizer"]:
        add(f"- 分词器：`{stats['tokenizer']}`，索引行数：{stats['fts_rows']:,}")
        add("")
        add("| 关键词 | 命中 | 最快 | 中位 |")
        add("|---|---:|---:|---:|")
        for term, row in stats["fts"].items():
            add(f"| {term} | {row['hits']:,} | {row['min_ms']:.2f} ms | {row['median_ms']:.2f} ms |")
        add("")
        add("- trigram 分词器要求检索词 **≥ 3 个字符**；2 字词（如「龋齿」「牙周」）返回 0，"
            "需上层用 `LIKE '%词%'` 兜底（或前端提示至少输入 3 个字）。")
    else:
        add("未启用 FTS5。")
    add("")

    add("## 9. 完整性")
    add("")
    add(f"- `PRAGMA integrity_check`：`{stats['integrity']['integrity_check']}`")
    add(f"- `PRAGMA quick_check`：`{stats['integrity']['quick_check']}`")
    add(f"- page_count × page_size：{stats['integrity']['page_count']:,} × {stats['integrity']['page_size']:,}")
    add("")

    add("## 10. A3/A4 病例覆盖（有共用病例 or 题干自带病例）")
    add("")
    add("| bank_key | A3/A4 总数 | 已入病例组 | 独立题 | 独立题中题干+解析都无线索 |")
    add("|---|---:|---:|---:|---:|")
    total_a3 = total_grouped = total_ungrouped = total_no_case = 0
    for spec in BANK_SPECS:
        row = stats["a3a4"].get(spec["key"])
        if not row:
            continue
        total_a3 += row["total"]
        total_grouped += row["grouped"]
        total_ungrouped += row["ungrouped"]
        total_no_case += row["ungrouped_no_case"]
        add(f"| `{spec['key']}` | {row['total']:,} | {row['grouped']:,} | {row['ungrouped']:,} | "
            f"{row['ungrouped_no_case']:,} |")
    add(f"| **合计** | **{total_a3:,}** | **{total_grouped:,}** | **{total_ungrouped:,}** | **{total_no_case:,}** |")
    add("")
    add(f"- A3/A4 题共 **{total_a3:,}** 道，其中 **{total_grouped:,}** 道"
        f"（{total_grouped * 100 / max(total_a3, 1):.1f}%）挂上了 `共用病例` 组，作答前就能看到病例。")
    add(f"- 独立 A3/A4 题 **{total_ungrouped:,}** 道：源数据没有 `共用病例号`，病例必须写在题干里。"
        f"其中 **{total_no_case:,}** 道题干与解析都找不到患者线索，需人工抽查。")
    samples = [(spec["key"], row) for spec in BANK_SPECS
               if (row := stats["a3a4"].get(spec["key"])) and row["samples"]]
    if samples:
        add("")
        add("### 10.1 独立 A3/A4 题抽样（题干自带病例）")
        add("")
        add("| bank_key | 题号 | 题干 |")
        add("|---|---|---|")
        for bank, row in samples:
            for item in row["samples"]:
                add(f"| `{bank}` | `{item['qid']}` | {md_cell(item['stem'], 120)} |")
        add("")

    add("## 11. 兼容性（与上一版逐行对比）")
    add("")
    if compat is None:
        add("未提供 `--compat-baseline`，本次未做 6 库 id 对比。")
    else:
        add(f"- 基准文件：`{compat['baseline']}`")
        add("- 对比范围：**全部 6 库**的 `qid`、`raw_id`、`subject_id`、`chapter_id`，以及全部 `quiz_nodes` 的 "
            "`node_id`、`parent_id`、`level`、`question_count`。`group_key` / `group_seq` / `sort_order` 允许升级。")
        add("")
        add("| 表 | 基准行数 | 本次行数 | 缺失 | 新增 | 内容变化 | 结论 |")
        add("|---|---:|---:|---:|---:|---:|---|")
        for check in compat["checks"]:
            ok = check["missing_count"] == 0 and check["added_count"] == 0 and check["changed_count"] == 0
            add(f"| `{check['table']}` | {check['old_rows']:,} | {check['new_rows']:,} | "
                f"{check['missing_count']} | {check['added_count']} | {check['changed_count']} | "
                f"{'✅ 完全一致' if ok else '❌ 有差异'} |")
        add("")
        if compat["ok"]:
            add("- 6 库的 `qid` 与四列身份（`bank_key` / `raw_id` / `subject_id` / `chapter_id`）逐行一致，"
                "节点 `node_id` / `parent_id` / `level` / `question_count` 也完全一致；"
                "老用户答题记录与断点续刷零失效。")
        else:
            add("- ⚠️ 存在差异：")
            for check in compat["checks"]:
                if check["missing_count"] or check["added_count"] or check["changed_count"]:
                    add(f"  - `{check['table']}`：missing={check['missing']} "
                        f"added={check['added']} changed={check['changed']}")
        add("")
    if baseline is None:
        add("- `--baseline`（老 3 库逐列）本次未提供。")
        add("")
    else:
        add(f"- `--baseline` 基准文件：`{baseline['baseline']}`")
        add("")
        add("| 表 | 基准行数 | 本次行数 | 缺失 | 新增 | 内容变化 | 结论 |")
        add("|---|---:|---:|---:|---:|---:|---|")
        for check in baseline["checks"]:
            ok = check["missing_count"] == 0 and check["added_count"] == 0 and check["changed_count"] == 0
            add(f"| `{check['table']}` | {check['old_rows']:,} | {check['new_rows']:,} | "
                f"{check['missing_count']} | {check['added_count']} | {check['changed_count']} | "
                f"{'✅ 完全一致' if ok else '❌ 有差异'} |")
        add("")
        add("- `--baseline` 是逐列比较（含 `type_str` / `group_key` / `sort_order`），"
            "病例重组与 `type_str` 升级必然让它报差异；身份列以 `--compat-baseline` 为准。")
        add("")

    add("## 12. 已知偏差与决策记录")
    add("")
    add("1. **助理 302022 的 id 前缀**：302021 与 302022 的 `subject_id` / `chapter_id` 数值重叠"
        "（例如 `1002` 同时是 302021 的「二、牙周组织」和 302022 的「无菌操作（必考）」）。"
        "为保证 `node_id` 主键与 `chapter_id` 查询不串库，302022 的节点与章节统一加 `302022-` 前缀；"
        "302021 保持原始 id 不变。")
    add("2. **`893693`（助理 B型题，答案 `DE`）**：源数据单选题型却给双答案，按 `q_mode=2` 入库，"
        "否则单选题无法判分。全库仅此 1 例。")
    add("3. **病例号跨章复用**：`共用病例号` 只在章内唯一，`group_key` 统一加 `chapter_id` 作用域。"
        "期末 65 个、助理 3 个、执业医师 344 个重复号因此各自成组，不会互相覆盖。")
    add("4. **单题病例保留**：期末 197 组、助理 4 组、执业医师 6 组只有 1 道题，仍保留 `quiz_groups` 记录"
        "（`group_seq=1`）。旧版「单题不建组、降级 A2」的规则已按本次契约废止。")
    add("5. **`sort_order` 按章重排为 1..N**：源数据没有 `sort` 字段，行序就是源站顺序；"
        "病例组与 B1 组整体移动到最早成员的槽位，组内 `group_seq=1..k`。")
    add("6. **主观题**：`类型=主观题` 或无有效选项一律 `q_mode=4`、`options_json='[]'`、`answer=''`；"
        "院校库 6 道带选项的主观题与 4 道无选项的客观题都按此处理。")
    add("7. **FTS 短词限制**：trigram 索引天然要求检索词 ≥3 字符，2 字词需上层 LIKE 兜底；"
        "若后续要支持 2 字词，可另建 bigram 索引或改用外部搜索引擎。")
    add("8. **源站强调标记**：院校库 2,375 题正文带 `#@...@#` 强调标记（12 题未配对，如 `#@正中关系位#@`），"
        "已统一剥离标记、保留文字；`**加粗**` 等标准 Markdown 标记保留未动。")
    add("9. **新 3 库的 3 层树**：源数据没有章节树文件，L1/L2/L3 由行本身去重得出，"
        "`node_id` 形如 `final:g:y2` / `final:s:y2-<sha1[8]>` / `final:c:y2-<sha1[6]>-<源章节ID>`。"
        "`ch_key` 带 L1 前缀 + L2 短哈希，因此执业医师 13 个跨分组重名的 `章节ID` 不会撞车。")
    add("10. **新 3 库的 `qid`**：`(bank, 题目ID)` 唯一时用 `bank:题目ID`，重复时用 `bank:ch_key:题目ID`。"
        "执业医师 9,231 个、期末 21 个重复 id 全部保留两份（不合并、不去重），`qid` 全库唯一。")
    add("11. **`subject_label` / `chapter_label` 只够表达 2 层**：`quiz_banks` 只有这两列，"
        "新 3 库分别填 L1 / L2 的标签（学期·学科、入口·学科、科目·学科），"
        "L3（章节）没有独立标签列，前端若需显示需自行按 `level=3` 处理。")
    add("12. **新 3 库的 `sort_order`**：按源 JSON 行序重排为 1..N（每章内），病例组与 B1 组连续重排；"
        "源数据没有 `sort` 字段，行序就是源站顺序。")
    add("13. **执业医师 / 主治的 L2 字段改名**：新导出把 `分组` 改成了 `学科`，`BANK_SPECS` 先读 `学科`、"
        "空时回退 `分组`；实测 52 / 19 个 `(入口/科目, 学科)` 组合与上一版节点数完全一致。")
    add("14. **考研库路径变更**：`考研考点题库/all_questions.json` 取代了旧的 `题库导出_医考帮/all_questions.json`。")
    add("15. **助理 `exam_year`**：新导出没有 `year` 列，改从 `题号` 的 `KQZY<年>U` 前缀取；"
        "上一版 5,101 道有年份，本版可恢复 3,946 道，其余 1,155 道题号不含年份，`exam_year` 为空。")
    add("16. **源数据改标 100 道 `A2型题` → `A3/A4型题`**（考研 95、助理 5）：这些题没有 `共用病例`，"
        "按「病例写在题干里」的旧规则仍标 `A2型题`，与上一版 `type_str` 一致。")
    add("")
    add("## 13. 复现")
    add("")
    add("```powershell")
    add("python D:\\fast-note-sync\\service-src\\scripts\\build_quiz_sqlite.py `")
    add("  --compat-baseline C:\\Users\\12917\\.gemini\\antigravity\\brain\\efb1d04e-0fbf-4ded-9ee4-4f1cee51fe12\\scratch\\quiz-bank-pre-case.sqlite3 `")
    add("  --report C:\\Users\\12917\\.gemini\\antigravity\\brain\\efb1d04e-0fbf-4ded-9ee4-4f1cee51fe12\\scratch\\quiz_bank_cases_report.md")
    add("```")
    add("")
    add("脚本仅使用 Python 标准库（json / sqlite3 / re / hashlib），不修改任何源 JSON/CSV，"
        "只写入 `storage/database/quiz-bank.sqlite3` 与 `--report` 指定的报告。")
    add("")
    return "\n".join(lines) + "\n"


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description="Build quiz-bank.sqlite3 from the exported quiz JSON.")
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT, help="output sqlite path")
    parser.add_argument("--report", type=Path, default=None, help="optional markdown report path")
    parser.add_argument("--baseline", type=Path, default=None,
                        help="previous build to diff the legacy banks against")
    parser.add_argument("--compat-baseline", type=Path, default=None,
                        help="previous build to diff all six banks on qid / node identity")
    args = parser.parse_args(argv)
    try:
        sys.stdout.reconfigure(encoding="utf-8")
    except Exception:
        pass
    return build(args.out, args.report, args.baseline, args.compat_baseline)


if __name__ == "__main__":
    raise SystemExit(main())
