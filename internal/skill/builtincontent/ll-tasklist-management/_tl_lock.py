#!/usr/bin/env python3
"""_tl_lock.py - tasklist 写操作全局锁（任务 226/229 G2 统一模块）。

所有写 tasklist md 的路径（scan/gen/append/promote/手写脚本）共用同一把
O_EXCL 锁（.tasklist.lock，60s 陈旧自愈），避免多会话 read-modify-write 互吞。
"""

import json
import os
import sys
import time

LOCK = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".tasklist.lock")
LOCK_TIMEOUT = 60.0


def acquire(tag):
    deadline = time.time() + LOCK_TIMEOUT
    while True:
        try:
            fd = os.open(LOCK, os.O_CREAT | os.O_EXCL | os.O_WRONLY)
            os.write(fd, json.dumps({"pid": os.getpid(), "tag": tag, "ts": time.time()}).encode())
            os.close(fd)
            return
        except FileExistsError:
            try:
                if time.time() - os.path.getmtime(LOCK) > LOCK_TIMEOUT:
                    os.remove(LOCK)
                    continue
            except FileNotFoundError:
                continue
            if time.time() > deadline:
                print(json.dumps({"error": "lock timeout", "lock": LOCK}, ensure_ascii=False))
                sys.exit(4)
            time.sleep(0.3)


def release():
    try:
        os.remove(LOCK)
    except FileNotFoundError:
        pass
