#!/usr/bin/env bash
# [INPUT]: 项目内的 Python 环境、两套模型和 Go 工作台二进制。
# [OUTPUT]: 在同一终端启动并停止识别 API 和工作台。
# [POS]: 从两个服务的现有入口组装 macOS CPU 工作台。
# [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
set -euo pipefail

cd "$(dirname "$0")/.."
runtime="$PWD/run-macos-cpu"
if [[ ! -x "$runtime/.venv/bin/python" || ! -x "$runtime/dtocr-workbench" ||
      ! -s "$runtime/weights/model.safetensors" || ! -s "$runtime/layout/inference.pdiparams" ]]; then
    echo "Prepare run-macos-cpu first. See workbench/README_zh-CN.md." >&2
    exit 1
fi

mkdir -p "$runtime/cache/tmp"
export TMPDIR="$runtime/cache/tmp"
export XDG_CACHE_HOME="$runtime/cache"
export HF_HOME="$runtime/cache/huggingface"
export PADDLE_PDX_CACHE_HOME="$runtime/cache/paddlex"
export PADDLE_PDX_DISABLE_MODEL_SOURCE_CHECK=True
export HF_HUB_OFFLINE=1
# Serial decoding on Apple Silicon is faster without OpenMP worker synchronization.
export OMP_NUM_THREADS="${OMP_NUM_THREADS:-1}"

upstream=http://127.0.0.1:8080
if curl --noproxy '*' -sS --max-time 1 "$upstream/health" >/dev/null 2>&1; then
    echo "Port 8080 already has an HTTP service. Stop it before starting local OCR." >&2
    exit 1
fi

"$runtime/.venv/bin/python" -m dtocr serve \
    --cpu-model "$runtime/weights" --layout-model "$runtime/layout" --layout-device cpu \
    --host 127.0.0.1 --port 8080 --max-pages 10 --max-tokens 4096 &
ocr_pid=$!
cleanup() {
    kill "$ocr_pid" 2>/dev/null || true
    wait "$ocr_pid" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

deadline=$((SECONDS + 180))
until curl --noproxy '*' -fsS --max-time 2 "$upstream/ready" >/dev/null 2>&1; do
    if ! kill -0 "$ocr_pid" 2>/dev/null; then
        wait "$ocr_pid"
        exit 1
    fi
    if (( SECONDS >= deadline )); then
        echo "CPU OCR did not become ready within 180 seconds." >&2
        exit 1
    fi
    sleep 1
done

"$runtime/dtocr-workbench" -upstream "$upstream" -data "$PWD/output/workbench"
