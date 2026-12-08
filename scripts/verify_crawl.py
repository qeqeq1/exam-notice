"""独立核对抓取结果。

不调用项目里的任何解析代码，直接读缓存下来的原始 HTML 与下载下来的 xlsx，
与 data/notices.json 逐项比对。

用法：python scripts/verify_crawl.py
需要：openpyxl（只用于读 xlsx）
"""

import glob
import html
import json
import os
import random
import re
import sys

import openpyxl

DATA = "data/notices.json"
CACHE = "cache"
FILES = "data/files"

SID = re.compile(r"^[0-9A-Za-z]{6,20}$")
DATE = re.compile(r"^\d{4}-\d{2}-\d{2}$")
CTRL = re.compile(r"[\x00-\x08\x0e-\x1f]")

fails = []


def check(name, ok, detail=""):
    print(("  通过  " if ok else "  失败  ") + name + (("  " + detail) if detail else ""))
    if not ok:
        fails.append(name)


def is_sid(s):
    return bool(SID.match(s)) and sum(c.isdigit() for c in s) >= 6


def load():
    return json.load(open(DATA, encoding="utf-8"))


def norm(v):
    if v is None:
        return ""
    s = str(v).strip()
    return s[:-2] if s.endswith(".0") else s


# ---------------------------------------------------------------- 列表页
def verify_list(items):
    print("\n[1] 列表页独立解析")
    pat_a = re.compile(r"""<a[^>]*href=["']([^"']+)["'][^>]*?(?:title=["']([^"']*)["'])?[^>]*>(.*?)</a>""", re.S)
    pat_span = re.compile(r"<span[^>]*>(.*?)</span>", re.S)
    found = {}
    for f in glob.glob(os.path.join(CACHE, "*.html")):
        raw = open(f, encoding="utf-8", errors="ignore").read()
        m = re.search(r'<ul[^>]*class="[^"]*news_ul[^"]*"[^>]*>(.*?)</ul>', raw, re.S)
        if not m:
            continue
        for li in re.findall(r"<li[^>]*>(.*?)</li>", m.group(1), re.S):
            a = pat_a.search(li)
            if not a:
                continue
            href, title_attr, inner = a.group(1), (a.group(2) or "").strip(), a.group(3)
            title = title_attr or html.unescape(re.sub(r"<[^>]+>", "", inner)).strip()
            date = ""
            for s in pat_span.findall(li):
                t = html.unescape(re.sub(r"<[^>]+>", "", s)).strip()
                if DATE.match(t):
                    date = t
            if href.startswith("/") and href.endswith("page.htm"):
                found.setdefault(href, {"title": title, "date": date})
    mine = {n["path"]: n for n in items}
    check("条目数一致", len(found) == len(mine), "独立 %d，接口 %d" % (len(found), len(mine)))
    check("无多余条目", not (set(found) - set(mine)), str(list(set(found) - set(mine))[:3]))
    check("无缺失条目", not (set(mine) - set(found)), str(list(set(mine) - set(found))[:3]))
    diff = [p for p in found if p in mine and (
        found[p]["title"] != mine[p]["title"] or found[p]["date"] != mine[p]["date"])]
    check("标题与日期一致", not diff, "%d 条不一致" % len(diff))
    return found


# ---------------------------------------------------------------- 签到单
def read_sheet_rows(path):
    """返回 [(sheet, 考场号, 座位号, 学号, 姓名, 班级, 教室, 教师)]"""
    wb = openpyxl.load_workbook(path, data_only=True)
    out = []
    for ws in wb.worksheets:
        rows = list(ws.iter_rows(values_only=True))
        hi, hdr = None, None
        for i, r in enumerate(rows[:12]):
            cells = [norm(c) for c in r]
            if "学号" in cells:
                hi, hdr = i, cells
                break
        if hi is None:
            continue
        idx = {k: hdr.index(k) for k in hdr if k in ("座位号", "学号", "姓名", "班级", "考场", "任课教师", "教室")}
        room = ""
        for r in rows[hi + 1:]:
            cells = [norm(c) for c in r]
            sid = cells[idx["学号"]] if "学号" in idx and idx["学号"] < len(cells) else ""
            if not is_sid(sid):
                continue
            rn = cells[idx["考场"]] if "考场" in idx and idx["考场"] < len(cells) else ""
            if rn:
                room = rn
            out.append((
                ws.title, room or ws.title,
                cells[idx["座位号"]] if "座位号" in idx and idx["座位号"] < len(cells) else "",
                sid,
                cells[idx["姓名"]] if "姓名" in idx and idx["姓名"] < len(cells) else "",
                cells[idx["班级"]] if "班级" in idx and idx["班级"] < len(cells) else "",
                cells[idx["教室"]] if "教室" in idx and idx["教室"] < len(cells) else "",
                cells[idx["任课教师"]] if "任课教师" in idx and idx["任课教师"] < len(cells) else "",
            ))
    return out


def verify_roster(items):
    print("\n[2] 签到单独立解析")
    bykey = {n["roster"]["file_key"]: n for n in items if n.get("roster")}
    check("签到单数量", len(bykey) == len(glob.glob(os.path.join(FILES, "*.xlsx"))),
          "%d 份" % len(glob.glob(os.path.join(FILES, "*.xlsx"))))
    allrows = {}
    for f in sorted(glob.glob(os.path.join(FILES, "*.xlsx"))):
        key = os.path.basename(f)[:-5]
        rows = read_sheet_rows(f)
        allrows[key] = rows
        n = bykey.get(key)
        if not n:
            check("附件 %s 有对应通知" % key, False)
            continue
        per = {}
        for r in rows:
            per[r[1]] = per.get(r[1], 0) + 1
        grp = {g["room_no"]: len(g["people"]) for g in n["roster"]["groups"]}
        check("%s 人数与分组" % n["course"][:14],
              len(rows) == n["roster"]["seats"] and per == grp,
              "表格 %d 人 / %d 场，接口 %d 人 / %d 场" % (len(rows), len(per), n["roster"]["seats"], len(grp)))
    return allrows


# ---------------------------------------------------------------- 逐人
def verify_seats(items, allrows):
    print("\n[3] 逐人比对座位号、姓名、考场、教室、班级，逐考场比对任课教师")
    bykey = {n["roster"]["file_key"]: n for n in items if n.get("roster")}
    total, bad, badt, samples = 0, [], [], []
    for key, rows in allrows.items():
        n = bykey.get(key)
        if not n:
            continue
        idx = {(r[3], r[1]): r for r in rows}
        room_teachers = {}
        for r in rows:
            if r[7]:
                room_teachers.setdefault(r[1], set()).add(r[7])
        for g in n["roster"]["groups"]:
            want = room_teachers.get(g["room_no"], set())
            got = {t for t in (g.get("teacher", "") or "").split("/") if t}
            if want != got:
                badt.append((n["course"], g["room_no"], sorted(want), sorted(got)))
            for p in g["people"]:
                total += 1
                src = idx.get((p["sid"], g["room_no"]))
                if src is None:
                    bad.append((n["course"], p["sid"], "表格里找不到"))
                    continue
                # 表头缺列时接口应返回空串，不能落到别的列
                if (p["seat"], p["name"], g["room"], p.get("klass", "")) != (src[2], src[4], src[6], src[5]):
                    bad.append((n["course"], p["sid"],
                                (src[2], src[4], src[6], src[5]),
                                (p["seat"], p["name"], g["room"], p.get("klass", ""))))
                samples.append((n["course"], p, g))
    check("逐人一致", not bad, "%d/%d" % (total - len(bad), total))
    check("任课教师与表格一致", not badt, "%d 个考场" % len(badt))
    for b in (bad + badt)[:5]:
        print("      ", b)
    print("       抽样：")
    random.seed(20261208)
    for course, p, g in random.sample(samples, 5):
        print("         %-14s %s %s %s 座 %s %s" % (course[:14], p["sid"], p["name"], p["seat"], g["room_no"], g["room"]))


# ---------------------------------------------------------------- 两份来源交叉
def verify_cross(items):
    print("\n[4] 公告考场表与签到单交叉核对")
    for n in items:
        if not n.get("roster"):
            continue
        page = {r["room_no"]: int(r["count"]) for r in n["rooms"] if (r.get("count") or "").isdigit()}
        grp = {g["room_no"]: len(g["people"]) for g in n["roster"]["groups"]}
        same = page == grp
        check("%s 逐考场人数" % n["course"][:14], same,
              "公告合计 %d，名单合计 %d%s" % (sum(page.values()), sum(grp.values()),
                                        "" if same else "，差异 " + str({k: (page.get(k), grp.get(k)) for k in set(page) | set(grp) if page.get(k) != grp.get(k)})))
        check("%s 考场数与分组数" % n["course"][:14], len(n["rooms"]) == len(n["roster"]["groups"]),
              "%d / %d" % (len(n["rooms"]), len(n["roster"]["groups"])))


# ---------------------------------------------------------------- 字段巡检
def verify_fields(items):
    print("\n[5] 字段巡检")
    check("条目非空", len(items) > 0, "%d 条" % len(items))
    check("栏目全部填充", all(n.get("column") for n in items),
          str({n.get("column") or "(空)" for n in items}))
    check("路径均为文章页", all(n["path"].endswith("page.htm") for n in items))
    check("状态取值合法", all(n.get("status") in ("ok", "gone", "error") for n in items),
          str({n["status"] for n in items}))
    noise = ["研究生院简介", "当前位置", "他山之石", "下载专区", "机构设置"]
    check("正文无站点导航", not [n for n in items if n.get("text") and any(k in n["text"] for k in noise)])
    check("正文无控制字符", not [n for n in items if n.get("text") and CTRL.search(n["text"])])
    check("正常页均有日期", not [n for n in items if n["status"] == "ok" and not n.get("date")])
    check("附件均指向 /_upload/", not [n for n in items for a in (n.get("attachments") or []) if "/_upload/" not in a["url"]])

    exams = [n for n in items if n.get("is_exam")]
    okpages = [n for n in exams if n["status"] == "ok"]
    check("考试页有日期与时刻", all(n.get("exam_date") and n.get("exam_start") and n.get("exam_end") for n in okpages),
          "%d 场" % len(okpages))
    check("考试页有课程名", all(n.get("course") for n in okpages))
    badloc = []
    for n in okpages:
        loc = n.get("location") or ""
        if not loc or "\t" in loc or len(loc) > 60 or any(k in loc for k in ("考场", "学号", "人数", "教师")):
            badloc.append((n["course"], loc))
    check("考试地点干净", not badloc, str(badloc[:3]))
    holes = []
    for n in items:
        if not n.get("roster"):
            continue
        for g in n["roster"]["groups"]:
            nums = [int(p["seat"]) for p in g["people"] if p["seat"].isdigit()]
            if nums and (min(nums) != 1 or max(nums) != len(nums) or len(set(nums)) != len(nums)):
                holes.append((n["course"], g["room_no"]))
    check("各考场座位号从 1 连续", not holes, str(holes[:3]))

    print("\n       考试条目：")
    for n in exams:
        if n["status"] != "ok":
            continue
        print("         %-16s %s %s-%s %-30s 座位 %-5d 考场 %-3d 签到单时间 %s" % (
            n["course"][:16], n["exam_date"], n["exam_start"], n["exam_end"], (n.get("location") or "")[:30],
            n["roster"]["seats"] if n.get("roster") else 0,
            len(n["roster"]["groups"]) if n.get("roster") else 0,
            ("%s-%s" % (n["roster"].get("sheet_start"), n["roster"].get("sheet_end")))
            if n.get("roster") and n["roster"].get("sheet_start") else "-"))


def main():
    if not os.path.exists(DATA):
        print("找不到 " + DATA + "，先运行 examd crawl")
        return 1
    items = load()["items"]
    verify_list(items)
    rows = verify_roster(items)
    verify_seats(items, rows)
    verify_cross(items)
    verify_fields(items)
    print("\n结论：" + ("全部通过" if not fails else "失败 %d 项：%s" % (len(fails), "；".join(fails))))
    return 0 if not fails else 1


if __name__ == "__main__":
    sys.exit(main())
