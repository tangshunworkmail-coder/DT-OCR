module: src/dtocr/
level: L2
parent: ../../CLAUDE.md
members:
  __init__.py: SDK 版本与公开导出。
  __main__.py: python -m dtocr 入口。
  cli.py: 解析、检查与 HTTP 服务入口，选择 CPU 权重或 HTTP 后端。
  client.py: SDK 会话，持有版面预测器与识别队列。
  config.py: 文档限制、生成参数与后端配置。
  pipeline.py: 版面、裁剪与 Markdown 组装，报告 CPU 区块识别进度。
  schema.py: 文档、页与区块的持久化结构。
  api/: 上传、文档解析与就绪探测的 HTTP 边界。
  backend/: 识别请求调度、vLLM 进程与 CPU 识别。
  io/: PDF 渲染、图像读入与版面可视化。
  layout/: PP-DocLayoutV4 版面推理与几何转写。
  postprocess/: 表格、公式及页面输出转换。
  recognition/: 区域裁剪、任务提示词与识别重试。
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
