#!/usr/bin/env python3
"""Online SQLite backup + integrity check for llmstack.

Uses the python3 sqlite3 online backup API (safe for WAL-mode databases while
the server is running): no sqlite3 CLI required.

Layout:
  <backup-root>/auto/<timestamp>/llmstack.db   verified backups (kept)
  <backup-root>/failed/<timestamp>/llmstack.db failed checks (kept, exit != 0)

Only directories inside <backup-root>/auto are pruned; manual backups such as
<backup-root>/<timestamp>-before-*/ are never touched.
"""

import argparse
import os
import re
import shutil
import sqlite3
import sys
import time

DEFAULT_DB = "/opt/llmstack/data/llmstack.db"
DEFAULT_BACKUP_DIR = "/opt/llmstack/backups"


def log(msg):
    print("[%s] %s" % (time.strftime("%Y-%m-%d %H:%M:%S"), msg), flush=True)


def timestamp():
    return time.strftime("%Y%m%d-%H%M%S")


def backup_database(src_path, dst_path):
    src = sqlite3.connect("file:%s?mode=ro" % src_path, uri=True, timeout=30)
    dst = sqlite3.connect(dst_path)
    try:
        src.backup(dst)
        dst.commit()
        # The online backup copies the source header (WAL mode); switch the
        # copy back to rollback journal so each backup is a single self-contained
        # file with no -wal/-shm sidecars.
        dst.execute("PRAGMA journal_mode=DELETE").fetchall()
    finally:
        dst.close()
        src.close()
    for suffix in ("-wal", "-shm"):
        try:
            os.remove(dst_path + suffix)
        except FileNotFoundError:
            pass


def integrity_check(db_path):
    conn = sqlite3.connect("file:%s?mode=ro" % db_path, uri=True, timeout=30)
    try:
        rows = conn.execute("PRAGMA integrity_check").fetchall()
    finally:
        conn.close()
    result = "ok" if rows == [("ok",)] else "; ".join(str(r[0]) for r in rows)
    return rows == [("ok",)], result


_AUTO_DIR_RE = re.compile(r"^\d{8}-\d{6}(-\d+)?$")


def is_auto_dirname(name):
    # Auto backups are named YYYYMMDD-HHMMSS (optionally -N on same-second collision).
    # Anything else (e.g. manual "*-before-*" dirs) is never pruned.
    return _AUTO_DIR_RE.match(name) is not None


def prune_auto(auto_root, keep_count, keep_days):
    """Keep newest keep_count entries and entries younger than keep_days; remove the rest."""
    removed = []
    if not os.path.isdir(auto_root):
        return removed
    entries = []
    for name in os.listdir(auto_root):
        path = os.path.join(auto_root, name)
        if not os.path.isdir(path) or not is_auto_dirname(name):
            continue
        entries.append((os.path.getmtime(path), name, path))
    entries.sort(reverse=True)  # newest first
    cutoff = time.time() - keep_days * 86400
    for idx, (mtime, name, path) in enumerate(entries):
        if idx < keep_count or mtime >= cutoff:
            continue
        shutil.rmtree(path, ignore_errors=True)
        removed.append(name)
    return removed


def main(argv=None):
    parser = argparse.ArgumentParser(description="Online SQLite backup for llmstack")
    parser.add_argument(
        "--db",
        default=os.environ.get("LLMSTACK_DB_PATH", DEFAULT_DB),
        help="source SQLite database path (default: %s)" % DEFAULT_DB,
    )
    parser.add_argument(
        "--backup-dir",
        default=DEFAULT_BACKUP_DIR,
        help="backup root directory (default: %s)" % DEFAULT_BACKUP_DIR,
    )
    parser.add_argument(
        "--keep-count",
        type=int,
        default=14,
        help="keep at least this many newest auto backups (default: 14)",
    )
    parser.add_argument(
        "--keep-days",
        type=int,
        default=14,
        help="also keep auto backups younger than this many days (default: 14)",
    )
    args = parser.parse_args(argv)

    if not os.path.isfile(args.db):
        log("ERROR: database not found: %s" % args.db)
        return 2
    if args.keep_count < 1:
        args.keep_count = 1
    if args.keep_days < 1:
        args.keep_days = 1

    auto_root = os.path.join(args.backup_dir, "auto")
    failed_root = os.path.join(args.backup_dir, "failed")
    os.makedirs(auto_root, mode=0o700, exist_ok=True)

    ts = timestamp()
    dst_dir = os.path.join(auto_root, ts)
    suffix = 1
    while os.path.exists(dst_dir):
        suffix += 1
        dst_dir = os.path.join(auto_root, "%s-%d" % (ts, suffix))
    os.makedirs(dst_dir, mode=0o700)
    dst_file = os.path.join(dst_dir, os.path.basename(args.db) or "llmstack.db")

    log("backup start: %s -> %s" % (args.db, dst_file))
    try:
        backup_database(args.db, dst_file)
    except Exception as exc:  # backup itself failed: keep nothing, report error
        log("ERROR: backup failed: %s" % exc)
        shutil.rmtree(dst_dir, ignore_errors=True)
        return 3

    ok, detail = integrity_check(dst_file)
    size = os.path.getsize(dst_file) if os.path.exists(dst_file) else 0
    if not ok:
        # Preserve the bad backup for post-mortem, separated from good ones.
        os.makedirs(failed_root, mode=0o700, exist_ok=True)
        failed_dir = os.path.join(failed_root, os.path.basename(dst_dir))
        shutil.move(dst_dir, failed_dir)
        log("ERROR: integrity_check failed (%s); kept at %s" % (detail, failed_dir))
        return 1

    keep_count, keep_days = args.keep_count, args.keep_days
    if keep_count < 1:
        keep_count = 1
    if keep_days < 1:
        keep_days = 1
    removed = prune_auto(auto_root, keep_count, keep_days)
    log(
        "backup ok: %s (%d bytes), integrity_check=ok, pruned %d old auto backups"
        % (dst_file, size, len(removed))
    )
    for name in removed:
        log("pruned auto backup: %s" % name)
    return 0


if __name__ == "__main__":
    sys.exit(main())
