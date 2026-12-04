#!/usr/bin/env bash
# tl2025 §2 配套脚本：Pre-push CI simulation 本地快跑（REASONIX.md 该节指针到这里）。
# 用法：bash scripts/pre-push-ci.sh   （在仓库根执行）
set -euo pipefail

echo "[1/4] gofmt（抓格式，省 ~13s CI）"
gofmt -w .

echo "[2/4] go vet（抓 vet 警告，省 ~52s CI）"
go vet ./...

echo "[3/4] make lint（golangci-lint@.golangci-version + repolint + 结构门 + docs links）"
make lint

echo "[4/4] 定向测试（tool/builtin + boot 最易破面）"
go test ./internal/tool/builtin/ ./internal/boot/

echo "pre-push checks green."
