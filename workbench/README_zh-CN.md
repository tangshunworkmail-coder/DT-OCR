# DT-OCR 本地工作台

[English](README.md)

在浏览器上传 PDF、PNG 或 JPEG，逐页对照原件与识别结果，下载 Markdown 和结构化 JSON。Go 工作台提供界面和任务队列，DT-OCR HTTP 服务执行文档解析。

## Apple Silicon 本机 CPU

准备已有的 Python 3.11、Go 1.25+ 和 uv。在仓库根目录执行以下命令。环境、安装缓存和模型均位于 `run-macos-cpu/`。模型合计约 1.87 GB，另需预留依赖和临时文件空间。

~~~bash
mkdir -p run-macos-cpu/cache/tmp
uv venv --no-project --python 3.11 run-macos-cpu/.venv
UV_CACHE_DIR="$PWD/run-macos-cpu/cache/uv" \
  uv pip install --python run-macos-cpu/.venv/bin/python '.[cpu,layout,serve]'
TMPDIR="$PWD/run-macos-cpu/cache/tmp" \
  bash scripts/download_weights.sh run-macos-cpu/weights
TMPDIR="$PWD/run-macos-cpu/cache/tmp" \
  bash scripts/download_layout.sh run-macos-cpu/layout
(cd workbench && CGO_ENABLED=0 go build -trimpath -o ../run-macos-cpu/dtocr-workbench .)
~~~

每次启动运行 `bash scripts/start_macos_cpu.sh`，打开 <http://127.0.0.1:8090>。终端按 Ctrl+C 退出。识别 API 和工作台分别监听本机 8080、8090，原件和结果存入 `output/workbench/`。启动脚本默认以单线程执行 CPU 区域推理，每份最多 10 页，每个区域最多生成 4096 token。终端显示每批区块的进度，密集长图的耗时取决于识别区块数和输出长度。

## 启动识别服务

按[部署指南](../docs/deployment.md)准备 PP-DocLayoutV4 和 DT-OCR vLLM，在识别主机的仓库根目录启动 HTTP 服务。

~~~bash
source .venv/bin/activate
export DTOCR_LAYOUT_MODEL="$PWD/assets/layout"
export DTOCR_VLLM_URL=http://127.0.0.1:8000/v1
dtocr doctor
dtocr serve
~~~

另开终端检查就绪状态。预期响应为 `{"status":"ready","document":true}`。

~~~bash
curl -fsS http://127.0.0.1:8080/ready
~~~

如果识别服务运行在可经 SSH 访问的远程主机，可用 `ssh -N -L 8080:127.0.0.1:8080 ocr-host` 转发到本机。

## 运行和构建工作台

使用 Go 1.25 或更新版本。从仓库根目录运行。

~~~bash
(cd workbench && go run . -upstream http://127.0.0.1:8080 -data ../output/workbench)
~~~

打开 <http://127.0.0.1:8090>。用 `-port`、`-data`、`-timeout` 设置端口、数据目录和单任务请求时限。用 `-port 0` 自动选择空闲端口，程序会打印访问地址。

在仓库根目录构建并运行独立程序。

~~~bash
mkdir -p dist
(cd workbench && CGO_ENABLED=0 go build -trimpath -o ../dist/dtocr-workbench .)
./dist/dtocr-workbench -upstream http://127.0.0.1:8080 -data output/workbench
~~~

## 文件与任务

- 启动时查询 `/ready` 与 `/model/info`。首页显示启动探测状态和实际限制。修改识别服务配置后，重启工作台以重新读取。
- 上传上限取服务上限与 32 MiB 中较小值。页数上限由服务公布，DT-OCR 在识别前检查，工作台收到结果后复核。服务限制未知时，工作台使用 20 MiB 和 30 页。图片仅支持单页，单份识别响应最大 32 MiB。
- 工作台一次识别一个文档，最多积压八个排队任务。浏览器自动刷新进行中的任务。重启会保留队列，并将此前仍在执行的任务标记为中断。
- 连接失败等临时故障可手动重试。工作台超时后，识别服务仍可能在运行原请求。若服务缺少版面模型，完成配置后重新上传文档。
- PDF 原件由浏览器内置查看器打开。预览展示表格，公式保留 LaTeX 文本。JSON 导出包含区块坐标与支持的溯源字段，例如识别模型、DPI 和生成参数。

## 本地数据与备份

以上启动命令把 SQLite 数据保存在仓库根目录的 `output/workbench/workbench.sqlite3`。省略 `-data` 时，路径 `output/workbench` 相对于启动目录。升级时用 `-data` 指向原有目录。工作台启动时会迁移旧数据库，升级前请预留空间供数据库复制和 SQLite 回滚日志使用。

原件和结果长期保留。备份时先停止工作台，再复制整个数据目录。清理时先停止工作台，将数据目录移到备份位置，再用同一 `-data` 路径启动以创建空库。恢复备份时先停止工作台，将当前目录移开，再将备份放回 `-data` 指定的位置。

## 验证

在仓库根目录执行以下命令。检查在 Go 模块内运行。

~~~bash
(
  cd workbench &&
  go build ./... &&
  go vet ./... &&
  go test -race ./... &&
  gofmt -l . &&
  go mod tidy -diff
)
~~~

回归测试使用模拟识别响应。部署验收时，用已配置的识别服务分别解析一份单页样本和一份多页 PDF，核对页数、阅读顺序、表格数字和公式。
