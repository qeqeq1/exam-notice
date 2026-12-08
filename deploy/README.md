# 部署到云主机

服务只监听 127.0.0.1，HTTPS 与对外端口由 nginx 负责。下面按顺序执行，每一步都能单独验证。

只想快速部署，用 `deploy/install.sh`：把二进制、unit、logrotate、备份脚本和这个脚本放在同一个目录，`sh install.sh` 会询问端口，然后建账号、生成凭据、装 systemd、启动服务。下文的手工流程用于排查，或者需要逐步确认时使用。

## 0. 前置条件

系统时间必须准。签名校验的时间窗是正负 5 分钟，服务器漂移会让所有调用方收到 401。

```sh
timedatectl set-timezone Asia/Shanghai
timedatectl set-ntp true
timedatectl status          # 确认 System clock synchronized: yes
```

时区必须是 Asia/Shanghai。抓取时段按本地时间 07 点到 17 点判定，时区错了抓取时刻整体偏移。

服务器要能出网访问 `https://gs.example.edu.cn`：

```sh
curl -sI https://gs.example.edu.cn | head -1
```

## 1. 建用户与目录

服务不需要 root，用一个专用账户跑，数据目录只给它自己。

```sh
useradd --system --home /opt/exam-notice --shell /usr/sbin/nologin examd
install -d -o examd -g examd -m 750 /opt/exam-notice
install -d -o examd -g examd -m 750 /opt/exam-notice/data /opt/exam-notice/cache
install -d -o examd -g examd -m 750 /var/log/exam-notice
```

## 2. 上传文件

在本地编译 Linux 二进制，连同配置模板一起传上去。前端已经打进二进制，服务器不需要 Node。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o examd ./cmd/examd
scp examd docs/examples/curl.sh deploy/exam-notice.service deploy/logrotate.conf deploy/backup.sh root@<主机>:/tmp/
```

服务器上：

```sh
install -o examd -g examd -m 750 /tmp/examd /opt/exam-notice/examd
install -o examd -g examd -m 750 /tmp/curl.sh /opt/exam-notice/curl.sh
install -m 644 /tmp/exam-notice.service /etc/systemd/system/exam-notice.service
install -m 644 /tmp/logrotate.conf /etc/logrotate.d/exam-notice
install -o examd -g examd -m 750 /tmp/backup.sh /opt/exam-notice/backup.sh
```

不要提前放 `config.json`。下一步的 `init` 发现文件已存在就会拒绝生成密钥。

## 3. 生成配置

```sh
cd /opt/exam-notice
sudo -u examd ./examd init -deploy -c config.json
```

`-deploy` 生成的是部署用的值，不需要再手工改任何字段：

| 字段 | `-deploy` 的值 | 默认值（不加 `-deploy`） |
|---|---|---|
| `listen` | `127.0.0.1:8081` | `:8080` |
| `serve_source_files` | `false` | `true` |
| `storage` | `sqlite` | `json` |
| `base_path` | `""` | `""` |

命令会打印初始凭据，密钥只显示这一次，记下来，不要留在终端回滚缓冲里。

也可以在本地生成再上传，配置里会有密钥，传完把本地副本删掉：

```sh
./examd init -deploy -c server.json
scp server.json root@<主机>:/tmp/
# 服务器上
install -o examd -g examd -m 600 /tmp/server.json /opt/exam-notice/config.json
rm /tmp/server.json
```

确认权限，并核对四项确实生效：

```sh
chmod 600 config.json
chown examd:examd config.json
grep -E '"listen"|"storage"|serve_source_files' config.json
```

`grep` 的输出应当是 `"listen": "127.0.0.1:8081"`、`"storage": "sqlite"`、`"serve_source_files": false`。

## 4. 先手动抓一次

空库属于冷启动，要用冷启动间隔跑约 160 个页面，大约 8 分钟。不先抓一次就对外，接口能访问但没有数据。

```sh
sudo -u examd ./examd crawl -c config.json
sudo -u examd ./examd stats -c config.json
```

`stats` 能看到通知数与座位数就说明数据落库了。新环境不需要跑 `examd import`，那是从 JSON 迁到 SQLite 才用的。

## 5. 启服务

```sh
systemctl daemon-reload
systemctl enable --now exam-notice
systemctl status exam-notice --no-pager
journalctl -u exam-notice -n 30 --no-pager
tail -f /var/log/exam-notice/serve.log
```

启动横幅里三行必须对上：`监听地址 http://127.0.0.1:8081`、`通知数据使用 SQLite：data/examd.db`、`请求间隔 10s（冷启动 3s）`。

## 6. 配 nginx

```sh
install -m 644 deploy/nginx.conf /etc/nginx/conf.d/exam-notice.conf
```

改文件里的域名、证书路径、管理后台的 allow 网段，然后：

```sh
nginx -t && systemctl reload nginx
```

证书用 certbot：

```sh
apt install certbot python3-certbot-nginx
certbot --nginx -d exam.example.com
```

## 7. 验证

四项都过了才算部署完成。

```sh
# 1. 本机直连，绕过 nginx
curl -sS http://127.0.0.1:8081/healthz

# 2. 走 nginx，确认证书与转发
curl -sS https://exam.example.com/healthz

# 3. 带签名的调用。密钥用 init 时打印的那个
export NJ_BASE=https://exam.example.com
export NJ_KEY_ID=<凭据名>
export NJ_KEY_SECRET=<密钥>
/opt/exam-notice/curl.sh /api/v1/meta

# 4. 访问日志里的客户端 IP 是真实地址，不是 127.0.0.1
tail -3 /var/log/exam-notice/serve.log
```

管理后台走内网打开 `https://exam.example.com/admin/`，用带管理标记的凭据登录。公网访问该路径会被 nginx 的 allow 规则拒绝，这是预期行为。

## 8. 升级

数据在 `data/`，二进制在根目录，换二进制不会碰数据。抓取是串行的，升级过程中正在跑的抓取会随进程退出而中断，下次启动会按数据新鲜度补抓。

```sh
systemctl stop exam-notice
install -o examd -g examd -m 750 examd /opt/exam-notice/examd
systemctl start exam-notice
curl -sS http://127.0.0.1:8081/healthz
```

## 9. 备份

```sh
/opt/exam-notice/backup.sh
```

脚本用 `VACUUM INTO` 生成一致性快照，不要改成直接 `cp data/examd.db`。库跑在 WAL 模式，最近的写入还在 `examd.db-wal` 里，单拷主库会丢这部分。

加一条 cron 每天凌晨跑一次：

```cron
17 3 * * * /opt/exam-notice/backup.sh >/dev/null 2>&1
```

## 10. 常见故障

| 现象 | 原因 | 处理 |
|---|---|---|
| 启动即退出，日志里有 `bind: address already in use` | 端口被占 | `ss -lntp \| grep 8081` 找到进程 |
| 日志里 `读不到 rules.json` | systemd 少了 `WorkingDirectory` | 检查 unit 的 `WorkingDirectory=/opt/exam-notice` |
| 日志文件一直是空的 | `append:` 不被支持，systemd 太旧 | 换成 unit 里注释掉的 `ExecStart=/bin/sh -c ...` 写法 |
| 所有调用方 401，本地 `curl` 正常 | 服务器时钟漂移 | `timedatectl status` 确认已同步 |
| 抓取时刻不对 | 服务器时区不是 Asia/Shanghai | `timedatectl set-timezone Asia/Shanghai` 后重启服务 |
| 访问日志里 IP 全是 127.0.0.1 | nginx 没传 `X-Forwarded-For` | 检查 `proxy_set_header` 段 |
| 日志里同一请求连着出现两次，第二次带 `重放` | 反向代理在连接层重发了同一个请求 | 站点规则设 `proxy_next_upstream off`，或在面板里把重试条件设为 off |
| 日志轮转后新文件不增长 | 用了 `create` 而不是 `copytruncate` | 程序不重开文件，必须 `copytruncate` |
| 备份文件比库小很多 | 直接拷了主库，没合并 WAL | 改用 `backup.sh` 的 `VACUUM INTO` |
| 新加的凭据一直 401 | 凭据库已有数据后改了 `config.json` | 以库为准，走后台新增 |

## 11. 日志轮转

`deploy/logrotate.conf` 已经按这个服务的写入方式配好：`copytruncate`、每天一次、保留 14 份、单个文件超过 50MB 提前切、压缩历史。

## 12. 签发凭据

`examd init` 只生成一把 `local`，带管理权限，密钥在初始化时打印一次，之后不再显示。

给学生用的凭据不要带管理权限，在管理后台「凭据」页新增：填名称与备注，不勾管理权限，密钥在弹窗里显示一次，列表里之后只保留前后四位。新增与吊销立即生效，不需要重启。等价接口是 `POST /api/v1/admin/keys`，请求体 `{"id":"app1","note":"学生端"}`，密钥为空时自动生成。

管理后台在反代层限了内网，公网访问返回 403。从本机连不上时建隧道直连二进制：

```sh
ssh -L 8081:127.0.0.1:8081 <用户>@<主机>
# 浏览器打开 http://127.0.0.1:8081/admin/
```

`examd key` 只在首次启动之前有效：它把凭据写进 `config.json` 的 `api_keys`，服务第一次启动时迁进凭据库。库里有数据之后再改 `config.json` 不生效，凭据以库为准。

不能用常规的 `create` 加 `postrotate` 发 HUP 的写法，两个原因：

1. 程序不重开日志文件，rename 之后还在写老 inode，新文件永远不增长。
2. 程序没有注册 SIGHUP，发 HUP 会按默认行为直接终止进程。

手动验证轮转是否生效：

```sh
logrotate -d /etc/logrotate.d/exam-notice     # 只看计划，不动文件
logrotate -f /etc/logrotate.d/exam-notice     # 强制执行一次
ls -l /var/log/exam-notice/
```

执行后 `serve.log` 应当被清空并继续增长，历史文件是 `serve.log.1` 与 `serve.log.2.gz` 这类。

查看历史时 `zgrep` 直接读压缩文件：

```sh
zgrep -h "401" /var/log/exam-notice/serve.log* | tail -20
```
