# DT-OCR 本地工作台

在浏览器上传 PDF、PNG 或 JPEG，逐页对照原件与识别结果，下载 Markdown 和结构化 JSON。工作台由 Go 提供界面和任务队列，整页解析由 DT-OCR HTTP 服务执行。

## 启动识别服务

按[部署指南](../docs/deployment.md)准备 PP-DocLayoutV4 和 DT-OCR vLLM，在识别主机的仓库根目录启动 HTTP 服务。

~~~bash
source .venv/bin/activate
export DTOCR_LAYOUT_MODEL="$PWD/assets/layout"
export DTOCR_VLLM_URL=http://127.0.0.1:8000/v1
dtocr doctor
dtocr serve --max-upload-mb 20 --max-pages 30
~~~

另开终端检查 `/ready`，确认响应为 `{"status":"ready","document":true}`。

~~~bash
curl -fsS http://127.0.0.1:8080/ready
~~~

工作台与识别服务分开运行时，先建立受控连接。例如服务所在主机可通过 SSH 访问时，用 `ssh -N -L 8080:127.0.0.1:8080 ocr-host` 将该服务转发到本机。

## 启动工作台

使用 Go 1.25 或更新版本，从仓库根目录运行。

~~~bash
go run ./workbench -upstream http://127.0.0.1:8080
~~~

打开 <http://127.0.0.1:8090>。可以用 `-port`、`-data`、`-timeout` 设置端口、数据目录及单任务请求时限。

~~~bash
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o dist/dtocr-workbench ./workbench
./dist/dtocr-workbench -upstream http://127.0.0.1:8080
~~~

## 文件与任务

- 单文件上限 20 MiB。整页解析上限 30 页，由 DT-OCR 在识别前检查，工作台在接收结果后复核。图片支持单页。
- 一个 worker 串行处理文档，最多积压八个排队任务。上传结束后可以关闭页面，工作台会继续识别。浏览器活动期间自动刷新任务状态。
- 默认将原件、任务和结果存入 `output/workbench/workbench.sqlite3`。同一目录供一个实例使用。重启会保留排队任务，并将原来正在运行的任务标记为中断。
- 上游不可用或连接超时后可手动重试。Go 请求超时后，上游可能仍在完成原请求。
- PDF 原件用浏览器内置 PDF 查看器打开。可从「打开原件」进入独立标签。表格会在预览中显示，公式保留 LaTeX 文本。Markdown 下载保留 DT-OCR 输出，JSON 另含区域坐标和空白页信息。

## 验证

~~~bash
go test -race ./...
go vet ./...
~~~

回归测试使用模拟 DT-OCR 响应，覆盖上传限制、上游暂时不可用、重试、分页、导出和中断恢复。部署验收应通过真实后端解析目标样本，核对页数、阅读顺序、表格数字及公式，记录空页和单页、多页耗时。
