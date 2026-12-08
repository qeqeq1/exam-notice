# exam-notice

考试通知抓取与考场座位查询服务。Go 实现，单二进制，对外只提供 JSON 接口，另带一个打包在同一二进制里的管理后台。

上游系统能返回考试日期、时间与地点，但不返回座位号。座位号只出现在通知附件的签到单（xlsx）里，本服务把附件解析成结构化数据，按学号返回座位。

## 构成

| 部分 | 说明 |
|---|---|
| 抓取 | 遍历多个通知栏目，解析详情页，定位 xlsx 附件 |
| 座位解析 | 读签到单每个工作表，按列名映射抽取座位号、学号、姓名、班级、任课教师。表头缺列时留空，不按位置兜底 |
| 索引 | 启动时把数据装入内存，按学号、姓名建索引，座位查询不进磁盘 |
| 接口 | JSON over HTTP，带签名校验与限流 |
| 后台 | Vue 3 + Element Plus，产物嵌入二进制，挂在 `/admin/`，用于查看数据、触发抓取、管凭据与规则 |

各批次签到单的列并不统一，有的缺班级列，有的缺任课教师列，表头位置也不固定。解析按列名定位，缺列即空；同一考场出现多名任课教师时，组上的 `teacher` 按出现顺序用斜杠连接。

运行时只依赖 Go 标准库与三个第三方模块（`golang.org/x/net` 解析 HTML，`excelize` 读 xlsx）。

## 接口

所有接口都在 `base_path` 之下。默认 `base_path` 为空，即根路径。

面向调用方的完整说明（签名细节、逐字段解释、错误码、限流、多语言示例）见 [`docs/API.md`](docs/API.md)。本节只列清单。

| 方法与路径 | 说明 |
|---|---|
| `GET /healthz` | 存活检查，不需要签名 |
| `GET /api/v1/meta` | 服务版本、数据生成时间、数据规模、接口清单 |
| `GET /api/v1/seat?sid=<学号>` | 按学号查座位，核心接口 |
| `GET /api/v1/seat?name=<姓名>` | 按姓名查座位 |
| `GET /api/v1/exams` | 有座位数据的考试列表 |
| `GET /api/v1/exams/{id}` | 单场考试详情，含各考场人数；另有 `sheet_start` 与 `sheet_end`，取自签到单抬头的考试时段，与公告不一致时用于对照 |
| `GET /api/v1/notices?category=&q=&limit=&offset=` | 通知列表，附分类计数 |
| `GET /api/v1/notices/{id}` | 单条通知，含正文摘要与附件清单 |
| `GET /api/v1/files/{key}` | 源文件下载，返回原始 xlsx。座位结果与考试接口都带 `source_url`，是附件在上游的原始地址，可直接下载不经过本服务 |
| `POST /api/v1/admin/crawl` | 立即抓取一次，需要管理凭据。默认异步返回 202 与任务记录，带 `?sync=1` 时同步等待 |

管理接口同属 `/api/v1/admin/`，只接受带 `admin` 标记的凭据，或后台登录后下发的会话令牌：

| 方法与路径 | 说明 |
|---|---|
| `POST /api/v1/admin/login` | 用凭据名与密钥换会话令牌，写 HttpOnly cookie，同时返回令牌供命令行使用 |
| `POST /api/v1/admin/logout` | 清掉会话 cookie |
| `GET /api/v1/admin/me` | 当前凭据（脱敏） |
| `GET /api/v1/admin/status` | 上次抓取结果、连续失败次数、下次计划时刻、缓存条目、运行时长 |
| `GET /api/v1/admin/overview` | 数据规模、分类与栏目计数、附件数、数据目录占用、考试清单 |
| `GET /api/v1/admin/crawls` | 进行中的任务与最近 20 次历史 |
| `GET /api/v1/admin/exams/{id}/roster` | 签到单逐人名单，按考场与关键词过滤，`format=csv` 导出，用于核对解析结果 |
| `GET /api/v1/admin/notices?q=&category=&column=` | 通知检索，供后台列表使用 |
| `GET/POST/PATCH/DELETE /api/v1/admin/keys` | 凭据列表、新增、改限额、吊销，立即生效 |
| `GET/PUT /api/v1/admin/rules` | 分类规则查看与保存，抓取时重新读取，不需要重启 |
| `GET /api/v1/admin/audit` | 按凭据统计调用、座位查询、鉴权失败、限流拒绝 |

`/api/v1/seat` 返回示例：

```json
{
  "query": "202401010001",
  "type": "sid",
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
      "name": "张三",
      "teacher": "李四",
      "notice_id": "9413e8547af5",
      "notice_url": "https://gs.example.edu.cn/bc/61/c4531a375905/page.htm",
      "source_file": "6dd547fd2b53",
      "source_url": "https://gs.example.edu.cn/_upload/article/files/39/fb/3dce33d9451aa1821a1d2d1e7bd0/4b1327ba-bda1-4c20-8f02-ce761d72785e.xlsx",
      "past": false
    }
  ]
}
```

## 调用验证

接口对公网开放，因此不能是裸接口，否则任何人可以把它包进自己的服务。鉴权不按 IP 判断，因为调用方的出口往往是共用地址，按 IP 既会误伤同一出口的其他用户，也挡不住拿到同一地址的人。

做法是请求签名：调用方持有一对 `id` 与 `secret`，每个请求用 `secret` 对固定格式的原文计算 HMAC-SHA256。服务端校验签名、时间戳与随机串。随机串重复时不报错，回放首次的响应，这样反代重发与客户端重试都不会把正常调用判成失败。

需要携带的请求头：

| 请求头 | 内容 |
|---|---|
| `X-Key-Id` | 凭据名称 |
| `X-Timestamp` | 当前 Unix 秒 |
| `X-Nonce` | 每次请求唯一的随机串 |
| `X-Signature` | 小写十六进制签名 |

签名原文由五行组成，用换行符连接，顺序固定：

```
HTTP方法（大写）
请求路径（含 base_path，与实际发送的一致）
原始查询串（与 URL 中 & 后面的部分完全一致，未做过排序）
Unix 秒时间戳
随机串
```

Go 客户端示例：

```go
func sign(secret, method, path, rawQuery, ts, nonce string) string {
    canon := strings.Join([]string{strings.ToUpper(method), path, rawQuery, ts, nonce}, "\n")
    mac := hmac.New(sha256.New, []byte(secret))
    mac.Write([]byte(canon))
    return hex.EncodeToString(mac.Sum(nil))
}
```

校验规则：

- 时间戳与服务端相差超过 5 分钟拒绝
- 同一个随机串在 10 分钟内重复出现时不重复执行接口逻辑，直接把首次的响应发回并加 `X-Replay: 1`
- 每个凭据有令牌桶限流，超出返回 429 并带 `Retry-After`
- 每个凭据每分钟可查询的不同学号数量有上限，用于限制枚举

## 编译与运行

```sh
# 首次生成配置与随机密钥
go run ./cmd/examd init -c config.json

# 部署到服务器时用部署模式：只监听本机、存储用 SQLite、关闭源文件下载
go run ./cmd/examd init -deploy -c config.json

# 抓取一次，写入 data/
go run ./cmd/examd crawl -c config.json

# 启动服务
go run ./cmd/examd serve -c config.json

# 编译单文件二进制
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o examd ./cmd/examd
```

前端产物在 `internal/webui/dist`，用 `go:embed` 打进二进制，所以仓库里带着构建结果，拉下来直接 `go build` 就有后台。改了前端要重新构建：

```sh
sh scripts/build_web.sh
```

脚本会装依赖、跑 `npm run build`、再编译二进制。前端源码在 `web/`，Vue 3 + Vite + Element Plus，页面用 hash 路由，挂在 `base_path` 之后。没有构建过前端时 `dist` 只有一个说明页，服务照常启动，接口不受影响。

## 管理后台

浏览器打开 `http://<地址><base_path>/admin/`，用带管理标记的凭据名与密钥登录。登录不保存密钥：服务端用该凭据的密钥给会话签名，下发 8 小时有效的令牌，写在 HttpOnly cookie 里；校验时重新从凭据库取密钥，所以吊销凭据后会话立刻失效。登录连续失败 5 次锁定该凭据名 5 分钟。

| 页面 | 内容 |
|---|---|
| 总览 | 服务状态、数据规模、下次抓取倒计时、抓取计划、缓存条目、分类分布、最近抓取、考试清单 |
| 抓取 | 手动触发（异步或同步）、进行中进度、最近 20 次记录 |
| 通知 | 关键词、分类、栏目筛选，分页，点开看正文与附件 |
| 考场 | 考试清单，点开看各考场人数与任课教师，可下载签到单原件 |
| 凭据 | 新增（密钥只显示一次）、改限额、吊销，附各凭据调用计数 |
| 分类规则 | 规则增删改与排序，保存前校验正则，下一次抓取生效 |
| 调用统计 | 按凭据统计调用、座位查询、鉴权失败、限流拒绝 |

凭据存在 `data/keys.json`，首次启动时从 `config.json` 的 `api_keys` 迁移生成，之后以该文件为准，不再回写 `config.json`。这个文件含密钥，权限 600，不要提交到版本库。

当前凭据以明文落盘，`config.json`、`data/keys.json`、SQLite 的 `keys` 表三处都是。用 AES-256-GCM 加密存储的方案与改动清单见 `docs/key-storage.md`，计划下个版本实现。在加密落地之前，这三个文件按密钥对待：不进版本库、不进共享目录、备份介质加密。

## 运维命令

| 命令 | 用途 |
|---|---|
| `examd stats -c config.json` | 数据摘要与考试清单 |
| `examd lookup -sid 202401010001` | 本地查座位，不经过网络与鉴权 |
| `examd key -id app2 -note 客户端` | 生成新凭据，输出可直接粘贴的 JSON 片段 |
| `examd crawl -refresh` | 忽略缓存强制重抓 |
| `examd crawl -pages 2` | 只抓前两页，调试用 |
| `examd import -c config.sqlite.json` | 把 `data/notices.json` 与 `data/keys.json` 全量导入 SQLite，导入后核对通知数与座位数 |
| `python scripts/verify_crawl.py` | 独立核对：不经过项目解析代码，直接读缓存 HTML 与下载的 xlsx，与 `data/notices.json` 逐条逐人比对 |
| `node scripts/browser_check.js <网址> <令牌>` | 用无头 Chrome 逐页打开后台，输出渲染结果与控制台异常，改前端后跑一遍 |
| `node scripts/browser_flow.js <网址> <凭据名> <密钥>` | 走一遍登录表单与两个抽屉，检查交互是否正常 |

抓取按每天固定时刻进行：`crawl.window_start_hour` 到 `crawl.window_end_hour` 之间每 `crawl.interval_hours` 小时一次，默认 07:00 09:00 11:00 13:00 15:00 17:00 共 6 次。时段之外不发请求。启动时如果数据比最近一个计划时刻更旧，会先抓一次再进入调度；抓完到下一个时刻之间重启不会重复抓取。抓完在进程内热替换数据，接口不中断。也可以对 `POST /api/v1/admin/crawl` 发一次请求立即触发。

缓存策略分三类：列表页每次抓取都取新的，否则缓存在有效期内会遮住新通知；详情页与签到单按 `crawl.cache_ttl_minutes` 缓存；已下线页面收到 404 或 410 后写一个负缓存标记，24 小时内不再重复请求该页。

请求间隔由 `crawl.polite_delay_ms` 决定，默认 10000 毫秒，也就是两次请求之间至少隔 10 秒，实际速率 0.1 次每秒。这个间隔是硬限制，`crawl.workers` 设多大都不会突破，并发只影响同一时刻有几个协程在等令牌。

冷启动单独放宽：缓存目录里一个新鲜页面都没有时，本次抓取改用 `crawl.cold_start_delay_ms`，默认 3000 毫秒。判定在每次抓取开始时做，抓完缓存就填满了，下一次自动回到常规间隔。按这个设定，一次增量抓取只有列表页 12 个请求，约 2 分钟；冷启动要全量取约 160 个页面，约 8 分钟。需要更快就把这两个间隔一起调小，对方站点的压力会同比增加。

抓取过程中的阶段与条目会写进任务记录，后台「抓取」页每秒刷新一次进度、已用时间与预计剩余。

`verify_crawl.py` 依赖 `openpyxl`，检查五类内容：列表页条目与标题日期、签到单人数与考场分组、逐人座位号姓名考场教室班级与逐考场任课教师、公告考场表与签到单的交叉一致性、字段巡检（栏目、状态、正文噪声、地点噪声、座位号连续性）。改动解析逻辑后先跑一遍再上线。

## 配置

见 `config.example.json`。关键项：

| 字段 | 说明 |
|---|---|
| `listen` | 监听地址，默认 `:8080` |
| `base_path` | 反代子路径，例如 `/exam`。签名原文里必须带上它 |
| `data_dir` | 数据与源文件目录 |
| `cache_dir` | 抓取缓存目录，可随时删除 |
| `serve_source_files` | 是否开放源文件下载 |
| `crawl.interval_hours` | 抓取时段内的间隔小时数，0 表示只手动抓取 |
| `crawl.window_start_hour` | 抓取时段起点，默认 7 |
| `crawl.window_end_hour` | 抓取时段终点（含），默认 17。填 15 就是 07 09 11 13 15 共 5 次 |
| `crawl.workers` | 详情页并发数 |
| `crawl.polite_delay_ms` | 两次请求之间的最小间隔，默认 10000 毫秒 |
| `crawl.cold_start_delay_ms` | 缓存为空时的间隔，默认 3000 毫秒，0 表示不单独放宽 |
| `storage` | 存储后端，`json` 或 `sqlite`，默认 `json` |
| `db_path` | SQLite 库路径，默认 `data_dir/examd.db`，只在 `storage` 为 `sqlite` 时用 |

配置文件含密钥，权限建议 600，不要提交到版本库。

`crawl.workers`、`crawl.polite_delay_ms`、`crawl.cold_start_delay_ms` 三项也可以在后台「抓取」页直接改，保存后立即生效并写回配置文件，不需要重启。间隔改完马上影响后续请求；并发数在抓取协程进入详情页时读取，正在跑的那一批不受影响。

## 存储

`storage` 决定通知数据与调用凭据存在哪里，两种模式的接口输出完全一致，可以随时切换。

| `storage` | 数据文件 | 写入方式 |
|---|---|---|
| `json` | `data/notices.json` 与 `data/keys.json` | 全量序列化后整文件重写 |
| `sqlite` | `data/examd.db` | 单事务内清表后逐条插入，失败回滚并保留旧数据 |

SQLite 模式下凭据存在同库的 `keys` 表，运维只需要备份一个文件。分类规则 `rules.json` 不受影响，它属于抓取配置，仍然单独放一个文件方便直接改。

SQLite 后端用纯 Go 驱动 `modernc.org/sqlite`，不需要 CGO，二进制大约多 3.5MB。切到 SQLite 后库是空的，先跑一次 `examd import -c config.sqlite.json`：通知从 `notices.json` 导入，凭据从 `keys.json` 导入（以 `keys.json` 为准，因为后台新增与吊销只改那个文件），导入完会核对条数。之后再抓取就直接写库，不再落 JSON 文件。旧版本的库缺列或缺摘要时会自动补，不必删库重建。

单核实测（绑一个核，并发 32，各跑三遍取中位数，QPS）：

| 接口 | json | sqlite |
|---|---|---|
| `GET /api/v1/meta` | 13930 | 31639 |
| `GET /api/v1/exams` | 12477 | 7790 |
| `GET /api/v1/seat?sid=` | 13163 | 16118 |
| `GET /api/v1/notices?limit=300` | 422 | 380 |

小响应接口 SQLite 不输，`meta` 甚至快一倍：摘要跟着数据写在 `meta` 表里，进程堆里不再挂着 483KB 的指针密集结构，GC 压力小。`exams` 慢约 1.6 倍，因为每次要过一遍 SQL 并扫描 18 行。98KB 的列表接口吞吐接近，但尾延迟更差。启动加载耗时两者相当（约 165 与 170 毫秒），常驻内存 17.6MB 与 18.6MB。全量写库约 70 毫秒，一天 6 次可以忽略。

结论：读请求不是瓶颈时优先 SQLite，写入走事务、单文件、可以直接用 SQL 查；如果只在意接口延迟且数据量就这么大，`json` 更简单。

## 风险

本服务不新增数据暴露。签到单是上游挂在公示页上的附件，匿名可以直接下载；`source_url` 只是把地址挑出来，省掉调用方自己去通知里翻。

放大点在检索，不在文件。附件含全量学号与姓名，本身是散在百余条通知里的表格，而这个服务把它解析成按学号索引的座位表，一次请求就能定位某人在哪间教室、哪个座位。这条才是要控制的，`max_sids_per_min` 是主要手段，配合凭据签发记录可以追溯。

`/api/v1/files/{key}` 与 `serve_source_files` 决定的是本服务要不要自己转发原件。打开时调用方不必访问上游，代价是本服务的带宽；不需要时设为 `false`，调用方改用 `source_url` 直接下。

对外接口只返回单条查询结果，不提供全量导出。但持有凭据的一方如果按学号区间批量查询，仍可拼出名单。`max_sids_per_min` 是限制这一行为的主要手段，配合凭据签发记录可以追溯。

管理接口里有一条例外：`GET /api/v1/admin/exams/{id}/roster` 按考试返回签到单解析出的全量名单，用于核对解析结果，可导出 CSV。它要求带 `admin` 标记的凭据或后台会话令牌，普通凭据返回 403。管理凭据的签发对象因此要控制。

按个人信息保护法第二十七条，处理已公开的个人信息应与公开目的相符。这份数据来自公开发布的附件，用途是让调用方查各自的考场，服务范围不应超出这一目的。

## 目录

```
cmd/examd/          入口与子命令
internal/config/    配置加载与生成
internal/crawl/     抓取、HTML 与表格解析
internal/roster/    签到单 xlsx 解析
internal/store/     内存索引与查询
internal/httpapi/   路由、鉴权、限流、请求日志
internal/logx/      控制台输出
docs/               接入文档与各语言客户端示例
deploy/             云主机部署：systemd、nginx、日志轮转、备份脚本
scripts/            联调用签名客户端与抓取结果核对脚本
```

日志只写标准输出与标准错误，不自己开文件、不自己轮转。部署时由 systemd 追加到 `/var/log/exam-notice/serve.log`，logrotate 用 `copytruncate` 处理，配置见 `deploy/logrotate.conf`。时间戳带日期，切出来的历史文件能直接看出属于哪一天。部署步骤见 `deploy/README.md`。
