module: scripts/
level: L2
parent: ../CLAUDE.md
members:
  check_ocr_predictions.py: 检查评测预测文件与输出内容。
  download_layout.sh: 下载并提取版面权重目录。
  download_models.sh: 准备识别和版面权重。
  download_weights.sh: 准备 DT-OCR 识别权重目录。
  install.sh: 安装 SDK 及独立的 vLLM 环境。
  launch_vllm.sh: 调用 SDK 的 vLLM 启动入口。
  score.py: 调用文档识别评测并写入分数。
  start.sh: 从本机权重启动 vLLM。
  start_macos_cpu.sh: 启动本机 CPU 识别 API 和 Go 工作台。
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
