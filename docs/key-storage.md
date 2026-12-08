# 凭据存储现状与加密方案

本文记录当前凭据以明文落盘的事实、为什么不能改成哈希、以及下个版本的加密实现方案。当前版本不改行为。

## 一、现状

凭据的明文出现在三个位置：

| 位置 | 内容 | 权限 |
|---|---|---|
| `config.json` 的 `api_keys[].secret` | 初始凭据，首次启动时迁移进凭据库 | 600 |
| `data/keys.json` | `storage` 为 `json` 时的凭据库 | 600 |
| `data/examd.db` 的 `keys` 表 | `storage` 为 `sqlite` 时的凭据库 | 跟随库文件 |

签名校验在 `internal/httpapi/auth.go` 的 `Verify` 里用 `key.Secret` 直接算 HMAC，因此内存与运行时不涉及任何派生。

风险是明确的：任何能读这三个文件的主体（同机其他账号、备份介质、误提交到仓库、容器镜像层）都能直接以该凭据的身份调用接口。管理凭据泄露后还能签发新凭据、吊销他人、导出全量名单。

## 二、为什么不能改成哈希

哈希不可逆，而 HMAC-SHA256 验签需要原始密钥参与运算：

```go
want := Sign(key.Secret, Canonical(r.Method, r.URL.Path, r.URL.RawQuery, ts, nonce))
```

如果只存 `sha256(secret)`，服务端算不出 `want`，验签无法进行。

改成哈希只有一条路：把鉴权从「HMAC 签名」换成「Bearer 令牌」，客户端直接发密钥，服务端对收到的值做哈希后比对。代价是：

1. 协议变更，`docs/examples/` 下 Python、Node、Go、curl 四个客户端与 `docs/API.md` 的签名章节全部重写。
2. 失去签名机制的收益：请求内容与时间戳绑定、nonce 防重放、密钥不出现在请求明文里。
3. 换来的是「库泄露也拿不到可用凭据」，这一点用加密同样能做到，且不动协议。

结论：保留 HMAC，用加密存储。

## 三、加密方案

### 3.1 密文格式

```
enc:v1:<base64(nonce)>:<base64(ciphertext)>
```

- 算法 AES-256-GCM，nonce 12 字节，每次加密随机生成
- AAD 取 `"exam-notice-key-v1|" + key_id`，把密文绑定到具体凭据，防止把 A 的密文贴到 B 上
- 前缀 `enc:v1:` 用于识别与后续版本升级；不带前缀的值按明文处理

### 3.2 主密钥（KEK）

32 字节，以 64 位十六进制文本保存。

| 位置 | 用途 |
|---|---|
| 环境变量 `EXAM_NOTICE_KEK` | 优先级最高，容器与临时排查用 |
| `/etc/exam-notice/master.key` | 生产使用，`root:examd` 640，systemd 服务以 examd 身份读取 |
| 工作目录 `master.key` | 仅本地开发，git 已忽略 |

加载顺序为上面三条，取第一个可用的。三条都没有且存在密文凭据时，按第 3.4 节处理。

### 3.3 加密点

只改两个存储实现的读写，`Store` 内存里始终是明文，`Get`、`List`、`Auth.Verify` 都不需要改：

| 文件 | 函数 | 改动 |
|---|---|---|
| `internal/keystore/keystore.go` | `fileStorage.Save` | 写入前加密每个 `secret` |
| `internal/keystore/keystore.go` | `fileStorage.Load` | 读取后解密 |
| `internal/keystore/sqlite.go` | `dbStorage.Save` | 同上 |
| `internal/keystore/sqlite.go` | `dbStorage.Load` | 同上 |
| `internal/config/config.go` | `Save` | 写盘前加密 `api_keys[].secret` |
| `internal/config/config.go` | `Load` | 读盘后解密 |

新增 `internal/secret` 包，提供 `Encrypt(kek, id, plain)`、`Decrypt(kek, id, stored)`、`IsEncrypted(s)`、`LoadKEK()`、`NewKEK()`。

### 3.4 解密失败的处理

主密钥缺失、格式不对、或 GCM 校验失败时，**直接拒绝启动**，输出明确的错误信息与修复路径。不跳过、不降级为明文，避免带着空凭据跑起来，让所有调用方收到 401 而找不到原因。

例外：全部凭据都是明文（没有 `enc:v1:` 前缀）时不要求主密钥，用于兼容升级前的数据与本地开发。

### 3.5 迁移

首次以加密模式启动时，读到不带前缀的 `secret` 就当作明文，加密后立即回写。迁移是幂等的：已是密文的记录不再处理。

`examd import`（从 JSON 迁到 SQLite）要在读入时解密、写出时用目标库的密钥加密，两端 KEK 相同时可以原样搬运，实现上仍应解密再加密，避免格式耦合。

### 3.6 命令行输出

`examd init` 与 `examd key` 是仅有的两个能看到明文的位置，明文只在标准输出出现一次，落盘即密文。管理后台新增凭据同理，响应里返回一次完整密钥，之后列表只给前后四位。

## 四、改动清单

1. 新增 `internal/secret/secret.go` 与单元测试：加解密往返、AAD 不匹配、篡改密文、密钥长度校验。
2. 接入 `fileStorage` 与 `dbStorage` 的 `Load` 与 `Save`。
3. 接入 `config.Load` 与 `config.Save`。
4. `cmd/examd/main.go` 启动流程加载 KEK，失败时退出并给出提示。
5. `cmd/examd/init` 与 `key` 子命令：生成或读取 KEK，写盘用加密。
6. `deploy/install.sh` 生成 `/etc/exam-notice/master.key`，`install -o root -g examd -m 640`，已存在则不覆盖。
7. `deploy/backup.sh` 把 `master.key` 一起备份，否则备份无法还原。
8. `deploy/README.md` 与 `README.md` 增加主密钥的备份与轮换说明。

## 五、验收标准

1. 加密后 `grep` 配置文件与 `sqlite3` 查 `keys` 表，搜不到任何明文密钥。
2. 用原凭据正常调用 `/api/v1/meta`，签名校验通过。
3. 删除 `master.key` 后启动，服务拒绝启动并打印路径提示。
4. 用错误的主密钥启动，服务拒绝启动，报 GCM 校验失败。
5. 把一条明文记录混入密文库启动，该记录被自动加密回写，再次读取为密文。
6. 把 A 凭据的密文复制到 B 的 `secret` 字段，启动或鉴权时失败，验证 AAD 绑定生效。
7. `examd import` 在 JSON 与 SQLite 两种模式下往返一次，条数与密钥可用性一致。

## 六、运维影响

主密钥与数据必须一起备份。只备份 `data/` 而不备份 `master.key`，恢复后凭据全部解不开，等于所有调用方都要重新签发。

轮换主密钥需要一次性重加密全部凭据，本方案未内置该命令。如果确有需要，下个版本再加 `examd rekey`：读旧密钥解密、写新密钥加密，整个过程在单事务内完成。
