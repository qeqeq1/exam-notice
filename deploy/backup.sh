#!/bin/sh
# 备份 SQLite 库与配置。需要 sqlite3 命令，Debian 与 Ubuntu 装 sqlite3 包。
#
# 不要直接 cp data/examd.db：库跑在 WAL 模式，最近的写入还在 examd.db-wal 里，
# 单拷主库会丢掉这一部分。VACUUM INTO 生成的是同一时刻的一致性快照。
#
# 用法：
#   install -m 755 deploy/backup.sh /opt/exam-notice/backup.sh
#   /opt/exam-notice/backup.sh
#
# 定时跑就加一条 cron：
#   17 3 * * * /opt/exam-notice/backup.sh >/dev/null 2>&1

set -eu

APP_DIR=${APP_DIR:-/opt/exam-notice}
DEST=${DEST:-/var/backups/exam-notice}
KEEP_DAYS=${KEEP_DAYS:-14}

STAMP=$(date +%Y%m%d-%H%M%S)
DB="$APP_DIR/data/examd.db"

mkdir -p "$DEST"
chmod 700 "$DEST"

if [ ! -f "$DB" ]; then
    echo "找不到 $DB，确认 storage 是不是 sqlite" >&2
    exit 1
fi

# 库文件里有全量学号与姓名，备份同样按 600 处理
umask 077
sqlite3 "$DB" "VACUUM INTO '$DEST/examd-$STAMP.db'"

for f in config.json rules.json; do
    [ -f "$APP_DIR/$f" ] && cp "$APP_DIR/$f" "$DEST/${f%.json}-$STAMP.json"
done

# 只清理自己生成的备份，不碰目录里别的东西
find "$DEST" -maxdepth 1 -type f \
    \( -name 'examd-*.db' -o -name 'config-*.json' -o -name 'rules-*.json' \) \
    -mtime +"$KEEP_DAYS" -delete

echo "备份完成：$DEST/examd-$STAMP.db"
du -h "$DEST/examd-$STAMP.db" | cut -f1
