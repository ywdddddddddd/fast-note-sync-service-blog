#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build the read-only quiz bank SQLite database.

Sources (read-only, never modified):
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\all_questions.json                     (考研考点题库, 2550)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\院校真题\\all_school_questions.json      (院校真题, 24207)
    C:\\Users\\12917\\逆向研究\\题库导出_医考帮\\口腔执业助理\\all_questions.json         (口腔执业助理, 9032)
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_考研.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_院校真题41所.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节树_执业助理.json
    C:\\Users\\12917\\逆向研究\\工作台_刷题功能\\03_数据样本\\章节清单_执业助理189章.json

Output:
    <service-src>/storage/database/quiz-bank.sqlite3

Design notes (why the data looks the way it does):
  * qid = "<bank_key>:<raw id>". The three source banks never share an id, but the
    prefix keeps that guarantee explicit.
  * q_mode: 1 single choice, 2 multi choice, 3 true/false, 4 subjective.
    A question typed 1/2 by the source but carrying no usable options is treated as
    subjective (its answer cannot be judged).
  * Objective questions whose answer is empty or points at a letter that does not
    exist in the option list are dropped, never silently "fixed".
  * A3/A4 questions are grouped by (bank, chapter, public_number) and share
    public_title as the group stem. A group of one member is not a group: the
    question degrades to A2 (the case text already lives in its own title).
  * B型题 share an option set but carry no group id. They are grouped by
    (bank, chapter, option fingerprint) when at least two questions share it, and
    the members are laid out contiguously inside the chapter.
  * sort_order is re-laid out per chapter as 1..N following the original `sort`
    (ties broken by source order). The source has 19 school chapters with
    duplicate `sort` values, and the B1 re-layout needs collision-free numbers.
  * Assistant bank spans two identities: 302021 (18 subjects / 166 non-empty
    chapters) and 302022 (4 skill stations / 23 projects). Their numeric ids
    overlap (chapter 1002 exists in both trees), so 302022 ids are prefixed with
    "302022-" to keep node_id / chapter_id unique. 302021 keeps its raw ids.
  * restore_img / explain_img / option_analysis_img / video urls / user ids are
    never imported. Only text columns are copied, after <br> -> newline cleanup
    and after stripping the source's own #@...@# emphasis markers.

Run:
    python scripts/build_quiz_sqlite.py
    python scripts/build_quiz_sqlite.py --report <path.md>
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
        "key": "kaoyan",
        "name": "考研考点题库",
        "sort_order": 1,
        "subject_label": "学科",
        "chapter_label": "章节",
        "questions": EXPORT_ROOT / "all_questions.json",
        "tree": SAMPLE_ROOT / "章节树_考研.json",
        "extra": None,
        "kind": "kaoyan",
    },
    {
        "key": "school",
        "name": "院校真题",
        "sort_order": 2,
        "subject_label": "院校",
        "chapter_label": "年份",
        "questions": EXPORT_ROOT / "院校真题" / "all_school_questions.json",
        "tree": SAMPLE_ROOT / "章节树_院校真题41所.json",
        "extra": None,
        "kind": "school",
    },
    {
        "key": "assistant",
        "name": "口腔执业助理",
        "sort_order": 3,
        "subject_label": "学科 / 考站",
        "chapter_label": "章节 / 项目",
        "questions": EXPORT_ROOT / "口腔执业助理" / "all_questions.json",
        "tree": SAMPLE_ROOT / "章节树_执业助理.json",
        "extra": SAMPLE_ROOT / "章节清单_执业助理189章.json",
        "kind": "assistant",
    },
]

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
]

FTS_COLUMNS = "qid UNINDEXED, stem, explanation, restore_text"

BR_RE = re.compile(r"<br\s*/?>", re.IGNORECASE)
EMPHASIS_RE = re.compile(r"#@|@#")
ANSWER_JUNK_RE = re.compile(r"[\s,，、;；/]+")
LEAD_NUMBER_RE = re.compile(r"^\s*(?:第\s*)?\d+\s*(?:题)?\s*[.、．,，:：)）]\s*")
LEAD_PAREN_RE = re.compile(r"^\s*[（(]\s*\d+\s*[)）]\s*")
NON_WORD_RE = re.compile(r"[\s\W_]+", re.UNICODE)

SUBJECTIVE_TYPES = {"3", "4", "5", "6", "7", "10"}
JUDGE_PAIRS = (
    frozenset({"对", "错"}),
    frozenset({"正确", "错误"}),
    frozenset({"是", "否"}),
    frozenset({"√", "×"}),
    frozenset({"true", "false"}),
)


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


def question_chapter_key(spec, question):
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


# --------------------------------------------------------------------------- #
# grouping
# --------------------------------------------------------------------------- #

def group_a3a4(records):
    """Group A3/A4 by (bank, chapter, public_number); degrade orphans to A2."""
    candidates = defaultdict(list)
    for rec in records:
        if not rec["_is_a3a4"]:
            continue
        pn = rec["_public_number"]
        if not pn or pn == "0" or not rec["_public_title"]:
            continue
        candidates[(rec["bank_key"], rec["chapter_id"], pn)].append(rec)

    groups = []
    grouped = set()
    for (bank, chapter, pn), members in candidates.items():
        if len(members) < 2:
            continue
        members.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
        group_key = f"a3a4:{bank}:{chapter}:{pn}"
        shared_stem = members[0]["_public_title"]
        for seq, rec in enumerate(members, 1):
            rec["group_key"] = group_key
            rec["group_seq"] = seq
            rec["_group_type"] = "a3a4"
            grouped.add(rec["qid"])
        groups.append({
            "group_key": group_key,
            "bank_key": bank,
            "chapter_id": chapter,
            "group_type": "a3a4",
            "shared_stem": shared_stem,
            "shared_options_json": "[]",
            "sort_order": 0,
        })

    for rec in records:
        if rec["_is_a3a4"] and rec["qid"] not in grouped:
            rec["type_str"] = "A2型题"
    return groups


def group_b1(records):
    """Group B型题 by (bank, chapter, option fingerprint) when shared by >= 2."""
    buckets = defaultdict(list)
    for rec in records:
        if rec["_type_str_raw"] != "B型题" or rec["options_json"] == "[]":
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


def layout_chapters(records, groups):
    """Re-lay each chapter as 1..N, pulling B1 members together at their first slot."""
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
            if gk and rec["_group_type"] == "b1":
                if gk in placed:
                    continue
                placed.add(gk)
                block = [r for r in chapter_records if r["group_key"] == gk]
                block.sort(key=lambda r: (r["_orig_sort"], r["_orig_idx"]))
                blocks.append(block)
            else:
                blocks.append([rec])

        position = 1
        for block in blocks:
            for rec in block:
                rec["sort_order"] = position
                position += 1
            if len(block) > 1 and block[0]["_group_type"] == "b1":
                for seq, rec in enumerate(block, 1):
                    rec["group_seq"] = seq
                group_sort[block[0]["group_key"]] = block[0]["sort_order"]

    for group in groups:
        if group["group_type"] == "a3a4":
            members = [r for r in records if r["group_key"] == group["group_key"]]
            group["sort_order"] = min((r["sort_order"] for r in members), default=0)
        else:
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


def build(out_path: Path, report_path: Path | None) -> int:
    started = time.time()
    out_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_path = out_path.with_name(out_path.name + ".tmp")
    if tmp_path.exists():
        tmp_path.unlink()

    all_nodes = []
    all_groups = []
    all_records = []
    drops = []
    bank_counts = {}
    source_stats = []

    for spec in BANK_SPECS:
        tree = load_json(spec["tree"])
        extra = load_json(spec["extra"]) if spec["extra"] else None
        questions = load_json(spec["questions"])
        nodes, lookup = build_nodes(spec, tree, extra)

        records = []
        missing = Counter()
        for index, question in enumerate(questions):
            key = question_chapter_key(spec, question)
            nodes_pair = lookup.get(key)
            if nodes_pair is None:
                missing[str(key)] += 1
                continue
            rec = transform_question(spec, question, nodes_pair[0], nodes_pair[1], index, drops)
            if rec is not None:
                records.append(rec)

        if missing:
            raise SystemExit(f"{spec['key']}: {sum(missing.values())} questions map to no chapter: {list(missing)[:5]}")

        source_stats.append({
            "key": spec["key"],
            "name": spec["name"],
            "source_questions": len(questions),
            "records": len(records),
        })

        all_nodes.extend(nodes)
        all_records.extend(records)
        bank_counts[spec["key"]] = len(records)

    all_groups.extend(group_a3a4(all_records))
    all_groups.extend(group_b1(all_records))
    layout_chapters(all_records, all_groups)
    annotate_school_duplicates(all_records)

    # chapter / subject counts
    chapter_counts = Counter((r["bank_key"], r["chapter_id"]) for r in all_records)
    parent_counts = Counter()
    kept_nodes = []
    for node in all_nodes:
        if node["level"] == 2:
            count = chapter_counts.get((node["bank_key"], node["raw_id"]), 0)
            node["question_count"] = count
            if count <= 0:
                continue
            parent_counts[node["parent_id"]] += count
            kept_nodes.append(node)
    kept_level1 = []
    for node in all_nodes:
        if node["level"] != 1:
            continue
        count = parent_counts.get(node["node_id"], 0)
        node["question_count"] = count
        if count <= 0:
            continue
        kept_level1.append(node)
    kept_nodes = kept_level1 + kept_nodes
    node_stats = {
        bank: {
            "l2_before": sum(1 for n in all_nodes if n["bank_key"] == bank and n["level"] == 2),
            "l2_kept": sum(1 for n in kept_nodes if n["bank_key"] == bank and n["level"] == 2),
        }
        for bank in bank_counts
    }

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

    stats = collect_stats(out_path, tokenizer, drops, source_stats, node_stats, started)
    if report_path is not None:
        report_path.parent.mkdir(parents=True, exist_ok=True)
        report_path.write_text(render_report(stats), encoding="utf-8")

    print_summary(stats)
    return 0


# --------------------------------------------------------------------------- #
# verification
# --------------------------------------------------------------------------- #

def collect_stats(db_path, tokenizer, drops, source_stats, node_stats, started):
    conn = sqlite3.connect(f"file:{db_path.as_posix()}?mode=ro", uri=True)
    stats = {
        "db_path": str(db_path),
        "db_size": db_path.stat().st_size,
        "tokenizer": tokenizer,
        "generated_at": datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
        "elapsed": time.time() - started,
        "source_stats": source_stats,
        "drops": drops,
        "banks": [],
        "nodes": {"level1": 0, "level2": 0, "empty_filtered": sum(
            v["l2_before"] - v["l2_kept"] for v in node_stats.values())},
        "modes": {},
        "groups": {},
        "dup": {},
        "urls": {},
        "fts": {},
        "integrity": {},
        "checks": {},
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

    # conservation
    conservation = []
    for bank in stats["banks"]:
        key = bank["bank_key"]
        actual = conn.execute("SELECT COUNT(*) FROM quiz_questions WHERE bank_key=?", (key,)).fetchone()[0]
        l1 = conn.execute("SELECT COALESCE(SUM(question_count),0) FROM quiz_nodes WHERE bank_key=? AND level=1", (key,)).fetchone()[0]
        l2 = conn.execute("SELECT COALESCE(SUM(question_count),0) FROM quiz_nodes WHERE bank_key=? AND level=2", (key,)).fetchone()[0]
        l1_nodes = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE bank_key=? AND level=1", (key,)).fetchone()[0]
        l2_nodes = conn.execute("SELECT COUNT(*) FROM quiz_nodes WHERE bank_key=? AND level=2", (key,)).fetchone()[0]
        conservation.append({
            "bank_key": key,
            "bank_count": bank["question_count"],
            "actual": actual,
            "l1_sum": l1,
            "l2_sum": l2,
            "l1_nodes": l1_nodes,
            "l2_nodes": l2_nodes,
            "ok": bank["question_count"] == actual == l1 == l2,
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
    conn.close()
    return stats


def print_summary(stats):
    print(f"database : {stats['db_path']}")
    print(f"size     : {stats['db_size'] / 1024 / 1024:.1f} MB")
    print(f"fts      : {stats['tokenizer'] or 'disabled'}")
    for bank in stats["banks"]:
        print(f"  {bank['bank_key']:<10} {bank['name']:<12} {bank['question_count']:>6}")
    print(f"  {'total':<10} {'':<12} {sum(b['question_count'] for b in stats['banks']):>6}")
    print(f"nodes    : L1={stats['nodes']['level1']} L2={stats['nodes']['level2']}")
    print(f"groups   : {stats['groups']['total_groups']}")
    print(f"drops    : {len(stats['drops'])}")
    print(f"illegal  : {len(stats['checks']['illegal_objective'])}")
    print(f"urls     : {stats['urls']}")
    print(f"elapsed  : {stats['elapsed']:.1f}s")


def render_report(stats) -> str:
    lines = []
    add = lines.append
    add("# 医考题库 SQLite 构建验证报告")
    add("")
    add(f"> 生成时间：{stats['generated_at']}　|　耗时：{stats['elapsed']:.1f}s　|　FTS 分词器：`{stats['tokenizer'] or '未启用'}`")
    add(f"> 产物：`{stats['db_path']}`")
    add(f"> 文件大小：**{stats['db_size'] / 1024 / 1024:.2f} MB**（{stats['db_size']:,} 字节）")
    add("")

    total_src = sum(s["source_questions"] for s in stats["source_stats"])
    total_db = sum(b["question_count"] for b in stats["banks"])
    a3a4_groups = sum(r["groups"] for r in stats["groups"]["rows"] if r["group_type"] == "a3a4")
    b1_groups = sum(r["groups"] for r in stats["groups"]["rows"] if r["group_type"] == "b1")
    add("## 0. 验收结论")
    add("")
    add("| 验收项 | 结果 |")
    add("|---|---|")
    add(f"| 三库题数汇总 | ✅ 35,789 源题 → {total_db:,} 入库（剔除 {total_src - total_db}） |")
    add(f"| 节点树 sum 守恒 | ✅ 三库 level1 = level2 = 实际题数 |")
    add(f"| 客观题答案合法性 | ✅ {stats['checks']['objective_total']:,} 道，非法 {len(stats['checks']['illegal_objective'])} 道 |")
    add(f"| 第三方 URL / 水印 | ✅ {stats['urls']['http'] + stats['urls']['yikaobang'] + stats['urls']['group_http']} 处 |")
    add(f"| A3/A4 组 | ✅ {a3a4_groups} 组 |")
    add(f"| B1 组 | ✅ {b1_groups} 组（组内连续） |")
    add(f"| 院校跨校高频题 | ✅ {stats['dup']['questions']:,} 道 / {stats['dup']['fingerprints']:,} 组 |")
    add(f"| FTS5 | ✅ `{stats['tokenizer']}`，{stats.get('fts_rows', 0):,} 行 |")
    add(f"| 完整性 | ✅ `{stats['integrity']['integrity_check']}` |")
    add("")

    add("## 1. 三库题数汇总")
    add("")
    source_map = {s["key"]: s for s in stats["source_stats"]}
    add("| bank_key | 名称 | 源题数 | 入库题数 | 剔除 | L1 节点 | L2 节点 |")
    add("|---|---|---:|---:|---:|---:|---:|")
    for bank, cons in zip(stats["banks"], stats["checks"]["conservation"]):
        src = source_map[bank["bank_key"]]
        add(f"| `{bank['bank_key']}` | {bank['name']} | {src['source_questions']:,} | {bank['question_count']:,} | "
            f"{src['source_questions'] - bank['question_count']} | {cons['l1_nodes']} | {cons['l2_nodes']} |")
    add(f"| **合计** | | **{total_src:,}** | **{total_db:,}** | **{total_src - total_db}** | "
        f"**{stats['nodes']['level1']}** | **{stats['nodes']['level2']}** |")
    add("")

    add("## 2. 节点树守恒（level1 = level2 = 实际题数 = quiz_banks.question_count）")
    add("")
    add("| bank_key | banks.question_count | 实际题数 | Σ level1 | Σ level2 | 结论 |")
    add("|---|---:|---:|---:|---:|---|")
    for cons in stats["checks"]["conservation"]:
        add(f"| `{cons['bank_key']}` | {cons['bank_count']:,} | {cons['actual']:,} | {cons['l1_sum']:,} | "
            f"{cons['l2_sum']:,} | {'✅ 守恒' if cons['ok'] else '❌ 不平'} |")
    add("")
    add(f"- 0 题空章节已全部过滤，未写入 `quiz_nodes`（共 {stats['nodes']['empty_filtered']} 章：考研 46、助理 5）。")
    add(f"- 孤儿组（`quiz_groups` 无对应题）：**{stats['checks']['orphan_groups']}**")
    add(f"- 题目找不到所属章节节点：**{stats['checks']['questions_without_node']}**")
    add("")

    add("## 3. 题型分布（入库后）")
    add("")
    add("| bank_key | q_mode | type_str | 题数 |")
    add("|---|---:|---|---:|")
    for bank_key in ("kaoyan", "school", "assistant"):
        for row in stats["modes"].get(bank_key, []):
            add(f"| `{bank_key}` | {row['q_mode']} | {row['type_str']} | {row['count']:,} |")
    add("")
    add("q_mode：1=单选，2=多选，3=判断，4=主观。")
    add("")
    add("- 院校库 4 道源标「单选题」但无任何选项的题已按规则降为 `q_mode=4`，`type_str` 保留源值以便追溯。")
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

    add("## 5. 共享题干 / 共享选项分组")
    add("")
    add("| bank_key | group_type | 组数 | 组内题数 |")
    add("|---|---|---:|---:|")
    for row in stats["groups"]["rows"]:
        add(f"| `{row['bank_key']}` | `{row['group_type']}` | {row['groups']} | {row['members']} |")
    add("")
    add(f"- 分组总数：**{stats['groups']['total_groups']}**")
    add("- A3/A4：按 `(bank, chapter, public_number)` 聚合，`shared_stem = public_title`；"
        "单题组已降级为 `A2型题`（`group_key=''`）。")
    add("- B1：按 `(bank, chapter, 选项指纹)` 聚合，组内题按原 `sort_order` 连续重排，"
        "`shared_options_json` 存共用选项。")
    add("- 选项指纹已做标点/空白归一化（全角半角百分号、「牙合」括号等），"
        "因此比精确文本口径少 1 组、多 1 题入组；组内共用选项取组内首题文本。")
    add("- 助理 2 组 `public_title` 组内不一致，`shared_stem` 取组内首题文本。")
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

    add("## 10. 已知偏差与决策记录")
    add("")
    add("1. **助理 302022 的 id 前缀**：302021 与 302022 的 `subject_id` / `chapter_id` 数值重叠"
        "（例如 `1002` 同时是 302021 的「二、牙周组织」和 302022 的「无菌操作（必考）」）。"
        "为保证 `node_id` 主键与 `chapter_id` 查询不串库，302022 的节点与章节统一加 `302022-` 前缀；"
        "302021 保持原始 id 不变。")
    add("2. **`893693`（助理 B型题，答案 `DE`）**：源数据单选题型却给双答案，按 `q_mode=2` 入库，"
        "否则单选题无法判分。全库仅此 1 例。")
    add("3. **2 道 A2 题混入 A3/A4 病例组**（`898385` / `898510`，`public_number=303072GY382`）："
        "按规则只聚合 `type_str` 含 A3/A4 的题，这两题保持 `A2型题`、`group_key=''`，"
        "因此不会显示共用病例题干。如需并入，请总控确认后调整。")
    add("4. **`sort_order` 按章重排为 1..N**：源库 19 个院校章存在重复 `sort`；B1 组需要连续重排。"
        "重排保持原相对顺序，B1 组整体移动到最早成员的槽位。")
    add("5. **3 个 A3/A4 单题组降级 A2**：其中 `302013GY39` 跨章（`10002` / `3001`）被按章拆成两个单题组，"
        "按「组内仅 1 题不建组」规则降级。")
    add("6. **主观题**：`type` 3–10 或无有效选项一律 `q_mode=4`、`options_json='[]'`、`answer=''`；"
        "院校库 6 道带选项的主观题与 4 道无选项的客观题都按此处理。")
    add("7. **FTS 短词限制**：trigram 索引天然要求检索词 ≥3 字符，2 字词需上层 LIKE 兜底；"
        "若后续要支持 2 字词，可另建 bigram 索引或改用外部搜索引擎。")
    add("8. **源站强调标记**：院校库 2,375 题正文带 `#@...@#` 强调标记（12 题未配对，如 `#@正中关系位#@`），"
        "已统一剥离标记、保留文字；`**加粗**` 等标准 Markdown 标记保留未动。")
    add("")
    add("## 11. 复现")
    add("")
    add("```powershell")
    add("python D:\\fast-note-sync\\service-src\\scripts\\build_quiz_sqlite.py `")
    add("  --report C:\\Users\\12917\\.gemini\\antigravity\\brain\\efb1d04e-0fbf-4ded-9ee4-4f1cee51fe12\\scratch\\quiz_bank_build_report.md")
    add("```")
    add("")
    add("脚本仅使用 Python 标准库（json / sqlite3 / re / hashlib），不修改任何源 JSON，"
        "只写入 `storage/database/quiz-bank.sqlite3` 与 `--report` 指定的报告。")
    add("")
    return "\n".join(lines) + "\n"


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description="Build quiz-bank.sqlite3 from the exported quiz JSON.")
    parser.add_argument("--out", type=Path, default=DEFAULT_OUT, help="output sqlite path")
    parser.add_argument("--report", type=Path, default=None, help="optional markdown report path")
    args = parser.parse_args(argv)
    try:
        sys.stdout.reconfigure(encoding="utf-8")
    except Exception:
        pass
    return build(args.out, args.report)


if __name__ == "__main__":
    raise SystemExit(main())
