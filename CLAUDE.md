project: DT-OCR — 文档解析 SDK、HTTP 服务和本地工作台
stack: Python ≥3.10 + FastAPI + PaddlePaddle 3.3.0 + PaddleX 3.8.0 + vLLM 0.17.0 或 Transformers 5.9.0 + Go ≥1.25 + SQLite
directory:
  src/dtocr/: Python CLI、HTTP 接口、版面分析、区域识别与 Markdown 组装
  workbench/: Go 本地工作台与独立 Go 模块，经 HTTP 调用 DT-OCR
  config/: 评测与推理配置
  scripts/: 环境安装、权重下载、推理启动与评分
  benchmarks/: 文档解析评测入口
  examples/: Python SDK、CLI 和 HTTP 调用示例
  docs/: 使用说明、部署与结果示例
config:
  pyproject.toml: Python SDK 包元数据、扩展依赖和 Ruff 配置
  requirements.txt: 独立 GPU 推理环境依赖
  workbench/go.mod: Go 工作台模块和依赖版本
  Dockerfile: CPU 版面与 Python HTTP 镜像
