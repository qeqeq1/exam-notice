#!/usr/bin/env python3
"""exam-notice 客户端示例：只用标准库，直接复制可用。

用法：
    set NJ_KEY_ID=local
    set NJ_KEY_SECRET=<密钥>
    python client.py 202401010001
    python client.py --exams
    python client.py --notices

座位查询只接学号，不接受姓名。

服务地址默认 http://127.0.0.1:8081，用环境变量 NJ_BASE 覆盖。
"""

import hashlib
import hmac
import json
import os
import sys
import time
import urllib.parse
import urllib.request
import uuid

BASE = os.environ.get("NJ_BASE", "http://127.0.0.1:8081")
KEY_ID = os.environ.get("NJ_KEY_ID", "")
SECRET = os.environ.get("NJ_KEY_SECRET", "")


class ExamClient:
    def __init__(self, base, key_id, secret, timeout=15):
        self.base = base.rstrip("/")
        self.key_id = key_id
        self.secret = secret
        self.timeout = timeout

    def _sign(self, method, path, raw_query, ts, nonce):
        # 五行原文，顺序固定，缺一不可，也别加空格。
        canonical = "\n".join([method.upper(), path, raw_query, ts, nonce])
        digest = hmac.new(self.secret.encode(), canonical.encode(), hashlib.sha256)
        return digest.hexdigest()

    def get(self, path, params=None):
        # params 里的值由 urlencode 负责转义，签名用的是转义之后的原文，
        # 所以这里只编码一次，后面拼 URL 也用同一份。
        raw_query = urllib.parse.urlencode(params or {})
        ts = str(int(time.time()))
        # 每次请求都要换随机串，同一串重复使用会被判为重放。
        nonce = uuid.uuid4().hex

        headers = {
            "X-Key-Id": self.key_id,
            "X-Timestamp": ts,
            "X-Nonce": nonce,
            "X-Signature": self._sign("GET", path, raw_query, ts, nonce),
            "Accept": "application/json",
        }
        url = self.base + path + ("?" + raw_query if raw_query else "")
        req = urllib.request.Request(url, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                return json.loads(resp.read().decode())
        except urllib.error.HTTPError as e:
            body = e.read().decode(errors="replace")
            raise SystemExit("HTTP %d %s\n%s" % (e.code, e.reason, body))

    def seat(self, sid):
        return self.get("/api/v1/seat", {"sid": sid})

    def exams(self):
        return self.get("/api/v1/exams")

    def notices(self, limit=20, category=None, keyword=None):
        params = {"limit": limit}
        if category:
            params["category"] = category
        if keyword:
            params["q"] = keyword
        return self.get("/api/v1/notices", params)


def main(argv):
    if not KEY_ID or not SECRET:
        raise SystemExit("先设置环境变量 NJ_KEY_ID 与 NJ_KEY_SECRET")
    cli = ExamClient(BASE, KEY_ID, SECRET)

    if not argv:
        print(json.dumps(cli.get("/api/v1/meta"), ensure_ascii=False, indent=2))
    elif argv[0] == "--exams":
        data = cli.exams()
        for e in data["exams"]:
            print("%s %s  %s  %s 座位 %d" % (
                e["exam_date"], e["exam_start"], e["course"], e["location"], e["seats"]))
    elif argv[0] == "--notices":
        data = cli.notices(limit=int(argv[1]) if len(argv) > 1 else 5)
        print("共 %d 条" % data["total"])
        for n in data["items"]:
            print("%s  %s  %s" % (n["date"], n["category"], n["title"][:60]))
    else:
        print(json.dumps(cli.seat(sid=argv[0]), ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main(sys.argv[1:])
