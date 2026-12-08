#!/bin/sh
# 部署：询问端口、装 systemd、启动服务、生成并显示凭据。
#
# 用法：sh install.sh
# 重复执行是安全的：已存在的配置与数据不会被覆盖，服务会重启一次。

set -eu

APP_DIR=${APP_DIR:-/opt/exam-notice}
SRC=$(cd "$(dirname "$0")" && pwd)

if [ "$(id -u)" -ne 0 ]; then
    echo "需要 root 执行：sudo sh $0" >&2
    exit 1
fi

for f in examd exam-notice.service logrotate.conf; do
    [ -f "$SRC/$f" ] || { echo "缺少 $SRC/$f，确认在 release 目录里执行" >&2; exit 1; }
done

# 端口
printf "服务监听端口 [8081]: "
read -r PORT || PORT=""
PORT=${PORT:-8081}
case "$PORT" in
    ''|*[!0-9]*)
        echo "端口必须是数字" >&2
        exit 1
        ;;
esac
if [ "$PORT" -lt 1 ] || [ "$PORT" -gt 65535 ]; then
    echo "端口范围是 1 到 65535" >&2
    exit 1
fi

# 账号与目录
if ! id examd >/dev/null 2>&1; then
    useradd --system --home "$APP_DIR" --shell /usr/sbin/nologin examd
    echo "已创建系统账号 examd"
fi
install -d -o examd -g examd -m 750 "$APP_DIR"
install -d -o examd -g examd -m 750 "$APP_DIR/data" "$APP_DIR/cache"
install -d -o examd -g examd -m 750 /var/log/exam-notice
install -o examd -g examd -m 750 "$SRC/examd" "$APP_DIR/examd"
# 这两个是运维脚本，包里没有就跳过
if [ -f "$SRC/backup.sh" ]; then
    install -o examd -g examd -m 750 "$SRC/backup.sh" "$APP_DIR/backup.sh"
fi
if [ -f "$SRC/curl.sh" ]; then
    install -o examd -g examd -m 750 "$SRC/curl.sh" "$APP_DIR/curl.sh"
fi

# 以 examd 身份执行。runuser 来自 util-linux，精简系统没有时退回 sudo。
as_examd() {
    if command -v runuser >/dev/null 2>&1; then
        runuser -u examd -- "$@"
    else
        sudo -u examd -- "$@"
    fi
}

# 配置与凭据
if [ -f "$APP_DIR/config.json" ]; then
    echo "已存在 $APP_DIR/config.json，沿用原凭据，不重新生成"
else
    echo
    echo "生成配置与初始凭据（密钥只显示这一次）："
    as_examd "$APP_DIR/examd" init -deploy -c "$APP_DIR/config.json"
fi

# 端口写进配置
sed -i "s|\"listen\": *\"[^\"]*\"|\"listen\": \"127.0.0.1:$PORT\"|" "$APP_DIR/config.json"
chown examd:examd "$APP_DIR/config.json"
chmod 600 "$APP_DIR/config.json"
echo
echo "监听地址：127.0.0.1:$PORT"

# 分类规则
if [ -f "$SRC/rules.json" ] && [ ! -f "$APP_DIR/rules.json" ]; then
    install -o examd -g examd -m 640 "$SRC/rules.json" "$APP_DIR/rules.json"
fi

# systemd 与日志轮转
install -m 644 "$SRC/exam-notice.service" /etc/systemd/system/exam-notice.service
install -m 644 "$SRC/logrotate.conf" /etc/logrotate.d/exam-notice
systemctl daemon-reload
systemctl enable exam-notice
# 这里用 restart 而不是 enable --now：服务已经在运行时后者不会重启，
# 重复执行脚本改过的端口与刚换上的二进制都不会生效。
systemctl restart exam-notice

sleep 2
if ! systemctl is-active --quiet exam-notice; then
    echo "服务启动失败，查看：journalctl -u exam-notice -n 30 --no-pager" >&2
    exit 1
fi

echo
echo "服务已启动：http://127.0.0.1:$PORT"
echo "正在后台抓取数据，冷启动约 8 分钟，完成后接口才有内容"
echo
echo "验证："
echo "  curl -sS http://127.0.0.1:$PORT/healthz"
echo "  tail -f /var/log/exam-notice/serve.log"
echo
echo "反向代理：改 nginx.conf 里的域名、证书路径与端口，装到 /etc/nginx/conf.d/ 后 reload"
