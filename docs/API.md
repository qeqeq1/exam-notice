# 接入文档

面向调用方。说明如何取得凭据、如何签名、每个接口返回什么，以及容易出错的地方。

服务内部实现不在本文范围，见 `README.md`。

## 0. 当前部署

本文示例对应当前运行的这个实例，换部署时只改地址与凭据。

| 项 | 值 |
|---|---|
| 服务地址 | `http://127.0.0.1:8081` |
| `base_path` | 空，接口在根路径下 |
| 凭据名 | `local` |
| 密钥 | 由部署方单独交付，不写入本文 |
| 管理权限 | 有 |
| 调用限额 | 600 次每分钟，突发 120 次 |
| 学号限额 | 每分钟 300 个不同学号 |
| 数据存储 | `sqlite`，`data/examd.db` |
| 座位查询 | 只接受学号，参数名 `sid`，不收姓名 |
| 数据生成时间 | `2026-12-08 22:20:57` |
| 数据规模 | 146 条通知，6 份签到单，3824 个座位，3208 个学号 |

数据每两小时抓取一次，抓取时刻为 07:00 09:00 11:00 13:00 15:00 17:00。抓取完成后接口立即读到新数据，不需要重启。

## 1. 三步拿到第一条数据

### 第一步：准备凭据

向部署方索取凭据名与密钥。密钥形如 64 位十六进制字符串。

```sh
export NJ_BASE=http://127.0.0.1:8081
export NJ_KEY_ID=local
export NJ_KEY_SECRET=<你的密钥>
```

### 第二步：算签名

签名是对五行固定原文做 HMAC-SHA256，输出小写十六进制：

```
GET
/api/v1/seat
sid=202401010001
1765200000
9f2c1d7a4b3e5f60718293a4b5c6d7e8
```

本文第 2 节给出各语言的完整实现，第 9 节给出可直接运行的文件。

### 第三步：发请求

```sh
curl -sS "http://127.0.0.1:8081/api/v1/seat?sid=202401010001" \
  -H "X-Key-Id: $NJ_KEY_ID" \
  -H "X-Timestamp: 1765200000" \
  -H "X-Nonce: 9f2c1d7a4b3e5f60718293a4b5c6d7e8" \
  -H "X-Signature: <按上文五行原文算出的签名>"
```

返回：

```json
{
  "query": "202401010001",
  "count": 1,
  "hits": [
    {
      "course": "矩阵分析与计算II",
      "exam_date": "2026-12-13",
      "exam_start": "14:30",
      "exam_end": "16:30",
      "location": "第 I 教学楼",
      "room_no": "第3考场",
      "room": "I-105",
      "seat": "39",
      "sid": "202401010001",
      "name": "潘祥荣",
      "teacher": "李宝成",
      "notice_id": "9413e8547af5",
      "notice_url": "https://gs.example.edu.cn/bc/61/c4531a375905/page.htm",
      "source_file": "6dd547fd2b53",
      "source_url": "https://gs.example.edu.cn/_upload/article/files/39/fb/3dce33d9451aa1821a1d2d1e7bd0/4b1327ba-bda1-4c20-8f02-ce761d72785e.xlsx",
      "past": false
    }
  ]
}
```

上面这条命令不能直接复制，因为示例签名对应的时间戳已经过期。实际请求每次都要重新计算，见第 2 节。

## 2. 请求签名

### 2.1 四个请求头

每个请求都要带齐，缺任意一个返回 401。

| 请求头 | 内容 | 说明 |
|---|---|---|
| `X-Key-Id` | 凭据名 | 例如 `local` |
| `X-Timestamp` | 当前 Unix 秒 | 十进制整数，不是毫秒 |
| `X-Nonce` | 随机串 | 每次请求唯一，同一凭据下 10 分钟内不要重复；重复时按 2.6 节回放首次响应 |
| `X-Signature` | 签名 | HMAC-SHA256 结果的小写十六进制 |

### 2.2 五行原文

用换行符 `\n` 连接下列五行，顺序固定，行首行尾不得有空格：

```
第 1 行  HTTP 方法，大写，例如 GET
第 2 行  请求路径，含 base_path，与实际发送的一致，例如 /api/v1/seat
第 3 行  原始查询串，即 URL 中 ? 之后的原样字节，例如 sid=202401010001
第 4 行  X-Timestamp 的值，例如 1765200000
第 5 行  X-Nonce 的值，例如 9f2c1d7a4b3e5f60718293a4b5c6d7e8
```

签名计算：

```
signature = hex(HMAC-SHA256(secret, 五行原文))
```

原文末尾不加换行。没有查询串时第 3 行为空行，不是省略该行。

### 2.3 伪代码

```
canonical = method.upper() + "\n" + path + "\n" + raw_query + "\n" + timestamp + "\n" + nonce
signature = hmac_sha256(key=secret, message=canonical).hex()
```

### 2.4 关于第 3 行

第 3 行必须与 URL 中实际出现的字节完全一致，包括百分号编码。做法是先编码一次，编码结果同时用于签名和拼接 URL，不要编码两次，也不要用服务端解码后的值去签名。

学号是纯 ASCII，不涉及编码。带中文的参数出现在通知列表的分类筛选上，例如按分类查考试安排：

```
path        /api/v1/notices
raw_query   category=%E8%80%83%E8%AF%95%E5%AE%89%E6%8E%92&limit=20
URL         http://127.0.0.1:8081/api/v1/notices?category=%E8%80%83%E8%AF%95%E5%AE%89%E6%8E%92&limit=20
```

参数顺序也要与 URL 中一致。签名不做参数排序归一化。

### 2.5 关于第 2 行

`base_path` 非空时，第 2 行必须带上它。例如部署在 `/exam` 下，实际请求 `http://host/exam/api/v1/seat`，则第 2 行为 `/exam/api/v1/seat`。

### 2.6 校验规则

服务端按下列顺序校验，第 1 至 4 步任一步失败即返回 401，后续步骤不再执行：

1. 四个请求头是否齐全
2. 凭据名是否存在
3. `X-Timestamp` 是否为整数，与服务端时间相差是否不超过 5 分钟
4. 签名是否与重算结果一致
5. `X-Nonce` 在该凭据下是否在 10 分钟内用过

通过之后才进入限流判断。因此签名错误不会被计入调用次数，但会记入该凭据的鉴权失败计数，可在管理接口 `audit` 中查看。

第 5 步不通过不算校验失败。同一个随机串在 10 分钟内第二次出现时，服务端不执行接口逻辑，直接把第一次的响应原样发回，并在响应头加 `X-Replay: 1`。反向代理在连接层重发、客户端超时重试都属于这种情况，回 401 会把正常调用判成失败。

有两种情况无法回放，此时返回 409，需要换一个新的随机串重新发起：

| 情形 | `error` |
|---|---|
| 第一次请求还没处理完 | `同一个随机串的请求正在处理，请用新的随机串重新发起` |
| 第一次的响应超过 1 MiB，未保留快照 | `首次请求的响应未保留，请用新的随机串重新发起` |

回放只发回已有的响应，不重复执行接口逻辑，也不会重复计入调用次数，因此不会出现「重试把抓取触发两次」这类问题。

### 2.7 密钥与系统时间的两个前提

1. 调用方所在机器的系统时间必须准确，误差超过 5 分钟全部请求失败。
2. 密钥不通过接口下发。遗失只能由部署方在管理后台吊销后重新签发。

## 3. 接口总览

全部为 `GET`，全部返回 `application/json; charset=utf-8`，全部带 `Cache-Control: no-store`。

| 路径 | 签名 | 说明 |
|---|---|---|
| `/healthz` | 不需要 | 存活检查 |
| `/api/v1/meta` | 需要 | 服务信息与数据规模 |
| `/api/v1/seat` | 需要 | 座位查询，核心接口 |
| `/api/v1/exams` | 需要 | 有座位数据的考试列表 |
| `/api/v1/exams/{id}` | 需要 | 单场考试详情与各考场人数 |
| `/api/v1/notices` | 需要 | 通知列表，支持分类与关键词 |
| `/api/v1/notices/{id}` | 需要 | 单条通知详情 |
| `/api/v1/files/{key}` | 需要 | 源文件下载，返回原始 xlsx |

## 4. `/healthz`

不需要签名，可用于探活。返回 200 与三项信息。

```json
{"ok":true,"version":"1.0.0","generated_at":"2026-12-08 17:00:04"}
```

`generated_at` 是当前数据集的生成时间，不是当前时间。用它可以判断数据是否陈旧。

## 5. `/api/v1/meta`

服务自述。接入方通常在启动时调用一次，用来确认地址与凭据正确、读取数据规模。

```json
{
  "service": "exam-notice",
  "version": "1.0.0",
  "base_path": "",
  "generated_at": "2026-12-08 17:00:04",
  "stats": {
    "generated_at": "2026-12-08 17:00:04",
    "notices": 146,
    "exams": 18,
    "seats": 3824,
    "students": 3208,
    "names": 3166,
    "exams_with_roster": 6
  },
  "source_files": true,
  "endpoints": [
    "GET /api/v1/seat?sid=<学号>",
    "GET /api/v1/exams",
    "GET /api/v1/exams/{id}",
    "GET /api/v1/notices",
    "GET /api/v1/notices/{id}",
    "GET /api/v1/files/{key}",
    "GET /healthz"
  ]
}
```

| 字段 | 说明 |
|---|---|
| `base_path` | 反代前缀，签名第 2 行要用到 |
| `stats.notices` | 通知总条数 |
| `stats.exams` | 判定为考试安排的公告条数 |
| `stats.exams_with_roster` | 其中签到单解析成功、有座位数据的场次 |
| `stats.seats` | 座位记录总数 |
| `stats.students` | 不同学号数 |
| `stats.names` | 不同姓名数 |
| `source_files` | 是否开放 `/api/v1/files/{key}` |

`stats.exams` 与 `/api/v1/exams` 返回的条数不同，前者是公告条数，后者只含有座位的场次。当前分别是 18 与 6。

## 6. `/api/v1/seat`

座位查询。这是调用方最常用的接口。

### 6.1 请求参数

| 参数 | 必填 | 说明 |
|---|---|---|
| `sid` | 必填 | 学号，大小写不敏感，前后空白会去掉 |

不传 `sid` 或传空返回 400。

### 6.2 只收学号

这个接口只接受学号，不接受姓名。参数里也没有 `name`，传了会被忽略。

这样处理的原因：学号与姓名在形态上会重叠，单词形式的拉丁姓名（例如 `IVANOV`）与学号一样是字母数字组合，靠形状猜必然有误判，判错的后果是把姓名当学号去查，返回空结果，看起来像"数据缺失"。与其猜，不如让调用方明确传学号。

传姓名不会报错，只会查不到：姓名与任何学号都不相等，`count` 为 0。

学号的编码标准是 12 位，第 1 位学生类别，第 2 至 3 位入学年份，后 6 位单位码、专业序号、班级序号与流水号；另有 `JY` 前缀的 14 位形式。接口不校验这个格式，学号对不对由数据决定：查不到就是查不到，不会因为格式像就去姓名索引里找。

### 6.3 响应字段

| 字段 | 说明 |
|---|---|
| `query` | 原样回显查询值 |
| `count` | 命中条数 |
| `hits[]` | 命中列表，未考的排在前面，同状态按考试时间升序 |
| `hits[].course` | 课程名 |
| `hits[].exam_date` | 考试日期，`YYYY-MM-DD` |
| `hits[].exam_start` | 开始时刻，`HH:MM` |
| `hits[].exam_end` | 结束时刻，`HH:MM` |
| `hits[].location` | 楼栋，例如 `第 I 教学楼` |
| `hits[].room_no` | 考场编号，例如 `第3考场` |
| `hits[].room` | 教室号，例如 `I-105` |
| `hits[].seat` | 座位号 |
| `hits[].sid` | 学号 |
| `hits[].name` | 姓名 |
| `hits[].klass` | 班级，签到单未提供该列时缺省 |
| `hits[].teacher` | 监考教师，缺省时不出现 |
| `hits[].notice_id` | 对应通知的 ID，可用于取详情 |
| `hits[].notice_url` | 研究生院官网原文地址 |
| `hits[].source_file` | 签到单文件键，可用于下载 |
| `hits[].source_url` | 签到单原文的上游地址，可直接下载，不经过本服务 |
| `hits[].past` | 考试是否已过，按服务器当天日期判断 |

### 6.4 无结果

查询不到不返回 404，返回 200 与空列表。调用方按 `count` 判断。

```json
{"query":"000000000000","count":0,"hits":[]}
```

### 6.5 同一学号多条

一个学号可能命中多场考试。例如同时选修两门课，`count` 为 2，`hits` 按考试时间排序。调用方应遍历整个列表，不要只取第一条。

## 7. `/api/v1/exams`

有座位数据的考试列表，按日期升序，未考的在前。

```json
{
  "generated_at": "2026-12-08 17:00:04",
  "exams": [
    {
      "id": "9413e8547af5",
      "course": "矩阵分析与计算II",
      "exam_date": "2026-12-13",
      "exam_start": "14:30",
      "exam_end": "16:30",
      "location": "第 I 教学楼",
      "term": "2026-2027学年秋学期",
      "seats": 306,
      "rooms": 5,
      "source_file": "6dd547fd2b53",
      "source_url": "https://gs.example.edu.cn/_upload/article/files/39/fb/3dce33d9451aa1821a1d2d1e7bd0/4b1327ba-bda1-4c20-8f02-ce761d72785e.xlsx",
      "notice_url": "https://gs.example.edu.cn/bc/61/c4531a375905/page.htm",
      "notice_title": "2026-2027学年秋学期研究生矩阵分析与计算II课程考试安排",
      "past": false
    }
  ]
}
```

| 字段 | 说明 |
|---|---|
| `id` | 通知 ID，等价于 `/api/v1/exams/{id}` 的路径参数 |
| `seats` | 该场考试座位总数 |
| `rooms` | 考场数 |
| `past` | 是否已过 |

当前返回 6 场。有考试安排公告但签到单未解析成功的场次不在其中。

## 8. `/api/v1/exams/{id}`

单场考试详情，含各考场人数。`id` 来自上一接口或座位查询结果。

```json
{
  "id": "9413e8547af5",
  "course": "矩阵分析与计算II",
  "exam_date": "2026-12-13",
  "exam_start": "14:30",
  "exam_end": "16:30",
  "location": "第 I 教学楼",
  "term": "2026-2027学年秋学期",
  "seats": 306,
  "rooms": [
    {"room_no": "第1考场", "room": "I-101", "teacher": "李宝成", "count": 62},
    {"room_no": "第2考场", "room": "I-102", "teacher": "李宝成", "count": 61},
    {"room_no": "第3考场", "room": "I-105", "teacher": "李宝成", "count": 61},
    {"room_no": "第4考场", "room": "I-106", "teacher": "王凯", "count": 61},
    {"room_no": "第5考场", "room": "I-201", "teacher": "王凯", "count": 61}
  ],
  "notice_url": "https://gs.example.edu.cn/bc/61/c4531a375905/page.htm",
  "notice_title": "2026-2027学年秋学期研究生矩阵分析与计算II课程考试安排",
  "source_file": "6dd547fd2b53",
  "source_name": "2026-2027学年秋学期矩阵分析与计算II签到单.xlsx",
  "source_url": "https://gs.example.edu.cn/_upload/article/files/39/fb/3dce33d9451aa1821a1d2d1e7bd0/4b1327ba-bda1-4c20-8f02-ce761d72785e.xlsx",
  "sheet_start": "",
  "sheet_end": ""
}
```

| 字段 | 说明 |
|---|---|
| `rooms[]` | 各考场，不包含逐人名单 |
| `rooms[].teacher` | 监考教师，签到单未标注时为缺省 |
| `source_name` | 签到单原始文件名 |
| `source_url` | 签到单原文的上游地址，可直接下载，不经过本服务 |
| `sheet_start` | 签到单抬头写的开始时刻，未标注为空串 |
| `sheet_end` | 签到单抬头写的结束时刻，未标注为空串 |

`sheet_start` 与 `exam_start` 偶尔不一致。签到单是逐人座位表，抬头由任课教师填写；公告正文由研究生院发布。两处都以原文返回，由调用方决定采用哪一份。当前 6 场中，高等工程数学Ⅰ 的公告写 `08:25`，签到单抬头写 `08:20`。

没有签到单的通知返回 404。

## 9. `/api/v1/notices`

通知公告列表，带分类计数。

### 9.1 请求参数

| 参数 | 默认 | 说明 |
|---|---|---|
| `limit` | 50 | 条数，最大 300，超过按 300 |
| `offset` | 0 | 偏移，用于翻页 |
| `category` | 空 | 分类，精确匹配 |
| `column` | 空 | 栏目，精确匹配 |
| `q` | 空 | 关键词，只在标题上做不区分大小写的包含匹配 |

`category` 与 `column` 传 `全部` 等价于不传。

### 9.2 响应

```json
{
  "generated_at": "2026-12-08 17:00:04",
  "total": 18,
  "counts": {
    "国际交流": 51,
    "学位与论文": 28,
    "选课与课程": 19,
    "考试安排": 18,
    "项目与课题": 15,
    "考试报名": 7,
    "公示公告": 4,
    "其他通知": 2,
    "学术活动": 2
  },
  "items": [
    {
      "id": "2d5554fffa57",
      "path": "/bd/05/c4531a376069/page.htm",
      "url": "https://gs.example.edu.cn/bd/05/c4531a376069/page.htm",
      "title": "2026-2027学年秋学期研究生高等动力学课程考试安排",
      "date": "2026-12-03",
      "column": "通知公告",
      "category": "考试安排",
      "status": "ok",
      "term": "2026-2027学年秋学期",
      "is_exam": true,
      "course": "高等动力学",
      "exam_date": "2026-12-21",
      "exam_start": "19:00",
      "exam_end": "21:00",
      "location": "第 I 教学楼",
      "attachments": [
        {
          "name": "2026-2027学年秋学期高等动力学签到单.xlsx",
          "url": "https://gs.example.edu.cn/_upload/article/files/42/07/fde2a2314450ae50b11f93b907f0/32c9d9fb-c8de-4686-8798-c51c922f1755.xlsx",
          "ext": ".xlsx"
        }
      ],
      "rooms": [
        {
          "room_no": "第1考场",
          "room": "I-101",
          "sid_start": "202401010005",
          "sid_end": "202401010004",
          "klass": "1班",
          "count": "48",
          "teacher": "莽珊珊"
        }
      ],
      "seat_count": 441
    }
  ]
}
```

`total` 是符合过滤条件的条数，`counts` 是全量数据按分类的计数，不受过滤条件影响。

`counts` 是全量统计，翻页时不需要重复计算，取第一页的结果即可。

列表条目不返回正文 `text`，否则 300 条一次性带出会有几兆。需要正文时按 `id` 调 `/api/v1/notices/{id}`。

### 9.3 条目字段

| 字段 | 说明 |
|---|---|
| `id` | 通知 ID，由原文路径派生，固定不变 |
| `path` | 官网相对路径 |
| `url` | 官网绝对地址 |
| `date` | 发布日期 |
| `column` | 来源栏目 |
| `category` | 按标题关键词归类的分类，规则见 `rules.json` |
| `status` | `ok` 抓取成功；`gone` 详情页已下线，仅有列表信息；`error` 抓取失败 |
| `term` | 学期，从标题提取，提取不到时不出现 |
| `is_exam` | 是否判定为考试安排公告 |
| `text` | 正文纯文本，已去掉标签。只在单条通知接口返回，`gone` 与 `error` 时不出现 |
| `attachments[]` | 正文中的附件链接 |
| `rooms[]` | 公告正文表格里的考场安排，只到学号区间，不含具体座位 |
| `seat_count` | 签到单座位总数，没有签到单时不出现 |

`rooms[]` 与座位查询结果的 `rooms[]` 含义不同：前者是公告正文里的学号区间表，后者是签到单解析出的实际考场人数。需要具体座位必须走 `/api/v1/seat`。

分类当前取值：国际交流、学位与论文、选课与课程、考试安排、项目与课题、考试报名、公示公告、学术活动、其他通知。

## 10. `/api/v1/notices/{id}`

单条通知详情，字段与列表条目相同，另有三处差异：

1. 带 `text` 正文字段，列表里没有。
2. 不含逐人名单。签到单解析结果不随通知返回，只能用 `/api/v1/seat` 按人查。
3. 有签到单时，`seat_count` 一定出现。

未找到返回 404。

## 11. `/api/v1/files/{key}`

下载签到单原始 xlsx。`key` 取自座位结果或考试结果里的 `source_file`，当前共 6 个可用。

只有签到单会被保存到本地并通过本接口提供。通知正文里的其他附件（表格、模板、压缩包）不在本地，`attachments[].url` 是研究生院官网地址，需要时直接向该地址请求，不经过本服务。

响应头：

```
Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
Content-Disposition: attachment; filename="6dd547fd2b53.xlsx"
Cache-Control: private, max-age=600
```

返回的是二进制，不是 JSON。签名方式与其他接口一致。部署配置 `serve_source_files` 为 `false` 时返回 403。

需要绕过本服务时用 `source_url`。座位查询结果与考试接口都带这个字段，值是签到单原文在上游的地址，匿名可直接下载，不需要签名。`-deploy` 生成的配置默认关闭本接口，这种情况下 `source_url` 是唯一途径，`source_file` 用不了。

## 12. 错误响应

JSON 接口的错误体统一为单字段对象：

```json
{"error":"签名不匹配"}
```

| 状态码 | `error` 取值 | 触发条件 |
|---|---|---|
| 400 | `需要提供学号，参数名 sid` | 没传 `sid` 或传了空串 |
| 401 | `缺少调用凭据` | 四个签名头缺任意一个 |
| 401 | `凭据不存在` | `X-Key-Id` 未登记或已吊销 |
| 401 | `时间戳超出允许窗口` | 时间戳非整数，或误差超过 5 分钟 |
| 401 | `签名不匹配` | 重算结果与 `X-Signature` 不一致 |
| 403 | `该凭据无管理权限` | 非管理凭据访问 `/api/v1/admin/` |
| 403 | `该部署未开放源文件下载` | `serve_source_files` 为 false |
| 404 | `没有这条通知` | 通知 ID 不存在 |
| 404 | `该通知没有可解析的签到单` | 该通知无座位数据 |
| 404 | `没有这个源文件` | 文件键不存在 |
| 405 | 纯文本 `Method Not Allowed` | 方法与路由不匹配，不是 JSON |
| 409 | `同一个随机串的请求正在处理，请用新的随机串重新发起` | 重复随机串对应的首次请求还没处理完 |
| 409 | `首次请求的响应未保留，请用新的随机串重新发起` | 首次响应超过 1 MiB，没有保留快照 |
| 429 | `调用过于频繁` | 令牌桶耗尽 |
| 429 | `学号查询次数超出该凭据的每分钟上限` | 不同学号数超限 |
| 500 | 抓取失败的具体信息 | 仅管理接口触发抓取时出现 |

405 与未匹配路由的 404 由 Go 标准库直接返回纯文本，调用方解析 JSON 前应先判断状态码。

## 13. 限流

两层，都按凭据计，不看 IP。校园网出口是共用地址，按 IP 会误伤同一出口的其他用户，也挡不住同一出口的人。

### 13.1 令牌桶

每个凭据一个桶，容量为 `burst`，每秒补充 `rate_per_min / 60` 个令牌，每次请求消耗 1 个。耗尽返回 429 并带 `Retry-After`，单位秒。

当前配置 600 次每分钟、突发 120，即每秒补 10 个，最多攒 120 个。

`/healthz` 不计入限流。

### 13.2 学号窗口

每个凭据统计最近 60 秒内查询过的不同学号数量，超过 `max_sids_per_min` 返回 429。同一学号重复查询只计一次，不消耗额度。现在每次座位查询都是学号查询，因此这个上限对所有座位查询生效。

当前配置 300 个不同学号每分钟。

### 13.3 调整限额

限额存在凭据记录里，由部署方在管理后台修改。已知缺陷：令牌桶的速率与容量在进程内首次调用时固化，改限额对已经调用过的凭据无效，需要重启服务才生效。学号窗口的限额是每次读取的，改完立即生效。

## 14. 管理接口

调用方通常不需要。这里是给运维与后台页面用的，全部要求凭据带 `admin` 标记。

### 14.1 登录

浏览器的会话令牌由 `POST /api/v1/admin/login` 下发，该接口本身不需要签名：

```sh
curl -sS -X POST http://127.0.0.1:8081/api/v1/admin/login \
  -H "Content-Type: application/json" \
  -d '{"id":"local","secret":"<密钥>"}'
```

```json
{
  "ok": true,
  "token": "bG9jYWw.1796762071.64e84571baae41af44dfa8c726480be6bc162de782cc093d4163cf9a57dc5648",
  "expires_at": "2026-12-09 04:34:31",
  "key": {
    "id": "local",
    "admin": true,
    "rate_per_min": 600,
    "burst": 120,
    "max_sids_per_min": 300,
    "note": "默认管理密钥，请按需分发与替换",
    "secret_hint": "c60c…52b3"
  }
}
```

同时写一个 HttpOnly cookie `nx_session`，路径为 `base_path + "/"`，有效期 8 小时。浏览器访问 `/admin/` 后自动携带。

命令行可以用两种方式带令牌，二选一：

```sh
# Authorization 头
curl -sS http://127.0.0.1:8081/api/v1/admin/me -H "Authorization: Bearer <token>"

# Cookie 头，注意要写 nx_session= 前缀
curl -sS http://127.0.0.1:8081/api/v1/admin/me -H "Cookie: nx_session=<token>"
```

令牌用该凭据的密钥签名，校验时重新从凭据库取密钥，因此吊销凭据后已签发的令牌立即失效。登录连续失败 5 次锁定该凭据名 5 分钟。

### 14.2 接口清单

| 方法与路径 | 说明 |
|---|---|
| `POST /api/v1/admin/login` | 换会话令牌，不需要签名 |
| `POST /api/v1/admin/logout` | 清 cookie。令牌无状态，有效期内仍可用 |
| `GET /api/v1/admin/me` | 当前凭据，密钥脱敏 |
| `GET /api/v1/admin/status` | 运行时长、数据摘要、下次抓取时刻、缓存条目、连续失败次数 |
| `GET /api/v1/admin/overview` | 数据规模、分类与栏目计数、附件数、数据目录占用、考试清单 |
| `POST /api/v1/admin/crawl` | 立即抓取。默认异步返回 202 与任务记录，带 `?sync=1` 同步等待 |
| `GET /api/v1/admin/crawls` | 进行中的任务与最近 20 次历史，含阶段、已完成条目、预计剩余 |
| `GET /api/v1/admin/crawl/settings` | 抓取参数：请求间隔、冷启动间隔、并发数 |
| `PATCH /api/v1/admin/crawl/settings` | 改抓取参数，立即生效并写回配置文件 |
| `GET /api/v1/admin/exams/{id}/roster` | 签到单逐人名单，支持按考场与关键词过滤，`format=csv` 导出 |
| `GET /api/v1/admin/notices` | 与公开接口相同 |
| `GET /api/v1/admin/keys` | 凭据列表，含调用计数 |
| `POST /api/v1/admin/keys` | 新增凭据，密钥只在响应里返回一次 |
| `PATCH /api/v1/admin/keys/{id}` | 改限额与备注 |
| `DELETE /api/v1/admin/keys/{id}` | 吊销，立即生效 |
| `GET /api/v1/admin/rules` | 分类规则 |
| `PUT /api/v1/admin/rules` | 保存分类规则，下次抓取生效，不需要重启 |
| `GET /api/v1/admin/audit` | 按凭据统计调用、座位查询、鉴权失败、限流拒绝 |

新增凭据请求体：

```json
{"id":"client-a","note":"某学院门户","rate_per_min":120,"burst":30,"max_sids_per_min":60}
```

`admin` 字段缺省为 `false`，即普通调用凭据。响应里的 `secret` 只出现这一次，之后列表只给前后四位。

### 14.3 逐人名单

`GET /api/v1/admin/exams/{id}/roster`

用途是核对签到单解析结果：返回值来自签到单本身，不是公告正文的学号区间表。公开接口没有任何路径能一次拿到多名学生的信息，这是唯一一条按考试返回全量名单的接口，因此要求管理权限，普通凭据返回 403。

| 参数 | 默认 | 说明 |
|---|---|---|
| `room` | 空 | 考场号，精确匹配，例如 `第7考场` |
| `q` | 空 | 学号或姓名，包含匹配，大小写不敏感 |
| `limit` | 100 | 条数，最大 500 |
| `offset` | 0 | 偏移 |
| `format` | 空 | 传 `csv` 时按当前过滤条件整份导出，忽略分页 |

```json
{
  "id": "bf9f2031ff48",
  "course": "高等工程数学Ⅰ",
  "exam_date": "2026-12-13",
  "seats": 2727,
  "all_total": 2727,
  "total": 60,
  "rooms": [
    {"room_no": "第1考场", "room": "I-201", "teacher": "王恺鹏", "count": 50},
    {"room_no": "第7考场", "room": "I-305", "teacher": "谭康海", "count": 60}
  ],
  "items": [
    {"room_no": "第7考场", "room": "I-305", "teacher": "谭康海", "seat": "1", "sid": "202401010003", "name": "盖志怡", "klass": "4班"}
  ],
  "source_name": "2026-2027学年秋学期高等工程数学Ⅰ签到单.xlsx",
  "source_file": "bf9f2031ff48",
  "source_url": "https://gs.example.edu.cn/_upload/article/files/a9/da/d1822fd64a9ca2e593001c464411/c0dce07e-1ec5-48b5-a1b5-006eb4ab08c2.xlsx"
}
```

`rooms` 始终是全量考场汇总，不受 `room` 与 `q` 影响；`all_total` 是名单总人数，`total` 是过滤后的条数。`items` 保持签到单里的原始行序。

`format=csv` 返回 `text/csv; charset=utf-8`，带 UTF-8 BOM，Excel 直接打开中文不乱码。表头为 `考场号,教室,任课教师,座位号,学号,姓名,班级`。文件名通过 `Content-Disposition` 的 `filename*` 给出，形如 `座位表-高等工程数学Ⅰ.csv`。

没有签到单的通知返回 404。

### 14.4 抓取参数

抓取间隔与并发数可以在后台直接改，不需要重启进程，也不需要改配置文件。

`GET /api/v1/admin/crawl/settings`

```json
{
  "polite_delay_ms": 10000,
  "cold_start_delay_ms": 3000,
  "workers": 5
}
```

| 字段 | 含义 | 取值范围 |
|---|---|---|
| `polite_delay_ms` | 两次请求之间的最小间隔，单位毫秒 | 100 到 600000 |
| `cold_start_delay_ms` | 缓存为空、需要全量抓取时的间隔，单位毫秒；`0` 表示不单独放宽，与 `polite_delay_ms` 一致 | 0 到 600000 |
| `workers` | 详情页并发数 | 1 到 32 |

`polite_delay_ms` 是硬间隔。并发数调到 32 也只有到点取到令牌的那一个请求能发出，实际请求速率不会超过每秒 `1000 / polite_delay_ms` 次。

`PATCH /api/v1/admin/crawl/settings`

请求体三个字段全填，缺省字段按 0 处理并触发校验失败。只改其中一项时，另外两项从 `GET` 的响应里取当前值原样带上。

```sh
curl -sS -X PATCH http://127.0.0.1:8081/api/v1/admin/crawl/settings \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"polite_delay_ms":4000,"cold_start_delay_ms":1500,"workers":6}'
```

```json
{
  "ok": true,
  "settings": {"polite_delay_ms": 4000, "cold_start_delay_ms": 1500, "workers": 6}
}
```

三个字段都立即生效，随后写回配置文件，进程重启后保持：

1. `polite_delay_ms` 与 `cold_start_delay_ms` 只影响后续请求。正在等间隔的抓取协程最多再等一个旧间隔。
2. `workers` 在抓取协程进入详情页时读取一次。保存时正在跑的那一批详情页不受影响，下一批按新并发数展开。
3. 写回的是配置文件，`GET` 返回的是进程内的值，两者在写成功后一致。

校验失败返回 400，`error` 字段是下面三句之一：

| 文案 | 触发条件 |
|---|---|
| `常规间隔需在 100 到 600000 毫秒之间` | `polite_delay_ms` 越界 |
| `冷启动间隔需在 0 到 600000 毫秒之间，0 表示不单独放宽` | `cold_start_delay_ms` 越界 |
| `并发数需在 1 到 32 之间` | `workers` 越界 |

请求体不是合法 JSON 返回 400，`error` 为 `请求体不是合法 JSON`。请求体上限 8192 字节。

参数已生效但写回配置文件失败时返回 400，`error` 形如 `参数已生效，但写回 /path/config.json 失败：<原因>`。此时进程内生效，重启后回到旧值。配置文件只读或所在目录不可写会导致这种情况。

`GET /api/v1/admin/crawls` 返回进行中的任务与最近 20 条历史：

```json
{
  "running": {
    "id": "20261208-221910-1",
    "trigger": "api",
    "start_at": "2026-12-08 22:19:10",
    "running": true,
    "ok": false,
    "notices": 0,
    "exams": 0,
    "seats": 0,
    "elapsed_ms": 74307,
    "stage": "列表页翻页",
    "done": 4,
    "total": 8,
    "current": "/tzgg 第 6 页",
    "eta_seconds": 46
  },
  "items": []
}
```

1. `trigger` 取值为 `api`（管理接口触发）、`计划`（定时任务触发）、`启动补抓`（进程启动时补一次）。
2. `stage` 是当前阶段，取值为 `列表页探页`、`列表页翻页`、`详情页`、`签到单`、`写入数据集`、`完成`、`失败`。
3. `done` 与 `total` 是当前阶段的已完成条目数与总数，换阶段时重新计数。
4. `eta_seconds` 按当前阶段已完成比例推算，已完成数不足 2 时返回 0，不表示没有剩余时间。
5. 空闲时 `running` 为 `null`，`items` 里是最多 20 条历史，字段与上面相同。
6. 历史只存在内存里，进程重启即清空。

后台「抓取」页面在有任务时每秒请求一次该接口，空闲时每 5 秒一次。

## 15. 可直接运行的示例

四个文件都在 `docs/examples/`，只用各语言标准库或内置模块，没有第三方依赖。已全部对当前实例实测通过。

| 文件 | 语言 | 运行方式 |
|---|---|---|
| `client.py` | Python 3.8 及以上 | `python docs/examples/client.py 202401010001` |
| `client.js` | Node 18 及以上 | `node docs/examples/client.js 202401010001` |
| `client_go/main.go` | Go 1.21 及以上 | `go run ./docs/examples/client_go 202401010001` |
| `curl.sh` | bash 与 openssl | `bash docs/examples/curl.sh /api/v1/seat "sid=202401010001"` |

四个文件都读同一组环境变量：`NJ_BASE`、`NJ_KEY_ID`、`NJ_KEY_SECRET`。

### 15.1 Python

`docs/examples/client.py` 的签名部分：

```python
def _sign(self, method, path, raw_query, ts, nonce):
    canonical = "\n".join([method.upper(), path, raw_query, ts, nonce])
    digest = hmac.new(self.secret.encode(), canonical.encode(), hashlib.sha256)
    return digest.hexdigest()

def get(self, path, params=None):
    raw_query = urllib.parse.urlencode(params or {})
    ts = str(int(time.time()))
    nonce = uuid.uuid4().hex
    headers = {
        "X-Key-Id": self.key_id,
        "X-Timestamp": ts,
        "X-Nonce": nonce,
        "X-Signature": self._sign("GET", path, raw_query, ts, nonce),
    }
    url = self.base + path + ("?" + raw_query if raw_query else "")
    req = urllib.request.Request(url, headers=headers)
    with urllib.request.urlopen(req, timeout=15) as resp:
        return json.loads(resp.read().decode())
```

`urllib.parse.urlencode` 已经把中文编码成百分号形式，`raw_query` 直接用于签名和拼 URL，全程只编码一次。

### 15.2 Node

`docs/examples/client.js` 的签名部分：

```js
sign(method, path, rawQuery, ts, nonce) {
  const canonical = [method.toUpperCase(), path, rawQuery, ts, nonce].join("\n");
  return crypto.createHmac("sha256", this.secret).update(canonical).digest("hex");
}

async get(path, params = {}) {
  const rawQuery = new URLSearchParams(params).toString();
  const ts = String(Math.floor(Date.now() / 1000));
  const nonce = crypto.randomUUID().replace(/-/g, "");
  const url = this.base + path + (rawQuery ? "?" + rawQuery : "");
  const resp = await fetch(url, {
    headers: {
      "X-Key-Id": this.keyId,
      "X-Timestamp": ts,
      "X-Nonce": nonce,
      "X-Signature": this.sign("GET", path, rawQuery, ts, nonce),
    },
  });
  return resp.json();
}
```

`URLSearchParams` 把空格编码成 `+`，Python 的 `urlencode` 同样如此。服务端按 URL 中实际出现的字节签名比对，两种编码都能通过，前提是签名与发送用同一份字符串。

### 15.3 Go

`docs/examples/client_go/main.go` 的签名部分：

```go
func (c *Client) sign(method, path, rawQuery, ts, nonce string) string {
	canonical := strings.Join([]string{strings.ToUpper(method), path, rawQuery, ts, nonce}, "\n")
	m := hmac.New(sha256.New, []byte(c.Secret))
	m.Write([]byte(canonical))
	return hex.EncodeToString(m.Sum(nil))
}
```

Go 侧的关键是先 `url.Values.Encode()` 得到查询串，再同时用于签名和拼 URL，避免 `url.QueryEscape` 二次编码。

### 15.4 curl

`docs/examples/curl.sh` 用 openssl 计算签名，适合在服务器上临时排查：

```sh
CANONICAL="$(printf '%s\n%s\n%s\n%s\n%s' "GET" "$PATH_PART" "$RAW_QUERY" "$TS" "$NONCE")"
SIGN="$(printf '%s' "$CANONICAL" | openssl dgst -sha256 -hmac "$SECRET" -r | awk '{print $1}')"
```

注意 `printf` 的格式串只有五个 `%s`，末尾不加换行，多一个换行签名就对不上。

## 16. 常见错误

### 16.1 401 签名不匹配

按出现频率排序：

1. 查询串没参与签名。只签了路径，实际 URL 带了 `?sid=...`。
2. 查询串编码了两次。学号是纯数字时看不出来，通知列表带中文分类时才暴露。
3. 拼 URL 时对已经 `urlencode` 的串又做了一次 `QueryEscape`。
4. 原文末尾多了一个换行，或某一行首尾有空格。
5. 方法写成了小写。
6. `base_path` 非空时，第 2 行没带上它。
7. 密钥有前后空格，或复制时被换行截断。

排查方法：把五行原文打印出来逐字节比对。`%20` 与 `+` 都表示空格，两者签名结果不同，服务端不做归一化。

### 16.2 401 时间戳超出允许窗口

`X-Timestamp` 必须是 Unix 秒的十进制字符串。传毫秒会超出 5 分钟窗口。运行 `date +%s` 或 `time.time()` 确认本机时间。

### 16.3 409 随机串重复但无法回放

同一个 nonce 在 10 分钟内只能用一次，作用域是「凭据 + nonce」。第二次出现时服务端不执行接口逻辑，直接回放第一次的响应，响应头带 `X-Replay: 1`。所以正常重试看到的是 200，不是错误。

看到 409 说明这次没法回放，两种原因：

1. 第一次请求还没处理完。同步抓取（`POST /api/v1/admin/crawl?sync=1`）可能持续 130 秒，重复投递等 10 秒仍没结果就返回 409。等第一次跑完，或改用异步抓取并轮询 `/api/v1/admin/crawls`。
2. 第一次的响应超过 1 MiB，没有保留快照。当前只有源文件下载可能到这个量级，JSON 接口不会。

处理办法都是换一个新的随机串重新发起，不要重发同一个请求对象。用 UUID、随机 16 字节十六进制，或者计数器加时间戳都可以。

### 16.4 429 调用过于频繁

按 `Retry-After` 等待。不要立刻重试，那会继续消耗补充出来的令牌，形成长时间卡死。批量查询时把并发压到 `rate_per_min / 60` 以下。

### 16.5 429 学号查询次数超出上限

触发了防枚举窗口。等待 60 秒后窗口重置。批量比对时先在本地去重，避免同一个学号被重复请求，虽然重复不计数，但浪费令牌桶额度。

### 16.6 404 该通知没有可解析的签到单

`/api/v1/exams/{id}` 只对有签到单的通知有效。当前 146 条通知里只有 6 条有。先调 `/api/v1/exams` 拿有效 ID，不要拿 `/api/v1/notices` 的条目直接拼。

### 16.7 管理接口 401

后台页面用的是 cookie，命令行用 `Authorization: Bearer`。手写 `Cookie` 头时漏掉 `nx_session=` 前缀会返回 401，且错误信息是统一的「缺少调用凭据」，容易误判为签名问题。

### 16.8 座位查到了但教室对不上

公告正文表格给的是学号区间与考场编号，签到单给的是每个人的具体教室与座位。两者偶有出入，以签到单为准，它才是考场实际使用的座位表。座位查询结果来自签到单。

### 16.9 `total` 与 `items` 长度不一致

`/api/v1/notices` 的 `total` 是符合过滤条件的总数，`items` 只是当前页。翻页时用 `offset` 递增，`offset` 与 `limit` 之和超过 `total` 时返回空列表而不是报错。

## 17. 版本与兼容

当前 `version` 为 `1.0.0`。

已承诺的稳定约定：

1. 路径与查询参数名不变。
2. 响应字段只增不删，也不改变已有字段的含义与类型。
3. 新增字段可能在任何版本出现，调用方必须忽略不认识的字段。
4. 错误体保持 `{"error": "..."}` 单字段结构，`error` 文案可能调整，判断依据用状态码。

尚未稳定、可能调整的部分：

1. `stats.exams` 的统计口径。
2. 分类规则与分类名称，由部署方随时可改。
3. 管理接口的字段与路径，仅供后台页面使用。

## 18. 联系与变更

凭据申请、限额调整、数据问题，联系部署方。

接口行为有变更时，`/healthz` 与 `/api/v1/meta` 的 `version` 会变化。
